import type { Command, ToolbarState } from '../editor';
import { h, icon, iconButton, type IconName } from './dom';
import { tip } from '../keys';
import { openMenu } from './menu';

const HEADINGS = ['正文', '标题 1', '标题 2', '标题 3'];
const SIZES = [12, 14, 16, 18, 20, 24, 28, 32];
// 颜色值为官方正文格式的 vcolor 名称，见 docs/API.md 第 6 节
const COLORS: [string, string | null][] = [
  ['默认', null], ['灰色', 'gray'], ['浅灰', 'lightgray'], ['红色', 'red'], ['橙色', 'orange'], ['黄色', 'yellow'],
  ['绿色', 'green'], ['蓝色', 'blue'], ['深蓝', 'darkblue'],
];
const HIGHLIGHTS: [string, string | null][] = [
  ['无高亮', null], ['黄色', 'yellow'], ['红色', 'red'], ['蓝色', 'blue'], ['绿色', 'green'], ['灰色', 'black'],
];

type Pick = [IconName, string, Command];

const cssColor = (kind: 'color' | 'highlight', v: string) =>
  (/^[a-z]+$/.test(v) ? `var(--${kind === 'color' ? 'vc' : 'vm'}-${v})` : v);

export class Toolbar {
  readonly el: HTMLElement;
  private state: ToolbarState | null = null;
  private buttons: { el: HTMLButtonElement; sync(s: ToolbarState): void }[] = [];
  private enabled = false;
  private painter: HTMLButtonElement;
  private items: { el: HTMLElement; width: number }[] = []; // 按显示顺序，width 含外边距
  private more: HTMLButtonElement;
  private panel = h('div', { class: 'more-panel', attrs: { hidden: '' } });

  constructor(private run: (cmd: Command) => void, pickImage: () => void, paint: (keep: boolean) => void, table: (at: HTMLElement) => void) {
    const heading = this.dropdown('标题级别', 'wide', (s) => HEADINGS[s.heading], (at) => openMenu(at, HEADINGS.map((label, i) => ({
      label, checked: this.state?.heading === i, run: () => run({ type: 'heading', level: i as 0 | 1 | 2 | 3 }),
    })), { label: '标题级别' }));
    const size = this.dropdown('字号', '', (s) => String(Math.round(s.fontSize) || 16), (at) => openMenu(at, SIZES.map((px) => ({
      label: String(px), checked: this.state?.fontSize === px, run: () => run({ type: 'fontSize', px }),
    })), { label: '字号' }));
    const image = this.add(tip(iconButton('image', '插入图片', pickImage), '插入图片', 'image'), () => {});
    this.painter = this.add(iconButton('painter', '格式刷：单击用一次，双击连续使用，Esc 结束', (e) => paint(e.detail > 1)), () => {});
    const LISTS: Pick[] = [['bullet', '无序列表', { type: 'bullet' }], ['ordered', '数字编号', { type: 'ordered' }], ['letter', '字母编号', { type: 'letter' }]];
    const ALIGNS: Pick[] = [['left', '左对齐', { type: 'align', value: 'left' }], ['center', '居中', { type: 'align', value: 'center' }], ['right', '右对齐', { type: 'align', value: 'right' }]];
    const INDENTS: Pick[] = [['indent', '增加缩进', { type: 'indent', delta: 1 }], ['outdent', '减少缩进', { type: 'indent', delta: -1 }]];
    const tableBtn: HTMLButtonElement = this.add(tip(iconButton('table', '插入表格', () => table(tableBtn)), '插入表格', 'table'), () => {});
    this.el = h('div', { class: 'toolbar', attrs: { role: 'toolbar', 'aria-label': '格式' } },
      this.button('undo', '撤销', { type: 'undo' }, null, (s) => s.canUndo),
      this.button('redo', '重做', { type: 'redo' }, null, (s) => s.canRedo),
      this.painter,
      sep(),
      heading, size,
      this.button('bold', '加粗', { type: 'bold' }, (s) => s.bold),
      this.button('italic', '斜体', { type: 'italic' }, (s) => s.italic),
      this.button('underline', '下划线', { type: 'underline' }, (s) => s.underline),
      this.button('strike', '删除线', { type: 'strike' }, (s) => s.strike),
      this.palette('color', '文字颜色', COLORS, (s) => s.color),
      this.palette('highlight', '高亮', HIGHLIGHTS, (s) => s.highlight),
      sep(),
      this.button('todo', '待办', { type: 'todo' }, (s) => s.list === 'todo'),
      this.group('列表', LISTS, (s) => s.list, 'bullet'),
      this.group('对齐', ALIGNS, (s) => s.align, 'left'),
      this.group('缩进', INDENTS, () => null, 'indent'),
      sep(),
      image,
      tableBtn,
      this.dividers(),
      this.button('clear', '清除格式', { type: 'clearFormat' }));
    this.more = iconButton('more', '更多格式', () => this.toggleMore(!!this.panel.hidden));
    this.more.setAttribute('aria-expanded', 'false');
    this.more.hidden = true;
    // 点按钮时不夺走编辑器的焦点和选区
    this.el.addEventListener('mousedown', (e) => e.preventDefault());
    this.setEnabled(false);
    this.items = ([...this.el.children] as HTMLElement[]).map((el) => ({ el, width: 0 }));
    this.el.append(this.more, this.panel);
    document.addEventListener('pointerdown', (e) => {
      const t = e.target as Element;
      if (!this.panel.hidden && !this.panel.contains(t) && !this.more.contains(t) && !t.closest('.menu')) this.toggleMore(false);
    }, true);
    this.panel.addEventListener('keydown', (e) => { if (e.key === 'Escape') { this.toggleMore(false); this.more.focus(); } });
    if (typeof ResizeObserver !== 'undefined') new ResizeObserver(() => this.layout()).observe(this.el);
  }

