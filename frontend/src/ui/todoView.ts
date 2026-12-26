// 待办视图：盖在主卡片上，按笔记分组列出散在各处的待办，可直接勾选和添加。
import { api, UNFILED, type NotebookList, type TodoFilter, type TodoGroup, type TodoItem } from '../api';
import { h, icon, iconButton } from './dom';
import { headline, listDate } from './format';
import { highlight } from './highlight';
import { flattenBooks } from './sidebar';
import './todo.css';
import { attempt, toast } from './toast';

interface Callbacks {
  /** 执行一次写入。实现方须先把编辑器里未保存的内容存好，存不上就抛出错误。 */
  write(guid: string, fn: () => Promise<void>): Promise<void>;
  open(guid: string, todo?: TodoItem): void;
}

const FILTERS: [string, TodoFilter][] = [['未完成', 'open'], ['已完成', 'done'], ['全部', 'all']];
const LIMIT = 50; // 每组先显示的项数
const FOLDED = 'todo-folded';

const keyOf = (t: TodoItem) => `${t.index}\n${t.text}`;
/** 与后端提取待办文字的规则一致，用来找到刚添加的一项。 */
const norm = (s: string) => s.replace(/[\u200b\ufeff\u2060]/g, '').replace(/[\u00a0\t]/g, ' ').trim();
const matches = (t: TodoItem, f: TodoFilter) => f === 'all' || t.done === (f === 'done');

interface Row { el: HTMLElement; check: HTMLButtonElement; text: HTMLElement; go: HTMLButtonElement; item: TodoItem; query: string }

/** 一条笔记的待办。元素一直复用：刷新时不丢焦点、选中的文字和正在输入的内容。 */
class Group {
  readonly el: HTMLElement;
  readonly kept = new Set<string>(); // 刚勾选或添加的项，不再符合筛选也留在原位
  readonly added: string[] = [];     // 已添加、等刷新后定位的项
  rows: Row[] = [];
  expanded = false;
  current: Row | null = null;        // 组内可用 Tab 到达的一项
  private fold = iconButton('down', '折叠或展开', () => this.view.toggleFold(this));
  private title = h('button', { class: 'todo-title', attrs: { type: 'button', title: '打开笔记' }, on: { click: () => this.view.open(this) } });
  private meta = h('span', { class: 'todo-meta' });
  private count = h('span', { class: 'todo-progress' });
  private bar = h('i');
  private list = h('div', { class: 'todo-rows', attrs: { role: 'group' } });
  private more = h('button', { class: 'todo-more', attrs: { type: 'button' }, on: { click: () => this.showRest() } });
  private addBtn: HTMLButtonElement;
  private input = h('input', { attrs: { type: 'text', maxlength: '1000', placeholder: '输入待办，回车添加，Esc 取消', 'aria-label': '新待办' } });
  private form = h('div', { class: 'todo-form', attrs: { hidden: '' } }, h('span', { class: 'todo-box' }), this.input);

  constructor(private view: TodoView, public data: TodoGroup) {
    this.fold.classList.add('todo-fold');
    this.addBtn = h('button', { class: 'todo-add', attrs: { type: 'button' }, on: { click: () => this.edit(true) } }, icon('plus'), '添加待办');
    this.el = h('section', { class: 'todo-group', attrs: { 'data-guid': data.note.guid } },
      h('header', { class: 'todo-head' }, this.fold, this.title, this.meta, this.count, h('span', { class: 'todo-bar', attrs: { 'aria-hidden': 'true' } }, this.bar)),
      this.list, this.form, this.addBtn);
    this.input.addEventListener('keydown', (e) => {
      if (e.isComposing || e.keyCode === 229 || (e.key !== 'Enter' && e.key !== 'Escape')) return;
      e.preventDefault();
      if (e.key === 'Enter') { this.submit(); return; }
      this.input.value = '';
      this.edit(false);
      this.addBtn.focus();
    });
    this.input.addEventListener('blur', () => { if (!this.input.value && document.hasFocus()) this.edit(false); });
  }

  get guid(): string { return this.data.note.guid; }
  /** 输入框开着，或有刚添加还没定位的项：不能移除。 */
  get busy(): boolean { return !this.form.hidden || this.added.length > 0; }

