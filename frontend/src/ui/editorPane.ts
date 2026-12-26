import { api, openLink, resUrl, type NoteDetail, type NoteItem } from '../api';
import { createEditor, type Command, type EditorHandle } from '../editor';
import { tip } from '../keys';
import { h, iconButton } from './dom';
import { FindBar } from './findBar';
import { fullTime, skinClass } from './format';
import { addImage, IMAGE_TYPES } from './images';
import type { SessionView } from './session';
import { pickTable } from './tablePicker';
import { attempt, toast } from './toast';
import { Outline } from './outline';
import { Toolbar } from './toolbar';
import { openViewer } from './viewer';

interface Callbacks {
  /** 右上角按钮：底色、更多、专注模式 */
  style(at: HTMLElement): void; more(at: HTMLElement): void; focus(): void; changed(): void; restore(guid: string): void }

/** 不可编辑的原因；body=false 表示不显示正文。 */
export function readOnlyReason(d: NoteDetail): { text: string; body: boolean } | null {
  if (d.encrypted) return { text: '加密笔记请在手机上查看', body: false };
  if (!d.contentReady) return { text: '正在下载正文…', body: false };
  if (d.trashed) return { text: '最近删除中的笔记不能编辑，恢复后可继续编辑', body: true };
  if (d.type !== 1) return { text: '此类型的笔记暂时只能查看', body: true };
  return null;
}

/** 右侧编辑区。 */
export class EditorPane implements SessionView {
  readonly el: HTMLElement;
  private toolbar: Toolbar;
  private editor: EditorHandle;
  private title = h('input', { class: 'title', attrs: { type: 'text', placeholder: '标题', 'aria-label': '标题', spellcheck: 'false' } });
  private count = h('span');
  private time = h('span');
  private saveState = h('span', { class: 'save-state' });
  private notice = h('div', { class: 'notice', attrs: { role: 'status' } });
  private body = h('div', { class: 'body' });
  private doc: HTMLElement;
  private scroll: HTMLElement;
  private blank = h('p', { class: 'blank' }, '选择一条笔记，或点左侧 + 新建');
  private file = h('input', { attrs: { type: 'file', accept: IMAGE_TYPES.join(','), multiple: '', hidden: '' } });
  private images = new Map<string, string>(); // 图片文件名 → 资源 guid
  private sources = new Map<string, string>(); // 图片地址 → 资源 guid，看图时另存用
  private multi = h('div', { class: 'multi', attrs: { hidden: '' } });
  private find = new FindBar({
    query: (q, matchCase) => { this.autoFind = false; this.editor.find(q, false, matchCase); this.revealHit(); },
    replace: (text, all) => {
      const n = this.editor.replace(text, all);
      if (all && n) toast(`已替换 ${n} 处，可用撤销恢复`);
      this.revealHit();
    },
    step: (d) => { this.editor.findStep(d); this.revealHit(); },
    closed: (toBody) => {
      if (toBody) this.editor.findToCursor();
      this.editor.find('');
      if (!toBody) return;
      if (this.editable) this.editor.focus(); else this.scroll.focus({ preventScroll: true });
    },
  });
  private autoFind = false; // 查找条由列表搜索带出
  private painting: false | 'once' | 'keep' = false;
  private outline = new Outline(() => this.editor.outline(), (pos) => this.editor.scrollTo(pos), (open) => this.saveOutline(open));
  private outlineBtn = tip(iconButton('outline', '目录', () => this.toggleOutline()), '目录', 'outline');
  private fillBtn = iconButton('fill', '笔记底色', () => this.cb.style(this.fillBtn));
  private moreBtn = iconButton('more', '更多', () => this.cb.more(this.moreBtn));
  private guid: string | null = null;
  private editable = false;
  private countQueued = false;

