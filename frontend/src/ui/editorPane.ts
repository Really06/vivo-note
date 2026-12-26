import { openLink, resUrl, type NoteDetail, type NoteItem } from '../api';
import { createEditor, type EditorHandle } from '../editor';
import { h } from './dom';
import { fullTime, skinClass } from './format';
import { addImage, IMAGE_TYPES } from './images';
import type { SessionView } from './session';
import { toast } from './toast';
import { Toolbar } from './toolbar';

interface Callbacks { changed(): void; restore(guid: string): void }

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
  private blank = h('p', { class: 'blank' }, '选择一条笔记，或按 Ctrl+N 新建');
  private file = h('input', { attrs: { type: 'file', accept: IMAGE_TYPES.join(','), multiple: '', hidden: '' } });
  private images = new Map<string, string>(); // 图片文件名 → 资源 guid
  private guid: string | null = null;
  private editable = false;
  private countQueued = false;

  constructor(search: HTMLElement, private cb: Callbacks) {
    this.toolbar = new Toolbar((cmd) => { this.editor.run(cmd); this.editor.focus(); }, () => this.file.click());
    this.doc = h('div', { class: 'doc' },
      this.title, h('div', { class: 'meta' }, this.count, this.time, this.saveState), this.body);
    this.scroll = h('div', { class: 'scroll' }, this.doc, this.blank);
    this.el = h('main', { class: 'editor-pane' },
      h('div', { class: 'topbar' }, this.toolbar.el, search), this.notice, this.scroll, this.file);

    this.editor = createEditor(this.body, {
      onChange: () => { this.queueCount(); cb.changed(); },
      onState: (s) => this.toolbar.setState(s),
      resUrl: (guid, name) => {
        const id = this.images.get(name) ?? guid;
        return id ? resUrl(id) : '';
      },
      onPasteImage: (f) => void this.insertImages([f]),
      onOpenLink: (url) => { if (!openLink(url)) toast('不支持打开此链接'); },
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
    this.clear();
  }

  getTitle(): string { return this.title.value; }
  getHTML(): string { return this.editor.getHTML(); }
  isDirty(): boolean { return this.editor.isDirty(); }

  render(d: NoteDetail, keepScroll: boolean): boolean {
    const top = keepScroll ? this.scroll.scrollTop : 0;
    let reason = readOnlyReason(d);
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
    this.blank.hidden = true;
    this.toolbar.setEnabled(this.editable);
    this.setNotice(reason?.text ?? '', d.trashed ? d.guid : null);
    this.setSaveState('');
    this.updateMeta(d);
    this.updateCount();
    this.scroll.scrollTop = top;
    return this.editable;
  }

  updateMeta(item: NoteItem): void {
    this.time.textContent = fullTime(item.updateTime);
    this.el.className = `editor-pane ${skinClass(item.bgColor)}`;
  }

  clear(): void {
    this.guid = null;
    this.editable = false;
    this.editor.load('', { readOnly: true });
    this.doc.hidden = true;
    this.blank.hidden = false;
    this.toolbar.setEnabled(false);
    this.setNotice('', null);
    this.el.className = 'editor-pane';
  }

  setGuid(guid: string): void { this.guid = guid; }
  get scrollTop(): number { return Math.round(this.scroll.scrollTop); }
  set scrollTop(v: number) { this.scroll.scrollTop = v; }
  setSaveState(text: string): void { this.saveState.textContent = text; }
  focusTitle(): void { this.title.focus(); }
  focusBody(): void { if (this.editable) this.editor.focus(); }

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
    setTimeout(() => { this.countQueued = false; this.updateCount(); }, 200);
  }
  private updateCount(): void { this.count.textContent = `字数:${this.editor.textLength()}`; }
}