  update(data: TodoGroup): void {
    this.data = data;
    for (const text of this.added.splice(0)) {
      const it = data.items.findLast((t) => norm(t.text) === text);
      if (it) this.kept.add(keyOf(it));
      else if (this.view.query) toast('已添加；它不含搜索的文字，所以没有显示');
    }
    this.render();
  }

  render(): void {
    const { note, notebook, editable } = this.data;
    const { filter, query } = this.view;
    const { title } = headline(note);
    this.title.replaceChildren(...highlight(title, query));
    this.meta.textContent = `${notebook} · ${listDate(note.updateTime)}`;
    this.meta.title = this.meta.textContent;
    this.list.setAttribute('aria-label', title);
    this.showCount();
    const folded = this.view.isFolded(this.guid);
    this.el.classList.toggle('folded', folded);
    this.fold.setAttribute('aria-expanded', String(!folded));
    this.el.classList.toggle('readonly', !editable);
    this.addBtn.hidden = !editable || folded || !this.form.hidden;

    const shown = folded ? [] : this.data.items.filter((t) => matches(t, filter) || this.kept.has(keyOf(t)));
    const cut = this.expanded || shown.length <= LIMIT ? shown.length : LIMIT;
    const head = shown.slice(0, cut), tail = shown.slice(cut).filter((t) => this.kept.has(keyOf(t)));
    const rest = shown.length - cut - tail.length;
    this.more.textContent = `显示其余 ${rest} 项`;
    this.place(head, rest > 0, tail);
  }

  showCount(): void {
    const { open, done } = this.data;
    this.count.textContent = `${done}/${open + done}`;
    this.count.title = `已完成 ${done} 项，共 ${open + done} 项`;
    this.bar.style.width = `${(done / Math.max(1, open + done)) * 100}%`;
  }

  /** 按文字复用原有的行，只增删有变化的部分。 */
  private place(head: TodoItem[], more: boolean, tail: TodoItem[]): void {
    const hadFocus = this.rows.some((r) => r.check === document.activeElement);
    const pool = new Map<string, Row[]>();
    for (const r of this.rows) pool.get(r.item.text)?.push(r) ?? pool.set(r.item.text, [r]);
    const take = (item: TodoItem): Row => {
      const same = pool.get(item.text);
      const i = same?.findIndex((r) => r.item.index === item.index) ?? -1;
      const row = same?.length ? same.splice(Math.max(0, i), 1)[0] : this.view.newRow(this);
      this.fill(row, item);
      return row;
    };
    const top = head.map(take), bottom = tail.map(take);
    for (const left of pool.values()) for (const r of left) r.el.remove();
    this.rows = [...top, ...bottom];
    if (!more) this.more.remove();
    let next = this.list.firstElementChild;
    for (const el of [...top.map((r) => r.el), ...(more ? [this.more] : []), ...bottom.map((r) => r.el)]) {
      if (el === next) next = next.nextElementSibling;
      else this.list.insertBefore(el, next);
    }
    if (!this.current || !this.rows.includes(this.current)) this.setCurrent(this.rows[0] ?? null);
    if (hadFocus && document.activeElement === document.body) this.current?.check.focus({ preventScroll: true });
  }

  private fill(row: Row, item: TodoItem): void {
    const { query } = this.view;
    if (row.item.text !== item.text || row.query !== query || !row.text.firstChild) row.text.replaceChildren(...highlight(item.text, query));
    row.item = item;
    row.query = query;
    row.check.setAttribute('aria-label', item.text);
    row.check.setAttribute('aria-disabled', String(!this.data.editable));
    row.check.title = this.data.editable ? '空格勾选，回车打开笔记' : '这条笔记只能查看';
    this.showDone(row);
  }

  showDone(row: Row): void {
    row.check.setAttribute('aria-checked', String(row.item.done));
    row.el.classList.toggle('done', row.item.done);
  }

  setCurrent(row: Row | null): void {
    for (const r of [this.current, row]) if (r) r.check.tabIndex = r.go.tabIndex = r === row ? 0 : -1;
    this.current = row;
  }

  private showRest(): void {
    const at = LIMIT;
    this.expanded = true;
    this.render();
    this.rows[at]?.check.focus({ preventScroll: true });
  }