  private toggleMore(open: boolean): void {
    this.panel.hidden = !open;
    this.more.setAttribute('aria-expanded', String(open));
  }

  /** 保持单行：放不下的按钮从末尾起收进「更多」面板。 */
  private layout(): void {
    const room = this.el.clientWidth;
    if (!room) return;
    if (!this.items[0].width) for (const it of this.items) { // 首次全部在栏内时量好宽度
      const m = getComputedStyle(it.el);
      it.width = it.el.offsetWidth + parseFloat(m.marginLeft) + parseFloat(m.marginRight);
    }
    const total = this.items.reduce((n, it) => n + it.width, 0);
    let fit = this.items.length;
    if (total > room) {
      let used = 34; // 「更多」按钮
      fit = this.items.findIndex((it) => (used += it.width) > room);
      while (fit > 0 && this.items[fit - 1].el.className === 'sep') fit--;
    }
    this.items.forEach(({ el }, i) => {
      if (i < fit) { if (el.parentElement !== this.el) this.el.insertBefore(el, this.more); }
      else this.panel.append(el);
    });
    this.more.hidden = fit === this.items.length;
    if (this.more.hidden) this.toggleMore(false);
  }

  setState(s: ToolbarState): void { this.state = s; this.refresh(); }
  setPainting(on: boolean): void { this.painter.setAttribute('aria-pressed', String(on)); }
  setEnabled(on: boolean): void { this.enabled = on; this.refresh(); }

  private refresh(): void {
    for (const b of this.buttons) {
      // 表格里只能写纯文字（与官方一致），只留撤销和重做
      b.el.disabled = !this.enabled || !!this.state?.inTable && !['undo', 'redo'].includes(b.el.dataset.action ?? '');
      if (this.state) b.sync(this.state);
    }
  }

  private add(el: HTMLButtonElement, sync: (s: ToolbarState) => void): HTMLButtonElement {
    this.buttons.push({ el, sync });
    return el;
  }

  private button(ic: IconName, label: string, cmd: Command, active?: ((s: ToolbarState) => boolean) | null, can?: (s: ToolbarState) => boolean) {
    const b = tip(iconButton(ic, label, () => this.run(cmd)), label, ic);
    return this.add(b, (s) => {
      if (active) b.setAttribute('aria-pressed', String(active(s)));
      if (can) b.disabled = !this.enabled || !can(s);
    });
  }

  /** 图标 + 下拉：图标随当前状态变化。 */
  private group(label: string, items: Pick[], current: (s: ToolbarState) => string | null, fallback: IconName) {
    const holder = h('span', { class: 'drop-icon' }, icon(fallback));
    let shown = fallback;
    const b = h('button', { class: 'drop-btn icon-drop', attrs: { type: 'button', title: label, 'aria-label': label, 'aria-haspopup': 'menu' }, on: {
      click: () => openMenu(b, items.map(([ic, name, cmd]) => {
        const now = this.state && current(this.state);
        return { label: name, icon: ic, hint: ic, ...(now !== null && { checked: now === ic }), run: () => this.run(cmd) };
      }), { label }),
    } }, holder, icon('down'));
    return this.add(b, (s) => {
      const now = items.find(([ic]) => ic === current(s))?.[0];
      b.setAttribute('aria-pressed', String(!!now && label === '列表'));
      if ((now ?? fallback) === shown) return;
      shown = now ?? fallback;
      holder.replaceChildren(icon(shown));
    });
  }

  private dividers() {
    const b = h('button', { class: 'drop-btn icon-drop', attrs: { type: 'button', title: '分割线', 'aria-label': '分割线', 'aria-haspopup': 'menu' }, on: {
      click: () => openMenu(b, ([['直线', 'line'], ['虚线', 'dotted'], ['波浪', 'smile'], ['圈叉', 'xxoo']] as const).map(([label, style]) => ({ label, run: () => this.run({ type: 'divider', style }) })), { label: '分割线' }),
    } }, h('span', { class: 'drop-icon' }, icon('divider')), icon('down'));
    return this.add(tip(b, '分割线', 'divider'), () => {});
  }

  private dropdown(label: string, cls: string, text: (s: ToolbarState) => string, open: (at: HTMLElement) => void) {
    const value = h('span', {}, label);
    const b = h('button', {
      class: `drop-btn ${cls}`, attrs: { type: 'button', title: label, 'aria-label': label, 'aria-haspopup': 'menu' }, on: { click: () => open(b) },
    }, value, icon('down'));
    return this.add(b, (s) => { value.textContent = text(s); });
  }

  private palette(kind: 'color' | 'highlight', label: string, items: [string, string | null][], get: (s: ToolbarState) => string | null) {
    const b = iconButton(kind, label, () => openMenu(b, items.map(([name, value]) => ({
      label: name,
      checked: this.state ? get(this.state) === value : false,
      swatch: value === null ? undefined : cssColor(kind, value),
      run: () => this.run({ type: kind, value }),
    })), { label, grid: true }));
    b.setAttribute('aria-haspopup', 'menu');
    const bar = h('span', { class: 'color-bar' });
    b.append(bar);
    return this.add(b, (s) => {
      const v = get(s);
      bar.style.background = v ? cssColor(kind, v) : '';
    });
  }
}

const sep = () => h('span', { class: 'sep' });
