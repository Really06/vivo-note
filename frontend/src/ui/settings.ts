// 设置页：盖在主卡片上，左侧分类，右侧内容。改动立即生效，失败时恢复原值并提示。
import { api, on, type Settings, type State } from '../api';
import { setTheme } from '../theme';
import { h, icon, iconButton, type IconName } from './dom';
import './settings.css';
import { attempt, toast } from './toast';

interface Callbacks { login(): void; logout(): void; closed(): void }

const LIGHT: [string, number][] = [['立即', 0], ['1 分钟', 1], ['5 分钟', 5], ['15 分钟', 15], ['30 分钟', 30], ['从不', -1]];
const THEMES: [string, Settings['theme']][] = [['跟随系统', 'system'], ['浅色', 'light'], ['深色', 'dark']];
const ZOOMS = [80, 90, 100, 110, 125, 150];
const KEYS: [string, string][] = [
  ['新建笔记', 'Ctrl+N'], ['在笔记内查找', 'Ctrl+F'], ['搜索全部笔记', 'Ctrl+Shift+F'], ['立即保存', 'Ctrl+S'], ['打开设置', 'Ctrl+,'],
  ['撤销 / 重做', 'Ctrl+Z / Ctrl+Y'], ['加粗 / 斜体 / 下划线', 'Ctrl+B / I / U'], ['增加 / 减少缩进', 'Tab / Shift+Tab'],
  ['删除选中的笔记（焦点在列表）', 'Delete'], ['切换笔记（焦点在列表）', '↑ / ↓'], ['多选笔记', 'Ctrl+单击 / Shift+单击'],
];

export class SettingsPage {
  readonly el: HTMLElement;
  private nav = h('nav', { class: 'set-nav', attrs: { 'aria-label': '设置分类' } });
  private body = h('div', { class: 'set-body' });
  private value: Settings | null = null;
  private state: State | null = null;
  private tab = 0;
  private exportNote = h('span', { class: 'set-hint' });
  private exporting = false;
  private readonly tabs: { name: string; icon: IconName; render(): (Node | false)[] }[] = [
    { name: '通用', icon: 'gear', render: () => this.general() },
    { name: '外观', icon: 'palette', render: () => this.look() },
    { name: '快捷键', icon: 'keyboard', render: () => this.keys() },
    { name: '数据', icon: 'database', render: () => this.data() },
    { name: '账号', icon: 'user', render: () => this.account() },
    { name: '关于', icon: 'info', render: () => this.about() },
  ];

  constructor(private cb: Callbacks) {
    this.el = h('section', { class: 'settings', attrs: { 'aria-label': '设置', hidden: '' } },
      h('header', { class: 'set-head' }, h('h1', {}, '设置'), iconButton('close', '关闭设置 (Esc)', () => this.close())),
      h('div', { class: 'set-main' }, this.nav, this.body));
    this.el.addEventListener('keydown', (e) => {
      if (e.key !== 'Escape' || e.defaultPrevented) return;
      e.preventDefault();
      this.close();
    });
    on('export', ({ done, total }) => { if (this.exporting) this.exportNote.textContent = `正在导出 ${done}/${total}…`; });
  }

  get isOpen(): boolean { return !this.el.hidden; }

  async open(): Promise<void> {
    if (this.isOpen) return;
    if (!await attempt('读取设置', async () => { this.value = await api.getSettings(); })) return;
    this.el.hidden = false;
    this.render();
    (this.nav.children[this.tab] as HTMLElement).focus();
  }

  close(): void {
    if (!this.isOpen) return;
    this.el.hidden = true;
    this.cb.closed();
  }

  setState(s: State): void {
    const changed = this.state?.loggedIn !== s.loggedIn || this.state?.needLogin !== s.needLogin;
    this.state = s;
    if (changed && this.isOpen && this.tabs[this.tab].name === '账号') this.render();
  }

  private render(): void {
    this.nav.replaceChildren(...this.tabs.map((t, i) => {
      const b = h('button', { class: i === this.tab ? 'set-tab active' : 'set-tab', attrs: { type: 'button' }, on: { click: () => { this.tab = i; this.render(); (this.nav.children[i] as HTMLElement).focus(); } } },
        icon(t.icon), t.name);
      if (i === this.tab) b.setAttribute('aria-current', 'page');
      return b;
    }));
    this.body.replaceChildren(h('h2', {}, this.tabs[this.tab].name), ...this.tabs[this.tab].render().filter((x): x is Node => !!x));
    this.body.scrollTop = 0;
  }

