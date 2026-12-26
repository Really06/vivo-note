// 自动保存与笔记切换的纯逻辑，不接触 DOM，便于测试。
import type { Draft, NoteDetail, NoteItem, SaveResult } from '../api';

/** 按笔记排队保存：同一笔记同时只有一个请求，期间的新改动合并后再发；失败的内容留在队列里。 */
export class Saver {
  private waiting = new Map<string, Draft>();
  private sending = new Map<string, Draft>();
  private jobs = new Map<string, Promise<boolean>>();
  private failed = new Set<string>();

  constructor(
    private send: (draft: Draft) => Promise<SaveResult>,
    private hooks: { saved(draft: Draft, item: NoteItem): void; conflict(guid: string, copy: string): void; status(): void },
  ) {}

  put(draft: Draft): void {
    this.waiting.set(draft.guid, { ...this.waiting.get(draft.guid), ...draft });
    void this.flush(draft.guid);
  }

  /** 等到该笔记没有待存内容（true）或保存失败（false）。 */
  flush(guid: string): Promise<boolean> {
    const running = this.jobs.get(guid);
    if (running) return running;
    if (!this.waiting.has(guid)) return Promise.resolve(true);
    let finish!: (ok: boolean) => void;
    const done = new Promise<boolean>((r) => { finish = r; });
    this.jobs.set(guid, done);
    // 第一个请求在当前调用栈内同步发出，窗口关闭前也能送达
    void this.run(guid).then(finish);
    return done;
  }

  private async run(guid: string): Promise<boolean> {
    for (;;) {
      const draft = this.waiting.get(guid);
      if (!draft) {
        this.jobs.delete(guid);
        return true;
      }
      this.waiting.delete(guid);
      this.sending.set(guid, draft);
      this.hooks.status();
      try {
        const { note, conflictGuid } = await this.send(draft);
        this.sending.delete(guid);
        this.failed.delete(guid);
        if (conflictGuid) {
          // 之后的改动都属于副本，不能再写回原笔记
          const rest = this.waiting.get(guid);
          this.waiting.delete(guid);
          this.hooks.conflict(guid, conflictGuid);
          if (rest) this.put({ ...rest, guid: conflictGuid, remoteRev: 0 });
        } else {
          this.hooks.saved(draft, note);
        }
        this.hooks.status();
      } catch {
        this.sending.delete(guid);
        this.waiting.set(guid, { ...draft, ...this.waiting.get(guid) });
        this.failed.add(guid);
        this.jobs.delete(guid);
        this.hooks.status();
        return false;
      }
    }
  }

  async flushAll(): Promise<boolean> {
    const guids = new Set([...this.waiting.keys(), ...this.jobs.keys()]);
    return (await Promise.all([...guids].map((g) => this.flush(g)))).every(Boolean);
  }

  retry(): void { for (const guid of [...this.waiting.keys()]) void this.flush(guid); }
  has(guid: string): boolean { return this.waiting.has(guid) || this.sending.has(guid); }
  get failedCount(): number { return this.failed.size; }
  get busy(): boolean { return this.sending.size > 0; }

  /** 用尚未存入后端的内容覆盖读到的旧内容。 */
  overlay(d: NoteDetail): NoteDetail {
    const draft = { ...this.sending.get(d.guid), ...this.waiting.get(d.guid) };
    // 未存的内容基于旧版本，版本号也要跟着旧的，否则会绕过冲突检查
    return { ...d, remoteRev: draft.remoteRev ?? d.remoteRev, title: draft.title ?? d.title, content: draft.content ?? d.content };
  }
}

export interface SessionView {
  getTitle(): string;
  getHTML(): string;
  isDirty(): boolean;
  /** 显示笔记，返回是否可编辑。 */
  render(d: NoteDetail, keepScroll: boolean): boolean;
  /** 只更新时间等附属信息，不动正文。 */
  updateMeta(item: NoteItem): void;
  /** 编辑器内容不变，改为对应另一条笔记。 */
  setGuid(guid: string): void;
  clear(): void;
}

interface Current {
  note: NoteDetail;
  editable: boolean;
  touched: boolean;            // 上次取出内容后又有输入
  firstTouch: number;
  title: string;               // 上次取出的标题
  captured: string | null;     // 上次取出的正文；null 表示载入后还没取过
  storedTitle: string;         // 后端现有的标题和正文，用于识别外部改动
  storedContent: string;
  rev: number;
  stale: boolean;              // 有未处理的变更通知
}

const IDLE_MS = 800;
const MAX_WAIT_MS = 8000;

export class NoteSession {
  private cur: Current | null = null;
  private seq = 0;
  private timer: ReturnType<typeof setTimeout> | undefined;

  constructor(
    private saver: Saver,
    private view: SessionView,
    private getNote: (guid: string) => Promise<NoteDetail>,
  ) {}

