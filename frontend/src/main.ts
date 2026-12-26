// 入口：把列表、笔记本栏、编辑区和自动保存接到一起。
import './theme';
import { comboOf, DEFAULT_KEYMAP, lookup, NATIVE_EDIT, refreshTips, shortcut, tip, type Keymap } from './keys';
import { agent, api, on, UNFILED, type Notebook, type NotebookList, type NoteItem, type Sort, type State, type TodoItem } from './api';
import { watchConfirms } from './ui/agentConfirm';
import { Banner } from './ui/banner';
import { batchText, runBatch } from './ui/batch';
import { openDialog, openInfo } from './ui/dialog';
import { printDocument, printNote } from './print';
import { fullTime } from './ui/format';
import { openHistory } from './ui/history';
import { h, icon, iconButton, type IconName } from './ui/dom';
import { EditorPane } from './ui/editorPane';
import './ui/extras.css';
import { openMenu, type MenuItem } from './ui/menu';
import { enableNoteDrag } from './ui/noteDrag';
import { NoteList } from './ui/noteList';
import { NoteSession, Saver } from './ui/session';
import { flattenBooks, Sidebar, type Place } from './ui/sidebar';
import { SettingsPage } from './ui/settings';
import { Columns } from './ui/split';
import { TodoView } from './ui/todoView';
import { attempt, toast } from './ui/toast';
import { viewerOpen } from './ui/viewer';

// —— 界面状态 ——
let place: Place = { scope: 'all' };
let sort: Sort = localStorage.getItem('sort') === 'create' ? 'create' : 'update';
let query = '';
let state: State | null = null;
let books: NotebookList = { all: 0, unfiled: 0, trash: 0, todos: 0, books: [] };
let listed = new Set<string>(); // 列表中的笔记

// —— 组件 ——
const search = h('input', { attrs: { type: 'search', placeholder: '搜索', 'aria-label': '搜索笔记', title: '搜索' } });
tip(search, '搜索', 'search');
const pane: EditorPane = new EditorPane({
  style: styleMenu, more: moreMenu, focus: () => setFocusMode(!focusMode),
  changed: () => session.touch(),
  restore: (guid) => void restore(guid),
});
const saver = new Saver(api.saveNote, {
  saved: (draft, item) => {
    session.onSaved(draft, item);
    list.update(item);
    refreshSoon();
  },
  conflict: (guid, copy) => {
    if (session.onConflict(guid, copy)) list.select(copy);
    toast('这条笔记刚在手机上改过，电脑上的内容已另存为“冲突副本”');
    refreshSoon();
  },
  status: () => {
    banner.setFailed(saver.failedCount);
    const guid = session.guid;
    if (guid && !saver.busy) pane.setSaveState(saver.has(guid) ? '保存失败' : '已保存');
    clearTimeout(retryTimer);
    if (saver.failedCount && !saver.busy) retryTimer = setTimeout(() => saver.retry(), 10_000);
  },
});
let retryTimer: ReturnType<typeof setTimeout> | undefined;
const session: NoteSession = new NoteSession(saver, pane, api.getNote);

const list = new NoteList({
  open: (guid) => void open(guid),
  menu: noteMenu,
  multi: showMulti,
  remove: (items) => void trash(items),
  edit: () => pane.focusBody(),
});
const sidebar = new Sidebar({ pick, todos: openTodos, addBook: () => newBook(), bookMenu, sync: () => void attempt('同步', api.syncNow), account: accountMenu, settings: () => void settings.open() });
const settings: SettingsPage = new SettingsPage({ login: () => void login(), relogin, logout: () => void attempt('退出登录', api.logout), closed: () => list.el.focus({ preventScroll: true }), keymap: applyKeymap });
const banner = new Banner({ login: () => void login(), relogin, retry: () => saver.retry() });