  private edit(on: boolean): void {
    this.form.hidden = !on;
    this.addBtn.hidden = on || !this.data.editable || this.view.isFolded(this.guid);
    if (on) this.input.focus();
  }

  private submit(): void {
    const text = norm(this.input.value);
    if (!text) return;
    this.input.value = '';
    void this.send(text);
  }

  private async send(text: string): Promise<void> {
    if (await this.view.add(this, text)) return;
    // 没加成功的文字要还给用户
    if (!this.form.hidden && !this.input.value) this.input.value = text;
    else toast(`没有添加：${text.length > 60 ? `${text.slice(0, 60)}…` : text}`, { label: '重试', run: () => void this.send(text) });
  }
}

export class TodoView {
  readonly el: HTMLElement;
  filter: TodoFilter = 'open';
  query = '';
  private book = '';
  private groups = new Map<string, Group>();
  private order: Group[] = [];
  private rowOf = new WeakMap<Element, { group: Group; row: Row }>();
  private folded = new Set<string>(JSON.parse(localStorage.getItem(FOLDED) ?? '[]') as string[]);
  private foldedHits = new Set<string>(); // 搜索时一律先展开，折叠只对这次搜索有效
  private total = h('span', { class: 'todo-total', attrs: { role: 'status' } });
  private tabs: HTMLButtonElement[];
  private books = h('select', { attrs: { 'aria-label': '笔记本' } });
  private booksKey = '';
  private search = h('input', { attrs: { type: 'search', placeholder: '搜索待办', 'aria-label': '搜索待办' } });
  private empty = h('p', { class: 'empty', attrs: { hidden: '' } });
  private body = h('div', { class: 'todo-body', attrs: { tabindex: '-1' } });
  private scroll = 0;
  private seq = 0;
  private reset: number | null = 0;       // 非空时下次显示按新顺序排列，并滚到该位置
  private writes = 0;                     // 写入次数，用来识别读取期间又有写入
  private pending = 0;
  private queue: Promise<unknown> = Promise.resolve(); // 写入逐个执行，连点同一项时顺序不乱
  private timer: ReturnType<typeof setTimeout> | undefined;

  /** lead 放在标题左侧（笔记本栏开关）。 */
  constructor(private cb: Callbacks, lead: HTMLElement) {
    this.tabs = FILTERS.map(([label, f]) => h('button', {
      attrs: { type: 'button', role: 'radio', 'data-filter': f }, on: { click: () => { if (f !== this.filter) { this.filter = f; this.markTabs(); this.restart(); } } },
    }, label));
    this.el = h('section', { class: 'todos', attrs: { 'aria-label': '待办', hidden: '' } },
      h('header', { class: 'todos-head' },
        h('div', { class: 'todos-name' }, lead, h('h1', {}, '待办'), this.total),
        h('div', { class: 'todos-tools' },
          h('div', { class: 'segment', attrs: { role: 'radiogroup', 'aria-label': '筛选' } }, ...this.tabs),
          this.books, h('label', { class: 'search' }, icon('search'), this.search))),
      this.body);
    this.markTabs();
    this.body.append(this.empty);
    this.books.addEventListener('change', () => { this.book = this.books.value; this.restart(); });
    const apply = () => {
      clearTimeout(this.timer);
      const q = this.search.value.trim();
      if (q === this.query) return;
      this.query = q;
      this.foldedHits.clear();
      this.restart();
    };
    this.search.addEventListener('input', () => { clearTimeout(this.timer); this.timer = setTimeout(apply, 200); });
    this.search.addEventListener('keydown', (e) => {
      if (e.isComposing || !['Escape', 'Enter', 'ArrowDown'].includes(e.key)) return;
      e.preventDefault();
      if (e.key === 'Escape') this.search.value = '';
      apply();
      if (e.key === 'ArrowDown') this.body.querySelector<HTMLElement>('.todo-check')?.focus();
    });
    this.body.addEventListener('click', (e) => {
      const at = this.find(e.target);
      if (!at) return;
      const button = (e.target as Element).closest('button');
      if (button === at.row.check) this.toggle(at.group, at.row);
      else if (button === at.row.go) this.open(at.group, at.row.item);
    });
    this.body.addEventListener('focusin', (e) => {
      const at = this.find(e.target);
      if (at) at.group.setCurrent(at.row);
    });
    this.body.addEventListener('keydown', (e) => this.onKey(e));
  }