  get guid(): string | null { return this.cur?.note.guid ?? null; }
  get note(): NoteDetail | null { return this.cur?.note ?? null; }
  get editable(): boolean { return this.cur?.editable ?? false; }

  /** 标题或正文有输入时调用。 */
  touch(): void {
    const c = this.cur;
    if (!c?.editable) return;
    if (!c.touched) { c.touched = true; c.firstTouch = Date.now(); }
    clearTimeout(this.timer);
    const left = c.firstTouch + MAX_WAIT_MS - Date.now();
    this.timer = setTimeout(() => this.capture(), Math.max(0, Math.min(IDLE_MS, left)));
  }

  /** 同步取出当前改动并交给保存队列。 */
  capture(): void {
    clearTimeout(this.timer);
    const c = this.cur;
    if (!c?.touched) return;
    c.touched = false;
    const draft: Draft = { guid: c.note.guid, remoteRev: c.note.remoteRev };
    const title = this.view.getTitle();
    if (title !== c.title) draft.title = c.title = title;
    // isDirty 只与载入时比较；存过一次后改为与上次取出的内容比较，撤销回原文也能存上
    if (c.captured !== null || this.view.isDirty()) {
      const html = this.view.getHTML();
      if (html !== c.captured) draft.content = c.captured = html;
    }
    if (draft.title === undefined && draft.content === undefined) return;
    c.rev++;
    this.saver.put(draft);
  }

  /** 切换笔记。返回 false 表示期间又切到了别处。 */
  async open(guid: string): Promise<boolean> {
    const seq = ++this.seq;
    this.capture();
    await this.saver.flush(guid);
    const d = await this.getNote(guid);
    if (seq !== this.seq) return false;
    this.capture(); // 等待期间旧笔记仍可输入
    this.show(d, false);
    return true;
  }

  /** 用历史版本替换当前内容并保存；编辑器重新载入。 */
  replace(v: { title: string; content: string }): void {
    const c = this.cur;
    if (!c?.editable) return;
    this.capture();
    this.saver.put({ guid: c.note.guid, remoteRev: c.note.remoteRev, title: v.title, content: v.content });
    this.show({ ...c.note, title: v.title, content: v.content }, false);
  }

  close(): void {
    this.seq++;
    this.capture();
    this.cur = null;
    this.view.clear();
  }

  /** 保存成功后由 Saver 回调。 */
  onSaved(draft: Draft, item: NoteItem): void {
    const c = this.cur;
    if (!c || c.note.guid !== draft.guid) return;
    if (draft.title !== undefined) c.storedTitle = draft.title;
    if (draft.content !== undefined) c.storedContent = draft.content;
    c.note = { ...c.note, updateTime: item.updateTime, digest: item.digest };
    this.view.updateMeta(c.note);
    if (c.stale && !c.touched && !this.saver.has(draft.guid)) void this.refresh();
  }

  /** 原笔记已被远端更新，本机内容另存成了副本：编辑器转为编辑副本，空闲后重新载入。 */
  onConflict(guid: string, copy: string): boolean {
    const c = this.cur;
    if (!c || c.note.guid !== guid) return false;
    c.note = { ...c.note, guid: copy, remoteRev: 0 };
    c.stale = true;
    this.view.setGuid(copy);
    if (!c.touched) setTimeout(() => { if (this.cur === c) void this.refresh(); });
    return true;
  }

  /** 后端通知当前笔记可能变了：有未存内容时推迟，内容没变（多半是自己保存的）不重载。 */
  async refresh(): Promise<void> {
    const c = this.cur;
    if (!c) return;
    const busy = () => c.touched || this.saver.has(c.note.guid);
    c.stale = true;
    if (busy()) return;
    c.stale = false;
    const rev = c.rev;
    let d: NoteDetail;
    try { d = await this.getNote(c.note.guid); } catch { return; }
    if (this.cur !== c) return;
    if (busy() || c.rev !== rev) {
      c.stale = true;
      if (!busy()) void this.refresh();
      return;
    }
    const n = c.note;
    const same = d.content === c.storedContent && d.title === c.storedTitle
      && d.trashed === n.trashed && d.encrypted === n.encrypted && d.type === n.type && d.contentReady === n.contentReady;
    if (same) {
      c.note = d;
      this.view.updateMeta(d);
    } else {
      this.show(d, true);
    }
  }

  private show(stored: NoteDetail, keepScroll: boolean): void {
    clearTimeout(this.timer);
    const d = this.saver.overlay(stored);
    const editable = this.view.render(d, keepScroll);
    this.cur = {
      note: d, editable, touched: false, firstTouch: 0, title: d.title, captured: null,
      storedTitle: stored.title, storedContent: stored.content, rev: 0, stale: false,
    };
  }
}