const placeName = h('h1', { class: 'place-title' });
const toggleBtn = tip(iconButton('sidebar', '显示或隐藏笔记本栏', () => setSidebar(!sidebarOpen)), '显示或隐藏笔记本栏', 'sidebar');
const sortBtn = iconButton('sort', '排序', () => openMenu(sortBtn, ([['update', '按修改时间'], ['create', '按创建时间']] as const).map(([value, label]) => ({
  label, checked: sort === value, run: () => { sort = value; localStorage.setItem('sort', sort); list.scrollToTop(); void refresh(); },
})), { label: '排序' }));
sortBtn.setAttribute('aria-haspopup', 'menu');
const todoToggle = tip(iconButton('sidebar', '显示或隐藏笔记本栏', () => setSidebar(!sidebarOpen)), '显示或隐藏笔记本栏', 'sidebar');
const todos: TodoView = new TodoView({
  // 笔记可能正开着：先存好编辑器里的内容；写入后编辑器随 notes-changed 重新载入
  write: async (guid, fn) => {
    if (session.guid === guid) session.capture();
    if (!await saver.flush(guid)) throw new Error('这条笔记还有内容没保存成功');
    await fn();
  },
  open: (guid, todo) => void openFromTodos(guid, todo),
}, todoToggle);
const scrim = h('div', { class: 'scrim', on: { click: () => setSidebar(false) } });

const columns = new Columns(() => shell, () => sidebarOpen && !narrow.matches);

const listPane = h('section', { class: 'list-pane', attrs: { 'aria-label': '笔记' } },
  h('header', { class: 'list-head' }, toggleBtn, placeName, sortBtn, tip(iconButton('plus', '新建笔记', () => void create()), '新建笔记', 'new')),
  h('label', { class: 'search' }, icon('search'), search),
  list.el);
const shell: HTMLElement = h('div', { class: 'shell' },
  sidebar.el, columns.sideHandle, scrim,
  h('div', { class: 'card' },
    listPane,
    columns.listHandle, pane.el,
    todos.el, settings.el));
document.getElementById('app')!.append(banner.el, shell);

// —— 笔记本栏开关：窄窗口时浮在列表上方，选完自动收起 ——
const narrow = matchMedia('(max-width: 999px)');
let sidebarOpen = false;
function setSidebar(open: boolean): void {
  if (!narrow.matches) localStorage.setItem('sidebar', open ? '1' : '0');
  showSidebar(open);
}
function showSidebar(open: boolean): void {
  sidebarOpen = open;
  shell.classList.toggle('sidebar-open', open);
  for (const b of [toggleBtn, todoToggle]) b.setAttribute('aria-expanded', String(open));
  columns.layout();
}
const fitSidebar = () => showSidebar(!narrow.matches && localStorage.getItem('sidebar') !== '0');
narrow.addEventListener('change', fitSidebar);
fitSidebar();

// —— 列表刷新 ——
let refreshSeq = 0;
let batching = false;
let refreshTimer: ReturnType<typeof setTimeout> | undefined;

/** 合并短时间内的多次刷新；首次同步时事件很密。 */
function refreshSoon(): void {
  if (batching) return; // 批量操作结束后统一刷新
  refreshTimer ??= setTimeout(() => void refresh(), 150);
}

async function refresh(): Promise<void> {
  clearTimeout(refreshTimer);
  refreshTimer = undefined;
  const seq = ++refreshSeq;
  await attempt('读取笔记列表', async () => {
    const [nb, items] = await Promise.all([api.listNotebooks(), api.listNotes({ ...place, query, sort })]);
    if (seq !== refreshSeq) return;
    books = nb;
    if (place.scope === 'book' && !nb.books.some((b) => b.guid === place.notebookGuid)) { pick({ scope: 'all' }); return; }
    listed = new Set(items.map((n) => n.guid));
    list.setItems(items, sort, emptyText(), query);
    renderPlace();
    todos.reload();
  });
}

function emptyText(): string {
  if (query) return '没有找到相关笔记';
  if (state?.firstSync) return '正在同步笔记…';
  return place.scope === 'trash' ? '最近删除是空的' : '还没有笔记';
}

function renderPlace(): void {
  const name = place.scope === 'book' ? books.books.find((b) => b.guid === place.notebookGuid)?.name || '未命名笔记本'
    : { all: '全部', unfiled: '未分类', trash: '最近删除' }[place.scope];
  placeName.textContent = placeName.title = name;
  search.placeholder = `搜索${name}`;
  sidebar.render(books, todos.isOpen ? 'todos' : place);
  todos.setBooks(books);
}