  get isOpen(): boolean { return !this.el.hidden; }

  /** 显示视图。before 完成后才读取（先等编辑器保存）。 */
  show(before: Promise<unknown>): void {
    this.el.hidden = false;
    this.kept();
    this.reset = this.scroll;
    this.queue = Promise.all([this.queue, before]);
    void this.load();
  }

  hide(): void {
    if (!this.isOpen) return;
    this.scroll = this.body.scrollTop;
    this.seq++;
    this.el.hidden = true;
  }

  /** 等到已发出的写入全部完成。 */
  async idle(): Promise<void> { while (this.pending) await this.queue; }

  focus(): void { this.body.focus({ preventScroll: true }); }
  focusSearch(): void { this.search.focus(); this.search.select(); }

  setBooks({ books }: NotebookList): void {
    const options: [string, string][] = [['', '全部笔记本'], [UNFILED, '未分类'],
      ...flattenBooks(books).map(({ book, depth }): [string, string] => [book.guid, '\u3000'.repeat(depth) + (book.name || '未命名笔记本')])];
    const key = JSON.stringify(options);
    if (key === this.booksKey) return; // 避免收起正展开的下拉框
    this.booksKey = key;
    this.books.replaceChildren(...options.map(([value, label]) => h('option', { attrs: { value } }, label)));
    if (!options.some(([v]) => v === this.book)) { this.book = ''; if (this.isOpen) this.restart(); }
    this.books.value = this.book;
  }

  /** 笔记有变化时调用：就地更新，不改变顺序和滚动位置。 */
  reload(): void { if (this.isOpen) void this.load(); }

  /** 换了筛选条件：从头排列。 */
  private restart(): void {
    this.kept();
    this.reset = 0;
    void this.load();
  }

  private kept(): void { for (const g of this.groups.values()) g.kept.clear(); }

  private async load(): Promise<void> {
    const seq = ++this.seq;
    for (;;) {
      await this.idle();
      await this.queue;
      if (seq !== this.seq) return;
      const { writes, filter } = this;
      const all = [...this.groups.values()].some((g) => g.kept.size || g.busy); // 留在原位的项要靠完整数据定位
      let data: TodoGroup[] = [];
      const ok = await attempt('读取待办', async () => {
        data = await api.listTodos({ filter: all ? 'all' : filter, notebookGuid: this.book, query: this.query });
      });
      if (seq !== this.seq || !ok) return;
      if (writes !== this.writes) continue; // 读取期间又勾选过，这份数据已经旧了
      this.render(data);
      return;
    }
  }

  private render(data: TodoGroup[]): void {
    const fresh = new Map(data.map((d) => [d.note.guid, d]));
    const next: Group[] = [];
    for (const g of this.reset === null ? this.order : []) if (fresh.has(g.guid) || g.busy) next.push(g);
    for (const d of data) {
      let g = this.groups.get(d.note.guid);
      if (g && next.includes(g)) continue;
      if (!g) {
        if (!d.items.some((t) => matches(t, this.filter))) continue;
        this.groups.set(d.note.guid, g = new Group(this, d));
      }
      next.push(g);
    }
    if (this.reset !== null) for (const g of this.order) if (g.busy && !next.includes(g)) next.push(g);

    this.order = next.filter((g) => {
      const d = fresh.get(g.guid);
      if (!d) g.added.length = 0; // 不在结果里，不用再找
      const stay = g.busy || !!d && d.items.some((t) => matches(t, this.filter) || g.kept.has(keyOf(t)));
      if (stay && d) g.update(d);
      return stay;
    });
    const live = new Set(this.order);
    for (const [guid, g] of this.groups) if (!live.has(g)) { g.el.remove(); this.groups.delete(guid); }
    let at = this.body.firstElementChild;
    for (const { el } of this.order) {
      if (el === at) at = at.nextElementSibling;
      else this.body.insertBefore(el, at);
    }
    this.empty.hidden = this.order.length > 0;
    this.empty.textContent = this.emptyText();
    this.showTotal();
    if (this.reset !== null) this.body.scrollTop = this.reset;
    this.reset = null;
  }