  private async save(patch: Partial<Settings>): Promise<void> {
    const before = this.value!;
    this.value = { ...before, ...patch };
    if (patch.theme) setTheme(patch.theme); // 先切换，避免等待
    if (!await attempt('保存设置', async () => { this.value = await api.saveSettings(this.value!); })) {
      this.value = before;
      if (patch.theme) setTheme(before.theme);
    }
    if (this.isOpen) {
      const focus = (document.activeElement as HTMLElement | null)?.dataset.key;
      const top = this.body.scrollTop;
      this.render();
      this.body.scrollTop = top;
      if (focus) this.body.querySelector<HTMLElement>(`[data-key="${focus}"]`)?.focus();
    }
  }

  // —— 各分类 ——
  private general(): (Node | false)[] {
    const v = this.value!;
    return [
      group('启动',
        row('开机自动启动', '登录 Windows 后自动运行，保持笔记同步', this.toggle('autostart')),
        v.autostart && row('启动后留在托盘', '开机启动时不弹出窗口', this.toggle('startHidden'))),
      group('窗口',
        row('记住窗口大小和位置', '', this.toggle('rememberWindow')),
        row('关闭窗口后进入轻量模式', '进入后释放界面占用的内存，只保留托盘和后台同步；再次打开会回到原来的位置',
          this.select('lightAfterMinutes', LIGHT, v.lightAfterMinutes, (x) => ({ lightAfterMinutes: x })))),
      group('快捷方式', row('桌面快捷方式', '在桌面创建「原子笔记」图标', button('创建', () => void attempt('创建快捷方式', async () => {
        await api.createShortcut();
        toast('已在桌面创建快捷方式');
      })))),
    ];
  }

  private look(): Node[] {
    const v = this.value!;
    return [group('',
      row('主题', '', this.segment('theme', THEMES, v.theme, (x) => ({ theme: x }))),
      row('界面缩放', '文字和图标一起放大或缩小，不改变笔记本身的字号', this.select('zoom', ZOOMS.map((z) => [`${z}%`, z]), v.zoom, (x) => ({ zoom: x }))))];
  }

  private keys(): Node[] {
    const { hotkey } = this.value!;
    return [
      group('全局快捷键', row('显示或隐藏窗口', '在任何程序中都有效', this.recorder(hotkey),
        hotkey ? button('停用', () => void this.save({ hotkey: '' })) : null)),
      group('程序内', ...KEYS.map(([name, keys]) => row(name, '', h('kbd', {}, keys)))),
    ];
  }

  private data(): Node[] {
    const path = h('span', { class: 'set-hint set-path' });
    const db = h('span', { class: 'set-hint' }, '…');
    const cache = h('span', { class: 'set-hint' }, '…');
    const refresh = () => attempt('读取占用空间', async () => {
      const i = await api.getAppInfo();
      path.textContent = i.dataDir;
      db.textContent = size(i.dbBytes);
      cache.textContent = size(i.cacheBytes);
    });
    void refresh();
    const run = button('导出…', () => void this.export(run), '', 'export');
    run.disabled = this.exporting;
    return [
      group('导出', row('导出全部笔记', '保存为 Markdown 文件，按笔记本分文件夹，图片一起导出。加密笔记无法导出', this.exportNote, run)),
      group('本地存储',
        row('笔记库', '所有笔记的本地副本，未加密', db),
        row('图片和附件缓存', '清理后，再次查看时会重新下载；还没上传的图片会保留', cache, button('清理', () => void attempt('清理缓存', async () => {
          toast(`已释放 ${size(await api.clearImageCache())}`);
          await refresh();
        }))),
        row('数据目录', path, button('打开', () => void attempt('打开目录', api.openDataDir)))),
    ];
  }

  private async export(run: HTMLButtonElement): Promise<void> {
    if (this.exporting) return;
    this.exporting = run.disabled = true;
    await attempt('导出', async () => {
      const dir = await api.exportNotes();
      if (dir) toast('导出完成，已打开所在文件夹');
    });
    this.exporting = false;
    this.exportNote.textContent = '';
    this.body.querySelector<HTMLButtonElement>('[data-key="export"]')?.removeAttribute('disabled');
  }

  private account(): Node[] {
    const s = this.state;
    const ok = !!s?.loggedIn && !s.needLogin;
    return [group('', row('vivo 账号', ok ? '已登录。登录凭证加密保存在本机，有效期约 14 天' : '未登录，笔记暂不同步',
      ok ? button('退出登录', () => this.cb.logout(), 'danger') : button('登录', () => this.cb.login(), 'main')))];
  }