function pick(p: Place): void {
  settings.close();
  closeTodos();
  place = p;
  if (list.multi) { list.select(null); pane.clear(); }
  if (narrow.matches) setSidebar(false);
  renderPlace();
  list.scrollToTop();
  void refresh();
}

// —— 待办视图 ——
/** 视图盖住的部分不能用 Tab 进入，也不响应按键；不隐藏它们，滚动位置得以保留。 */
function coverPanes(on: boolean): void {
  for (const el of [listPane, columns.listHandle, pane.el]) el.toggleAttribute('inert', on);
}

function openTodos(): void {
  settings.close();
  if (focusMode) setFocusMode(false);
  if (narrow.matches) setSidebar(false);
  if (todos.isOpen) return;
  session.capture();
  coverPanes(true);
  todos.show(saver.flushAll());
  renderPlace();
  if (!sidebar.el.contains(document.activeElement)) todos.focus();
}

function closeTodos(): void {
  if (!todos.isOpen) return;
  todos.hide();
  coverPanes(false);
  renderPlace();
}

async function openFromTodos(guid: string, todo?: TodoItem): Promise<void> {
  await todos.idle();
  closeTodos();
  if (!listed.has(guid)) { // 当前列表里没有这条笔记
    place = { scope: 'all' };
    search.value = query = '';
    await refresh();
  }
  await open(guid);
  if (session.guid !== guid) return;
  await session.refresh(); // 刚勾选过的话，编辑器里可能还是旧内容
  if (todo && session.guid === guid) pane.revealTodo(todo);
}

// —— 笔记操作 ——
async function open(guid: string): Promise<void> {
  if (guid === session.guid && !opening) {
    if (query) pane.showSearch(query);
    return;
  }
  opening = guid;
  list.select(guid, true);
  const ok = await attempt('打开笔记', () => session.open(guid));
  if (opening !== guid) return;
  opening = null;
  if (!ok) list.select(session.guid);
  else if (query) pane.showSearch(query);
}
let opening: string | null = null;

async function create(): Promise<void> {
  closeTodos();
  await attempt('新建笔记', async () => {
    const note = await api.createNote(place.scope === 'book' ? place.notebookGuid! : UNFILED);
    if (query) { search.value = query = ''; }
    if (place.scope === 'trash') pick({ scope: 'all' });
    await refresh();
    await open(note.guid);
    pane.focusTitle();
  });
}

async function trash(items: NoteItem[]): Promise<void> {
  if (items.length > 1) return trashMany(items);
  if (!items.length || items[0].trashed) return;
  const { guid } = items[0];
  if (guid === session.guid) session.capture();
  if (!await saver.flush(guid)) { toast('这条笔记还没有保存成功，暂不能删除'); return; }
  const isOpen = guid === session.guid;
  const next = list.neighbour([guid]);
  if (!await attempt('删除', () => api.trashNote(guid))) return;
  if (isOpen && guid === session.guid) {
    if (next) await open(next);
    else { session.close(); list.select(null); }
  }
  await refresh();
  toast('已移入最近删除', { label: '撤销', run: () => void restore(guid, true) });
}

async function restore(guid: string, reopen = false): Promise<void> {
  if (!await attempt('恢复', () => api.restoreNote(guid))) return;
  await refresh();
  if (reopen) await open(guid);
  else if (guid === session.guid) await session.refresh();
  if (!reopen) toast('笔记已恢复');
}

// —— 多条笔记的操作：逐条调用，完成后统一刷新并说明结果 ——

/** 执行并提示结果。okText 为空串时成功不提示。 */
async function batch(what: string, items: NoteItem[], fn: (n: NoteItem) => Promise<unknown>, okText?: string, undo?: (done: NoteItem[]) => void): Promise<void> {
  if (batching) { toast('上一个操作还没有完成，请稍候'); return; }
  batching = true;
  const r = await runBatch(items, fn);
  batching = false;
  await refresh();
  const text = batchText(what, r, okText);
  if (text) toast(text, undo && r.done.length ? { label: '撤销', run: () => undo(r.done) } : undefined);
}

async function trashMany(items: NoteItem[]): Promise<void> {
  const next = list.neighbour(items.map((n) => n.guid));
  await batch('删除', items.filter((n) => !n.trashed), async (n) => {
    if (!await saver.flush(n.guid)) throw new Error('内容还没有保存成功');
    await api.trashNote(n.guid);
  }, undefined, (done) => void restoreMany(done));
  if (next && !session.guid && !opening && !list.multi) await open(next);
}