  constructor(private cb: Callbacks) {
    this.toolbar = new Toolbar((cmd) => { this.editor.run(cmd); this.editor.focus(); }, () => this.file.click(), (keep) => this.paint(keep), (at) => this.pickTable(at));
    this.doc = h('div', { class: 'doc' },
      this.title, h('div', { class: 'meta' }, this.count, this.time, this.saveState), this.body);
    this.scroll = h('div', { class: 'scroll', attrs: { tabindex: '-1' } }, this.doc, this.blank, this.multi);
    this.el = h('main', { class: 'editor-pane' },
      h('div', { class: 'topbar' }, this.toolbar.el, h('div', { class: 'top-actions' }, this.outlineBtn,
        tip(iconButton('replace', '查找或替换', () => this.openFind(true)), '查找或替换', 'replace'), this.fillBtn, this.moreBtn,
        tip(iconButton('focus', '专注模式', () => cb.focus()), '专注模式', 'focus'))), this.notice,
      h('div', { class: 'find-slot' }, this.find.el), h('div', { class: 'pane-main' }, this.scroll, this.outline.el), this.file);

    this.editor = createEditor(this.body, {
      onChange: () => { this.queueCount(); cb.changed(); },
      onState: (s) => this.toolbar.setState(s),
      resUrl: (guid, name) => {
        const id = this.images.get(name) ?? guid;
        if (!id) return '';
        const url = resUrl(id);
        this.sources.set(url, id);
        return url;
      },
      onPasteImage: (f) => void this.insertImages([f]),
      onOpenLink: (url) => { if (!openLink(url)) toast('不支持打开此链接'); },
      onFind: (s) => this.find.setState(s),
      onLimit: (m) => toast(m),
      onSaveRes: (guid) => void attempt('另存', async () => { if (await api.saveImage(guid)) toast('已保存'); }),
      newTable: async () => (await api.addTable(this.guid!)).name,
    });

    this.body.addEventListener('dblclick', (e) => {
      const img = (e.target as Element).closest('.vn-image img');
      if (!img) return;
      const all = [...this.body.querySelectorAll<HTMLImageElement>('.vn-image img')];
      openViewer(all.map((i) => {
        const src = i.getAttribute('src') ?? '';
        return { src, guid: this.sources.get(src) ?? '' };
      }), all.indexOf(img as HTMLImageElement));
    });

    this.title.addEventListener('input', () => cb.changed());
    this.title.addEventListener('keydown', (e) => {
      if (e.isComposing || (e.key !== 'Enter' && e.key !== 'ArrowDown')) return;
      e.preventDefault();
      if (this.editable) this.editor.focus();
    });
    this.file.addEventListener('change', () => {
      const files = [...this.file.files ?? []];
      this.file.value = '';
      void this.insertImages(files);
    });
    // 点击正文下方空白处继续输入
    this.scroll.addEventListener('mousedown', (e) => {
      if (!this.editable || (e.target !== this.scroll && e.target !== this.doc && e.target !== this.body)) return;
      e.preventDefault();
      this.editor.focus();
    });
    // 等浏览器更新完选区再套用
    this.body.addEventListener('mouseup', () => setTimeout(() => {
      if (!this.painting || !this.editor.selectedText()) return;
      this.run({ type: 'pasteFormat' });
      if (this.painting !== 'keep') this.stopPaint();
    }));
    this.body.addEventListener('keydown', (e) => { if (e.key === 'Escape' && this.painting) { this.stopPaint(); e.stopPropagation(); } });
    this.clear();
    if (localStorage.getItem('outline') === '1') this.toggleOutline(true);
  }

  getTitle(): string { return this.title.value; }
  getHTML(): string { return this.editor.getHTML(); }
  isDirty(): boolean { return this.editor.isDirty(); }

  render(d: NoteDetail, keepScroll: boolean): boolean {
    const top = keepScroll ? this.scroll.scrollTop : 0;
    this.stopPaint();
    let reason = readOnlyReason(d);
    if (!keepScroll || reason?.body === false) this.find.close(); // 同一笔记重新载入时保留查找
    this.images = new Map((d.resources ?? []).map((r) => [r.name, r.guid]));
    try {
      const { lossless } = this.editor.load(reason?.body === false ? '' : d.content, { readOnly: reason !== null });
      if (!reason && !lossless) {
        reason = { text: '此笔记含暂不支持的内容，为避免丢失已设为只读', body: true };
        this.editor.setReadOnly(true);
      }
    } catch {
      reason = { text: '无法显示此笔记的正文，内容未被改动', body: false };
      this.editor.load('', { readOnly: true });
    }
    this.guid = d.guid;
    this.editable = !reason;
    this.title.value = d.title;
    this.title.readOnly = !this.editable;
    this.body.hidden = reason?.body === false;
    this.count.hidden = this.body.hidden;
    this.doc.hidden = false;
    this.blank.hidden = this.multi.hidden = true;
    this.toolbar.setEnabled(this.editable);
    this.setNotice(reason?.text ?? '', d.trashed ? d.guid : null);
    this.setSaveState('');
    this.updateMeta(d);
    this.updateCount();
    this.scroll.scrollTop = top;
    this.outline.refresh();
    this.fillBtn.disabled = d.trashed || d.encrypted;
    this.moreBtn.disabled = false;
    return this.editable;
  }

  updateMeta(item: NoteItem): void {
    this.time.textContent = fullTime(item.updateTime);
    this.el.className = `editor-pane ${skinClass(item.bgColor)}`;
  }

  clear(): void {
    this.guid = null;
    this.editable = false;
    this.find.close();
    this.editor.load('', { readOnly: true });
    this.doc.hidden = this.multi.hidden = true;
    this.blank.hidden = false;
    this.toolbar.setEnabled(false);
    this.outline.refresh();
    this.fillBtn.disabled = this.moreBtn.disabled = true;
    this.setNotice('', null);
    this.el.className = 'editor-pane';
  }