  private about(): Node[] {
    const ver = h('span', { class: 'set-hint' });
    void api.getAppInfo().then((i) => { ver.textContent = i.version; }, () => {});
    return [group('', row('版本', '', ver),
      row('说明', '非官方客户端，仅供个人使用。通过 vivo 办公套件网页版的接口同步，对方改版可能导致暂时无法同步，本地笔记不受影响'))];
  }

  // —— 控件 ——
  private toggle(key: 'autostart' | 'startHidden' | 'rememberWindow'): HTMLElement {
    const on = this.value![key];
    return h('button', { class: 'switch', attrs: { type: 'button', role: 'switch', 'aria-checked': String(on), 'data-key': key }, on: { click: () => void this.save({ [key]: !on }) } });
  }

  private select<T extends string | number>(key: string, items: [string, T][], current: T, patch: (v: T) => Partial<Settings>): HTMLElement {
    const el = h('select', { attrs: { 'data-key': key } }, ...items.map(([name, v], i) => {
      const o = h('option', { attrs: { value: String(i) } }, name);
      o.selected = v === current;
      return o;
    }));
    el.addEventListener('change', () => void this.save(patch(items[Number(el.value)][1])));
    return el;
  }

  private segment<T extends string>(key: string, items: [string, T][], current: T, patch: (v: T) => Partial<Settings>): HTMLElement {
    return h('div', { class: 'segment', attrs: { role: 'radiogroup' } }, ...items.map(([name, v]) =>
      h('button', { attrs: { type: 'button', role: 'radio', 'aria-checked': String(v === current), 'data-key': `${key}-${v}` }, on: { click: () => void this.save(patch(v)) } }, name)));
  }

  private recorder(current: string): HTMLElement {
    const b = h('button', { class: 'recorder', attrs: { type: 'button', 'data-key': 'hotkey', title: '点击后按下新的快捷键' } }, current || '未设置');
    let active = false;
    const stop = () => { active = false; b.classList.remove('active'); b.textContent = this.value!.hotkey || '未设置'; };
    b.addEventListener('click', () => { active = true; b.classList.add('active'); b.textContent = '请按下新的快捷键…'; });
    b.addEventListener('blur', stop);
    b.addEventListener('keydown', (e) => {
      if (!active || e.key === 'Tab') return;
      e.preventDefault();
      e.stopPropagation();
      if (e.key === 'Escape') { stop(); return; }
      const combo = accelerator(e);
      if (!combo) return;
      stop();
      if (combo !== this.value!.hotkey) void this.save({ hotkey: combo });
    });
    return b;
  }
}

/** 按键事件 → 「Ctrl+Alt+N」；还没按完整（缺修饰键或主键）时返回空串。 */
export function accelerator(e: Pick<KeyboardEvent, 'code' | 'ctrlKey' | 'altKey' | 'shiftKey' | 'metaKey'>): string {
  const m = /^(?:Key([A-Z])|Digit(\d)|(F\d{1,2})|(Space))$/.exec(e.code);
  const key = m && (m[1] ?? m[2] ?? m[3] ?? m[4]);
  if (!key) return '';
  const mods = [e.ctrlKey && 'Ctrl', e.altKey && 'Alt', e.shiftKey && 'Shift', e.metaKey && 'Super'].filter(Boolean);
  // 单独的 Shift 或无修饰键会影响正常打字；功能键除外
  if (!e.ctrlKey && !e.altKey && !e.metaKey && !m![3]) return '';
  return [...mods, key].join('+');
}

const size = (n: number) => (n < 1024 * 1024 ? `${Math.max(n / 1024, 0).toFixed(0)} KB` : `${(n / 1024 / 1024).toFixed(1)} MB`);

const group = (title: string, ...rows: (Node | false)[]) =>
  h('section', { class: 'set-group' }, title && h('h3', {}, title), h('div', { class: 'set-card' }, ...rows));

function row(name: string, hint: string | Node, ...controls: (Node | null)[]): HTMLElement {
  return h('div', { class: 'set-row' },
    h('div', { class: 'set-label' }, h('span', {}, name), typeof hint === 'string' ? hint && h('span', { class: 'set-hint' }, hint) : hint),
    ...controls);
}

const button = (label: string, run: () => void, kind = '', key = '') =>
  h('button', { class: `dialog-btn ${kind}`, attrs: { type: 'button', ...(key && { 'data-key': key }) }, on: { click: run } }, label);