const restoreMany = (items: NoteItem[]) => batch('恢复', items, (n) => api.restoreNote(n.guid));

const setPin = (items: NoteItem[], on: boolean) =>
  batch(on ? '置顶' : '取消置顶', items.filter((n) => n.stickTop !== on), (n) => api.setStickTop(n.guid, on), items.length > 1 ? undefined : '');

function move(items: NoteItem[], book: string): void {
  const rest = items.filter((n) => n.notebookGuid !== book);
  if (!rest.length) return;
  const name = book === UNFILED ? '未分类' : books.books.find((b) => b.guid === book)?.name || '未命名笔记本';
  void batch('移动', rest, (n) => api.moveNote(n.guid, book), `已移动${rest.length > 1 ? ` ${rest.length} 条笔记` : ''}到「${name}」`);
}

/** 多选时编辑区改为显示数量和操作按钮。正在编辑的笔记先交给保存队列再收起。 */
function showMulti(items: NoteItem[]): void {
  opening = null;
  session.close();
  if (!items.length) return;
  const button = (label: string, ic: IconName, run: (at: HTMLElement) => void, cls = '') => {
    const b = h('button', { class: `multi-btn ${cls}`, attrs: { type: 'button' }, on: { click: () => run(b) } }, icon(ic), label);
    return b;
  };
  const allPinned = items.every((n) => n.stickTop);
  const focused = document.activeElement?.closest('.multi') ? document.activeElement.textContent : null;
  const buttons = items[0].trashed
    ? [button('恢复', 'restore', () => void restoreMany(list.pickedItems))]
    : [
      button('移动到笔记本…', 'move', (at) => moveMenu(list.pickedItems, at)),
      button(allPinned ? '取消置顶' : '置顶', 'pin', () => void setPin(list.pickedItems, !allPinned)),
      button('删除', 'trash', () => void trash(list.pickedItems), 'danger'),
    ];
  buttons.push(button('取消选择', 'close', () => { list.cancelMulti(); list.el.focus(); }));
  pane.showMulti(h('p', { attrs: { role: 'status' } }, `已选中 ${items.length} 条笔记`), h('div', { class: 'multi-actions' }, ...buttons));
  if (focused) (buttons.find((b) => b.textContent === focused) ?? buttons[0]).focus(); // 刷新后保住键盘焦点
}

function noteItems(items: NoteItem[], at: HTMLElement | { x: number; y: number }): MenuItem[] {
  const n = items.length > 1 ? ` ${items.length} 条笔记` : '';
  if (items[0].trashed) return [{ label: `恢复${n}`, icon: 'restore', run: () => void (n ? restoreMany(items) : restore(items[0].guid)) }];
  const allPinned = items.every((i) => i.stickTop);
  return [
    { label: allPinned ? '取消置顶' : '置顶', icon: 'pin', run: () => void setPin(items, !allPinned) },
    { label: '移动到笔记本…', icon: 'move', run: () => moveMenu(items, at) },
    { label: `删除${n}`, icon: 'trash', danger: true, run: () => void trash(items) },
  ];
}

function noteMenu(items: NoteItem[], at: { x: number; y: number }): void {
  openMenu(at, noteItems(items, at), { label: '笔记操作' });
}

function moveMenu(items: NoteItem[], at: HTMLElement | { x: number; y: number }): void {
  const to = (label: string, guid: string, indent = 0): MenuItem => ({
    label, indent, checked: items.every((n) => n.notebookGuid === guid), run: () => move(items, guid),
  });
  openMenu(at, [to('未分类', UNFILED), ...flattenBooks(books.books).map(({ book, depth }) => to(book.name || '未命名笔记本', book.guid, depth))], { label: '移动到笔记本' });
}

const bookOf = (target: string) => (target === 'unfiled' ? UNFILED : target);
enableNoteDrag(list.el, sidebar.el, {
  items: (row) => {
    const item = list.itemOf(row);
    return item && !item.trashed && sidebarOpen && !narrow.matches ? list.targets(item) : [];
  },
  accepts: (items, target) => target !== 'all' && target !== 'todos' && (target === 'trash' || items.some((n) => n.notebookGuid !== bookOf(target))),
  drop: (items, target) => { if (target === 'trash') void trash(items); else move(items, bookOf(target)); },
});