  /** 格式刷：单击套用一次，双击（keep）连续使用，再点一次或按 Esc 结束。 */
  private paint(keep: boolean): void {
    if (keep) this.painting = 'keep';
    else if (this.painting) { this.stopPaint(); return; }
    else { this.run({ type: 'copyFormat' }); this.painting = 'once'; }
    this.toolbar.setPainting(true);
    this.body.classList.add('painting');
  }
  private stopPaint(): void {
    if (!this.painting) return;
    this.painting = false;
    this.toolbar.setPainting(false);
    this.body.classList.remove('painting');
  }

  toggleOutline(open = !this.outline.isOpen): void { this.outline.toggle(open); this.saveOutline(open); }
  private saveOutline(open: boolean): void {
    this.outlineBtn.setAttribute('aria-pressed', String(open));
    localStorage.setItem('outline', open ? '1' : '0');
  }

  run(cmd: Command): void { this.editor.run(cmd); }
  get bodyElement(): HTMLElement { return this.body.querySelector<HTMLElement>('.vn-editor')!; }
  textLength(): number { return this.editor.textLength(); }
  /** 选好大小后插入表格。 */
  pickTable(at: HTMLElement): void {
    const guid = this.guid;
    if (!guid || !this.editable || this.editor.state().inTable) return;
    pickTable(at, (rows, cols) => void attempt('插入表格', async () => {
      const { name } = await api.addTable(guid);
      if (this.guid === guid && this.editable) this.editor.run({ type: 'insertTable', rows, cols, filename: name });
    }));
  }
  get tableButton(): HTMLElement { return this.toolbar.el.querySelector('[data-action="table"]')!; }
  pickImage(): void { if (this.editable) this.file.click(); }

  setGuid(guid: string): void { this.guid = guid; }
  get scrollTop(): number { return Math.round(this.scroll.scrollTop); }
  set scrollTop(v: number) { this.scroll.scrollTop = v; }
  /** 滚到某个待办并短暂高亮。 */
  revealTodo(t: { index: number; text: string }): void { this.editor.revealTodo(t.index, t.text); }
  setSaveState(text: string): void { this.saveState.textContent = text; }
  focusTitle(): void { this.title.focus(); }
  focusBody(): void { if (this.editable) this.editor.focus(); }

  /** 多选时代替正文显示的内容；调用前须已 clear。 */
  showMulti(...content: HTMLElement[]): void {
    this.multi.replaceChildren(...content);
    this.multi.hidden = false;
    this.blank.hidden = true;
  }

  /** 打开查找条；正文里选中了一小段文字时用它作关键词。 */
  openFind(replace = false): void {
    if (!this.guid || this.body.hidden) return;
    const selected = this.body.contains(document.activeElement) ? this.editor.selectedText() : '';
    const q = selected && selected.length <= 60 && !selected.includes('\n') ? selected : this.find.query;
    this.autoFind = false;
    this.find.showReplace(replace && this.editable);
    this.find.open(q, true);
    this.editor.find(q);
    this.revealHit();
  }

  /** 从搜索结果打开：高亮关键词并滚到第一处，不抢焦点；正文里没有则不显示查找条。空串表示搜索已结束。 */
  showSearch(q: string): void {
    if (!q) { if (this.autoFind) this.find.close(); return; }
    if (!this.guid || this.body.hidden || (this.find.isOpen && this.find.query === q)) return;
    this.find.showReplace(false);
    this.find.open(q, false);
    this.editor.find(q, true);
    this.autoFind = true;
    if (this.body.querySelector('.vn-find-cur')) this.revealHit();
    else this.find.close();
  }

  /** 当前一处不在可见范围内时滚到中间；顶部留出查找条的位置。 */
  private revealHit(): void {
    const el = this.body.querySelector('.vn-find-cur');
    if (!el) return;
    const r = el.getBoundingClientRect(), box = this.scroll.getBoundingClientRect();
    if (r.top < box.top + 56 || r.bottom > box.bottom - 16) el.scrollIntoView({ block: 'center' });
  }

  async insertImages(files: File[]): Promise<void> {
    const guid = this.guid;
    if (!guid || !this.editable) return;
    for (const f of files) {
      const res = await addImage(guid, f);
      if (this.guid !== guid || !this.editable) {
        if (res) toast('已切换到其他笔记，图片未插入');
        return;
      }
      if (res) {
        this.images.set(res.name, res.guid);
        this.editor.insertImage(res.name);
      }
    }
  }

  private setNotice(text: string, restore: string | null): void {
    this.notice.hidden = !text;
    this.notice.replaceChildren(h('span', {}, text));
    if (restore) this.notice.append(h('button', { attrs: { type: 'button' }, on: { click: () => this.cb.restore(restore) } }, '恢复'));
  }

  private queueCount(): void {
    if (this.countQueued) return;
    this.countQueued = true;
    setTimeout(() => { this.countQueued = false; this.updateCount(); this.outline.refresh(); }, 200);
  }
  private updateCount(): void { this.count.textContent = `字数:${this.editor.textLength()}`; }
}