  private emptyText(): string {
    if (this.query) return '没有找到相关待办';
    if (this.filter === 'done') return '还没有已完成的待办';
    const where = this.book ? '这个笔记本里' : '';
    return this.filter === 'open' ? `${where}没有未完成的待办` : `${where}还没有待办。在笔记里插入待办清单，就会汇总到这里`;
  }

  private showTotal(): void {
    let n = 0;
    for (const g of this.order) for (const t of g.data.items) if (matches(t, this.filter)) n++;
    this.total.textContent = this.order.length ? `${n} 项` : '';
  }

  private markTabs(): void {
    for (const b of this.tabs) b.setAttribute('aria-checked', String(b.dataset.filter === this.filter));
  }

  // —— 供各组调用 ——

  newRow(group: Group): Row {
    const check = h('button', { class: 'todo-check', attrs: { type: 'button', role: 'checkbox', tabindex: '-1' } }, h('span', { class: 'todo-box' }));
    const text = h('div', { class: 'todo-text' });
    const go = h('button', { class: 'todo-go', attrs: { type: 'button', tabindex: '-1', title: '打开笔记并定位到这一项' } }, '打开');
    const row: Row = { el: h('div', { class: 'todo-row' }, check, text, go), check, text, go, item: { index: -1, text: '', done: false }, query: '' };
    this.rowOf.set(row.el, { group, row });
    return row;
  }

  private sets(): Set<string> { return this.query ? this.foldedHits : this.folded; }
  isFolded(guid: string): boolean { return this.sets().has(guid); }
  toggleFold(g: Group): void {
    const set = this.sets();
    if (!set.delete(g.guid)) set.add(g.guid);
    localStorage.setItem(FOLDED, JSON.stringify([...this.folded]));
    g.render();
  }

  open(g: Group, item?: TodoItem): void { this.cb.open(g.guid, item); }

  async add(g: Group, text: string): Promise<boolean> {
    const ok = await this.write('添加待办', g.guid, async () => {
      await api.addTodo(g.guid, text);
      g.added.push(text);
    });
    this.reload();
    return ok;
  }

  private toggle(g: Group, row: Row): void {
    const { item } = row;
    if (!g.data.editable) { toast('这条笔记只能查看，不能勾选'); return; }
    const done = !item.done;
    const set = (v: boolean) => {
      item.done = v;
      g.data.done += v ? 1 : -1;
      g.data.open -= v ? 1 : -1;
      if (row.item === item) g.showDone(row);
      g.showCount();
      this.showTotal();
    };
    g.kept.add(keyOf(item));
    set(done);
    void this.write(done ? '勾选' : '取消勾选', g.guid, () => api.setTodoDone(g.guid, item.index, item.text, done)).then((ok) => {
      if (ok) return;
      if (item.done === done) set(!done);
      this.reload();
    });
  }

  private write(what: string, guid: string, fn: () => Promise<void>): Promise<boolean> {
    this.writes++;
    this.pending++;
    const job = this.queue.then(() => attempt(what, () => this.cb.write(guid, fn)));
    this.queue = job.then(() => { this.pending--; });
    return job;
  }

  private find(target: EventTarget | null) {
    const el = (target as Element | null)?.closest?.('.todo-row');
    return el ? this.rowOf.get(el) : undefined;
  }

  /** 勾选框上：上下键移动（可跨笔记），回车打开；空格由按钮自己处理。 */
  private onKey(e: KeyboardEvent): void {
    const at = this.find(e.target);
    if (!at || e.target !== at.row.check || e.ctrlKey || e.altKey || e.metaKey || e.shiftKey) return;
    if (e.key === 'Enter') { e.preventDefault(); this.open(at.group, at.row.item); return; }
    if (!['ArrowDown', 'ArrowUp', 'Home', 'End'].includes(e.key)) return;
    e.preventDefault();
    const all = this.order.flatMap((g) => g.rows);
    const i = all.indexOf(at.row);
    const to = { ArrowDown: i + 1, ArrowUp: i - 1, Home: 0, End: all.length - 1 }[e.key]!;
    all[to]?.check.focus();
  }
}