// —— 当前笔记：底色、更多 ——
const FILLS: [string, string][] = [['白色', '101'], ['灰色', '102'], ['黄色', '103'], ['橙色', '104'], ['蓝色', '105']];

function styleMenu(at: HTMLElement): void {
  const note = session.note;
  if (!note) return;
  openMenu(at, FILLS.map(([label, id]) => ({
    label, checked: (note.bgColor || '101') === id, swatch: id === '101' ? 'var(--editor-bg)' : `var(--skin-${{ 102: 'gray', 103: 'yellow', 104: 'red', 105: 'blue' }[id]})`,
    run: () => void attempt('更换底色', () => api.setBgColor(note.guid, id)).then(() => refreshSoon()),
  })), { label: '笔记底色', grid: true });
}

function moreMenu(at: HTMLElement): void {
  const note = session.note;
  if (!note) return;
  const saved = async () => { session.capture(); return saver.flush(note.guid); };
  const readable = !note.encrypted && note.contentReady;
  openMenu(at, [
    { label: '笔记信息', icon: 'info', run: () => showInfo() },
    ...(readable ? [
      ...(session.editable ? [{ label: '历史版本…', icon: 'history' as const, run: () => void saved().then(() => openHistory(session.note!, (v) => {
        const before = { title: pane.getTitle(), content: pane.getHTML() };
        session.replace(v);
        toast('已恢复到所选版本', { label: '撤销', run: () => { if (session.guid === note.guid) session.replace(before); } });
      })) }] : []),
      '-' as const,
      { label: '导出为 Markdown…', icon: 'export' as const, run: () => void saved().then(() => exportOne(note.guid, 'md')) },
      { label: '导出为纯文本…', icon: 'export' as const, run: () => void saved().then(() => exportOne(note.guid, 'txt')) },
      { label: '导出为 PDF…', icon: 'export' as const, run: () => void saved().then(() => attempt('导出', async () => {
        toast('正在准备…');
        if (await api.exportPDF(note.guid, printDocument(pane.getTitle().trim(), pane.bodyElement))) toast('已导出 PDF');
      })) },
      { label: '打印…', icon: 'print' as const, run: () => void attempt('打印', () => printNote(pane.getTitle().trim(), pane.bodyElement)) },
    ] : []),
    '-',
    ...noteItems([note], at),
  ], { label: '更多' });
}

async function exportOne(guid: string, format: 'md' | 'txt'): Promise<void> {
  await attempt('导出', async () => { if (await api.exportNote(guid, format)) toast('已导出'); });
}

function showInfo(): void {
  const n = session.note!;
  const book = n.notebookGuid === UNFILED ? '未分类' : books.books.find((b) => b.guid === n.notebookGuid)?.name ?? '未分类';
  const todos = [...document.querySelectorAll<HTMLElement>('.body .vn-todo-item')];
  openInfo('笔记信息', [
    ['笔记本', book], ['字数', String(pane.textLength())],
    ...(todos.length ? [['待办', `共 ${todos.length} 项，已完成 ${todos.filter((t) => t.dataset.done === 'true').length} 项`] as [string, string]] : []),
    ['创建时间', fullTime(n.createTime)], ['修改时间', fullTime(n.updateTime)], ['同步', n.pending ? '等待同步' : '已同步到云端'],
  ]);
}

// —— 专注模式：只留编辑区 ——
let focusMode = false;
function setFocusMode(on: boolean): void {
  focusMode = on;
  shell.classList.toggle('focus-mode', on);
  if (on) toast(`专注模式，按 ${shortcut('focus') || '右上角按钮'} 退出`);
}

// —— 笔记本 ——
const MAX_BOOK_DEPTH = 3;

function newBook(parent?: Notebook): void {
  openDialog({ title: parent ? `在「${parent.name}」中新建` : '新建笔记本', ok: '新建', value: '', placeholder: '笔记本名称', maxLength: 56 }, async (name) => {
    const book = await api.createNotebook(name, parent?.guid ?? '');
    pick({ scope: 'book', notebookGuid: book.guid });
  });
}

