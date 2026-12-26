// 入口：把列表、笔记本栏、编辑区和自动保存接到一起。
import { api, on, UNFILED, type Notebook, type NotebookList, type NoteItem, type Sort, type State } from './api';
import { Banner } from './ui/banner';
import { openDialog } from './ui/dialog';
import { h, icon, iconButton } from './ui/dom';
import { EditorPane } from './ui/editorPane';
import { openMenu, type MenuItem } from './ui/menu';
import { NoteList } from './ui/noteList';
import { NoteSession, Saver } from './ui/session';
import { flattenBooks, Sidebar, type Place } from './ui/sidebar';
import { attempt, toast } from './ui/toast';

// —— 界面状态 ——
let place: Place = { scope: 'all' };
let sort: Sort = localStorage.getItem('sort') === 'create' ? 'create' : 'update';
let query = '';
let state: State | null = null;
let books: NotebookList = { all: 0, unfiled: 0, trash: 0, books: [] };

// —— 组件 ——
const search = h('input', { attrs: { type: 'search', placeholder: '搜索', 'aria-label': '搜索笔记', title: '搜索 (Ctrl+F)' } });
const pane = new EditorPane(h('label', { class: 'search' }, icon('search'), search), {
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
  remove: (item) => void trash(item),
  edit: () => pane.focusBody(),
});
const sidebar = new Sidebar({ pick, addBook: () => newBook(), bookMenu, sync: () => void attempt('同步', api.syncNow), account: accountMenu });
const banner = new Banner({ login: () => void login(), retry: () => saver.retry() });

const placeName = h('h1', { class: 'place-title' });
const toggleBtn = iconButton('sidebar', '显示或隐藏笔记本栏', () => setSidebar(!sidebarOpen));
const sortBtn = iconButton('sort', '排序', () => openMenu(sortBtn, ([['update', '按修改时间'], ['create', '按创建时间']] as const).map(([value, label]) => ({
  label, checked: sort === value, run: () => { sort = value; localStorage.setItem('sort', sort); list.scrollToTop(); void refresh(); },
})), { label: '排序' }));
sortBtn.setAttribute('aria-haspopup', 'menu');
const scrim = h('div', { class: 'scrim', on: { click: () => setSidebar(false) } });

const shell = h('div', { class: 'shell' },
  sidebar.el, scrim,
  h('div', { class: 'card' },
    h('section', { class: 'list-pane', attrs: { 'aria-label': '笔记' } },
      h('header', { class: 'list-head' }, toggleBtn, placeName, sortBtn, iconButton('plus', '新建笔记 (Ctrl+N)', () => void create())),
      list.el),
    pane.el));
document.getElementById('app')!.append(banner.el, shell);

// —— 笔记本栏开关：窄窗口时浮在列表上方，选完自动收起 ——
const narrow = matchMedia('(max-width: 999px)');
let sidebarOpen = false;
function setSidebar(open: boolean): void {
  sidebarOpen = open;
  if (!narrow.matches) localStorage.setItem('sidebar', open ? '1' : '0');
  shell.classList.toggle('sidebar-open', open);
  toggleBtn.setAttribute('aria-expanded', String(open));
}
const fitSidebar = () => {
  const open = !narrow.matches && localStorage.getItem('sidebar') !== '0';
  sidebarOpen = open;
  shell.classList.toggle('sidebar-open', open);
  toggleBtn.setAttribute('aria-expanded', String(open));
};
narrow.addEventListener('change', fitSidebar);
fitSidebar();

// —— 列表刷新 ——
let refreshSeq = 0;
let refreshTimer: ReturnType<typeof setTimeout> | undefined;

/** 合并短时间内的多次刷新；首次同步时事件很密。 */
function refreshSoon(): void {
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
    list.setItems(items, sort, emptyText());
    renderPlace();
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
  sidebar.render(books, place);
}

function pick(p: Place): void {
  place = p;
  if (narrow.matches) setSidebar(false);
  renderPlace();
  list.scrollToTop();
  void refresh();
}

// —— 笔记操作 ——
async function open(guid: string): Promise<void> {
  if (guid === session.guid && !opening) return;
  opening = guid;
  list.select(guid, true);
  const ok = await attempt('打开笔记', () => session.open(guid));
  if (opening !== guid) return;
  opening = null;
  if (!ok) list.select(session.guid);
}
let opening: string | null = null;

async function create(): Promise<void> {
  await attempt('新建笔记', async () => {
    const note = await api.createNote(place.scope === 'book' ? place.notebookGuid! : UNFILED);
    if (query) { search.value = query = ''; }
    if (place.scope === 'trash') pick({ scope: 'all' });
    await refresh();
    await open(note.guid);
    pane.focusTitle();
  });
}

async function trash(item: NoteItem): Promise<void> {
  if (item.trashed) return;
  const { guid } = item;
  if (guid === session.guid) session.capture();
  if (!await saver.flush(guid)) { toast('这条笔记还没有保存成功，暂不能删除'); return; }
  const isOpen = guid === session.guid;
  const next = list.neighbour(guid);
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

async function change(what: string, fn: () => Promise<void>): Promise<void> {
  if (await attempt(what, fn)) refreshSoon();
}

function noteMenu(item: NoteItem, at: { x: number; y: number }): void {
  const items: MenuItem[] = item.trashed
    ? [{ label: '恢复', icon: 'restore', run: () => void restore(item.guid) }]
    : [
      { label: item.stickTop ? '取消置顶' : '置顶', icon: 'pin', run: () => void change('置顶', () => api.setStickTop(item.guid, !item.stickTop)) },
      { label: '移动到笔记本…', icon: 'move', run: () => moveMenu(item, at) },
      { label: '删除', icon: 'trash', danger: true, run: () => void trash(item) },
    ];
  openMenu(at, items, { label: '笔记操作' });
}

function moveMenu(item: NoteItem, at: { x: number; y: number }): void {
  const to = (label: string, guid: string, indent = 0): MenuItem => ({
    label, indent, checked: item.notebookGuid === guid,
    run: () => { if (item.notebookGuid !== guid) void change('移动', () => api.moveNote(item.guid, guid)); },
  });
  openMenu(at, [to('未分类', UNFILED), ...flattenBooks(books.books).map(({ book, depth }) => to(book.name || '未命名笔记本', book.guid, depth))], { label: '移动到笔记本' });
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
  banner.setState(s);
}

// —— 全局事件 ——
let searchTimer: ReturnType<typeof setTimeout> | undefined;
const applySearch = () => {
  clearTimeout(searchTimer);
  const q = search.value.trim();
  if (q === query) return;
  query = q;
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

window.addEventListener('keydown', (e) => {
  if (!e.ctrlKey || e.altKey || e.shiftKey || e.metaKey) return;
  const key = e.key.toLowerCase();
  if (key === 'n') { if (!e.repeat) void create(); }
  else if (key === 'f') { search.focus(); search.select(); }
  else if (key === 's') { session.capture(); saver.retry(); }
  else return;
  e.preventDefault();
}, true);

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

void attempt('读取状态', async () => {
  const s = await api.getState();
  if (!state) setState(s); // 期间已收到更新的事件则以事件为准
});
await refresh();
const last = await api.getViewState().catch(() => null);
if (last?.guid && !session.guid) {
  await open(last.guid);
  pane.scrollTop = last.scroll;
}
if (list.first && !session.guid) await open(list.first);