function bookMenu(book: Notebook, depth: number, at: HTMLElement | { x: number; y: number }): void {
  const name = book.name || '未命名笔记本';
  openMenu(at, [
    { label: '重命名', icon: 'edit', run: () => openDialog({ title: '重命名笔记本', ok: '保存', value: book.name, maxLength: 56 }, async (v) => {
      if (v !== book.name) await api.renameNotebook(book.guid, v);
      await refresh();
    }) },
    ...(depth + 1 < MAX_BOOK_DEPTH ? [{ label: '新建子笔记本', icon: 'plus' as const, run: () => newBook(book) }] : []),
    '-',
    { label: '删除笔记本', icon: 'trash', danger: true, run: () => {
      const under = descendants(book.guid);
      const parent = books.books.find((b) => b.guid === book.parentGuid);
      const count = [book, ...under].reduce((n, b) => n + b.count, 0);
      const target = parent ? `「${parent.name}」` : '「未分类」';
      openDialog({
        title: `删除笔记本「${name}」？`, ok: '删除', danger: true,
        text: (under.length ? `其中的 ${under.length} 个子笔记本会一并删除。` : '') + (count ? `${count} 条笔记会移到${target}，不会被删除。` : '里面没有笔记。'),
      }, async () => {
        await api.deleteNotebook(book.guid);
        await refresh();
      });
    } },
  ], { label: '笔记本操作' });
}

function descendants(guid: string): Notebook[] {
  const out: Notebook[] = [];
  const seen = new Set([guid]);
  for (let queue = [guid]; queue.length;) {
    const parent = queue.pop()!;
    for (const b of books.books) if (b.parentGuid === parent && !seen.has(b.guid)) { seen.add(b.guid); out.push(b); queue.push(b.guid); }
  }
  return out;
}

// —— 账号 ——
const login = () => attempt('打开登录窗口', api.login);
function relogin(): void {
  openDialog({
    title: '重新登录 vivo 账号', ok: '继续',
    text: '当前窗口会先保存并关闭，然后显示登录页；登录成功后自动回到这里。登录完成前，现有登录仍然有效。',
  }, async () => {
    session.capture();
    if (!await saver.flushAll()) throw new Error('有内容还没保存成功，请稍后再试');
    await api.relogin();
  });
}

function accountMenu(anchor: HTMLElement): void {
  if (!state?.loggedIn || state.needLogin) {
    openMenu(anchor, [{ label: '登录 vivo 账号', icon: 'user', run: () => void login() }], { label: '账号' });
    return;
  }
  openMenu(anchor, [{
    label: '退出登录…', icon: 'user',
    run: () => openMenu(anchor, [
      { label: '取消', run: () => {} },
      { label: '确认退出（保留本地笔记）', danger: true, run: () => void attempt('退出登录', api.logout) },
    ], { label: '确认退出登录' }),
  }], { label: '账号' });
}

function setState(s: State): void {
  state = s;
  sidebar.setState(s);
  settings.setState(s);
  banner.setState(s);
}

// —— 全局事件 ——
let searchTimer: ReturnType<typeof setTimeout> | undefined;
const applySearch = () => {
  clearTimeout(searchTimer);
  const q = search.value.trim();
  if (q === query) return;
  query = q;
  if (!q) pane.showSearch('');
  list.scrollToTop();
  void refresh();
};
search.addEventListener('input', () => { clearTimeout(searchTimer); searchTimer = setTimeout(applySearch, 200); });
search.addEventListener('keydown', (e) => {
  if (e.isComposing) return;
  if (e.key === 'Escape') { search.value = ''; applySearch(); }
  else if (e.key === 'Enter' || e.key === 'ArrowDown') { applySearch(); list.el.focus(); }
  else return;
  e.preventDefault();
});

// —— 快捷键：组合键 → 动作，见 keys.ts ——
let bindings = lookup(DEFAULT_KEYMAP);
function applyKeymap(m: Keymap): void {
  bindings = lookup(m);
  refreshTips(m);
}

const APP_ACTIONS: Record<string, () => void> = {
  new: () => void create(),
  save: () => { session.capture(); saver.retry(); },
  find: () => (todos.isOpen ? todos.focusSearch() : pane.openFind()),
  search: () => { closeTodos(); search.focus(); search.select(); },
  image: () => pane.pickImage(),
  table: () => pane.pickTable(pane.tableButton),
  replace: () => pane.openFind(true),
  focus: () => setFocusMode(!focusMode),
  outline: () => pane.toggleOutline(),
  zoomIn: () => void settings.zoom(1),
  zoomOut: () => void settings.zoom(-1),
  zoomReset: () => void settings.zoom(0),
  sidebar: () => setSidebar(!sidebarOpen),
  sync: () => void attempt('同步', api.syncNow),
  settings: () => void settings.open(),
  todos: () => (todos.isOpen ? closeTodos() : openTodos()),
};
/** 作用于编辑区的动作，待办视图盖着时不执行。 */
const PANE_ACTIONS = new Set(['image', 'table', 'replace', 'focus', 'outline']);

window.addEventListener('keydown', (e) => {
  if (e.isComposing || e.keyCode === 229 || settings.isOpen || viewerOpen() || document.querySelector('dialog[open]')) return;
  const combo = comboOf(e);
  if (!combo) return;
  const inEditor = (e.target as Element).closest?.('.vn-editor') != null;
  const action = bindings.get(combo);
  if (action?.cmd ? !inEditor : !action && !(inEditor && NATIVE_EDIT.has(combo))) return;
  e.preventDefault();
  e.stopPropagation();
  if (action?.cmd) pane.run(action.cmd);
  else if (action && !e.repeat && !(todos.isOpen && PANE_ACTIONS.has(action.id))) APP_ACTIONS[action.id]();
}, true);

let wheel = 0;
window.addEventListener('wheel', (e) => {
  if (!e.ctrlKey || viewerOpen()) return;
  e.preventDefault();
  wheel += e.deltaY;
  if (Math.abs(wheel) < 100) return; // 触控板会连续送出很小的值
  void settings.zoom(wheel < 0 ? 1 : -1);
  wheel = 0;
}, { passive: false, capture: true });

// 设置页盖住列表时，列表的按键不生效
list.el.addEventListener('keydown', (e) => { if (settings.isOpen) e.stopImmediatePropagation(); }, true);

window.addEventListener('blur', () => session.capture());
window.addEventListener('beforeunload', () => session.capture());
window.addEventListener('pagehide', () => session.capture());

// 拖入文件：图片插入笔记，其它忽略；不能让 WebView 直接打开文件
const hasFiles = (e: DragEvent) => e.dataTransfer?.types.includes('Files') ?? false;
window.addEventListener('dragover', (e) => { if (hasFiles(e)) e.preventDefault(); }, true);
window.addEventListener('drop', (e) => {
  if (!hasFiles(e)) return;
  e.preventDefault();
  e.stopPropagation();
  void pane.insertImages([...e.dataTransfer!.files]);
}, true);

// 外部工具要写当前笔记：先把正在编辑的内容存下来
on('agent-flush', async ({ id, guid }) => {
  if (session.guid === guid) session.capture();
  await saver.flush(guid);
  await agent.flushDone(id);
});
on('open-settings', () => void settings.open());
on('login-info', (i) => banner.setLogin(i));
void api.getLogin().then((i) => banner.setLogin(i), () => {});
on('state', setState);
on('notes-changed', ({ guids }) => {
  refreshSoon();
  if (session.guid && (!guids?.length || guids.includes(session.guid))) void session.refresh();
});

// 外壳要销毁窗口（轻量模式或退出）：存完当前内容再答复；存不上就不答复，窗口会保留
on('prepare-close', async () => {
  session.capture();
  const guid = session.guid;
  saver.retry();
  if (!await saver.flushAll()) return;
  await api.uiReady({ guid: guid ?? '', scroll: pane.scrollTop });
});

watchConfirms();
void settings.load().catch(() => {});
void attempt('读取状态', async () => {
  const s = await api.getState();
  if (!state) setState(s); // 期间已收到更新的事件则以事件为准
});
await refresh();
const last = await api.getViewState().catch(() => null);
if (last?.openSettings) void settings.open();
if (last?.guid && !session.guid) {
  await open(last.guid);
  pane.scrollTop = last.scroll;
}
if (list.first && !session.guid) await open(list.first);
