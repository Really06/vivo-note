import type { Notebook, NotebookList, Scope, State } from '../api';
import { tip } from '../keys';
import { h, icon, iconButton, type IconName } from './dom';

export interface Place { scope: Scope; notebookGuid?: string }
interface Callbacks {
  pick(p: Place): void;
  todos(): void;
  addBook(): void;
  bookMenu(book: Notebook, depth: number, at: HTMLElement | { x: number; y: number }): void;
  sync(): void; account(anchor: HTMLElement): void; settings(): void;
}

/** 按 parentGuid 展开成带层级的顺序（与官方一致，sort 大的在前）；父级不存在的当作顶层，循环引用也不会丢。 */
export function flattenBooks(books: Notebook[]): { book: Notebook; depth: number }[] {
  const known = new Set(books.map((b) => b.guid));
  const children = new Map<string, Notebook[]>();
  for (const b of [...books].sort((a, z) => z.sort - a.sort)) {
    const parent = known.has(b.parentGuid) && b.parentGuid !== b.guid ? b.parentGuid : '';
    children.set(parent, [...(children.get(parent) ?? []), b]);
  }
  const out: { book: Notebook; depth: number }[] = [];
  const seen = new Set<string>();
  const walk = (list: Notebook[], depth: number) => {
    for (const book of list) {
      if (seen.has(book.guid)) continue;
      seen.add(book.guid);
      out.push({ book, depth });
      walk(children.get(book.guid) ?? [], depth + 1);
    }
  };
  walk(children.get('') ?? [], 0);
  walk(books, 0);
  return out;
}

const BOOK_COLORS = new Set(['red', 'orange', 'yellow', 'green', 'blue', 'purple', 'gray']);

export class Sidebar {
  private list = h('div', { class: 'places' });
  private bottom = h('div', { class: 'places-bottom' });
  private status = h('span', { class: 'sync-text' });
  private dot = h('span', { class: 'sync-dot' });
  private syncBtn: HTMLButtonElement;
  readonly el: HTMLElement;

  constructor(private cb: Callbacks) {
    this.syncBtn = tip(iconButton('sync', '立即同步', () => cb.sync()), '立即同步', 'sync');
    const user = iconButton('user', '账号', () => cb.account(user));
    user.setAttribute('aria-haspopup', 'menu');
    this.el = h('nav', { class: 'sidebar', attrs: { 'aria-label': '笔记本' } },
      this.list, this.bottom, h('div', { class: 'sidebar-foot' }, this.dot, this.status, this.syncBtn, user,
        tip(iconButton('gear', '设置', () => cb.settings()), '设置', 'settings')));
  }

  render(data: NotebookList, current: Place | 'todos'): void {
    const focused = this.el.contains(document.activeElement) ? (document.activeElement as HTMLElement).dataset.id : undefined;
    const row = (name: string, count: number, place: Place | 'todos', ic: IconName, depth = 0, color = '') => {
      const active = place === 'todos' || current === 'todos' ? place === current
        : place.scope === current.scope && place.notebookGuid === current.notebookGuid;
      const b = h('button', {
        class: active ? 'place active' : 'place',
        attrs: { type: 'button', title: name, 'data-id': place === 'todos' ? place : place.notebookGuid ?? place.scope },
        on: { click: () => (place === 'todos' ? this.cb.todos() : this.cb.pick(place)) },
      }, icon(ic), h('span', { class: 'place-name' }, name), h('span', { class: 'place-count' }, String(count)));
      if (active) b.setAttribute('aria-current', 'true');
      if (depth) b.style.paddingLeft = `${10 + depth * 16}px`;
      if (BOOK_COLORS.has(color)) b.classList.add(`book-${color}`);
      else if (/^#[0-9a-f]{6}$/i.test(color)) b.style.setProperty('--book', color);
      return b;
    };
    const bookRow = ({ book, depth }: { book: Notebook; depth: number }) => {
      const b = row(book.name || '未命名笔记本', book.count, { scope: 'book', notebookGuid: book.guid }, 'book', depth, book.color);
      const more = iconButton('more', '笔记本操作', () => this.cb.bookMenu(book, depth, more));
      more.classList.add('place-more');
      more.setAttribute('aria-haspopup', 'menu');
      return h('div', {
        class: 'place-row',
        on: { contextmenu: (e) => { e.preventDefault(); this.cb.bookMenu(book, depth, e.button === 2 ? { x: e.clientX, y: e.clientY } : more); } },
      }, b, more);
    };
    const top = this.list.scrollTop;
    this.list.replaceChildren(
      row('全部', data.all, { scope: 'all' }, 'notes'),
      row('未分类', data.unfiled, { scope: 'unfiled' }, 'inbox'),
      row('待办', data.todos, 'todos', 'todo'),
      h('div', { class: 'place-group' }, h('span', {}, '笔记本'), iconButton('plus', '新建笔记本', () => this.cb.addBook())),
      ...flattenBooks(data.books).map(bookRow));
    this.bottom.replaceChildren(row('最近删除', data.trash, { scope: 'trash' }, 'trash'));
    this.list.scrollTop = top;
    if (focused) [...this.el.querySelectorAll<HTMLElement>('.place')].find((c) => c.dataset.id === focused)?.focus({ preventScroll: true });
  }

  setState(s: State): void {
    const [text, kind] = statusText(s);
    this.status.textContent = text;
    this.status.title = s.error || text;
    this.dot.className = `sync-dot ${kind}`;
    this.syncBtn.classList.toggle('spinning', s.syncing);
    this.syncBtn.disabled = s.syncing || !s.loggedIn;
  }
}

function statusText(s: State): [text: string, kind: string] {
  if (s.needLogin || !s.loggedIn) return ['未登录', 'warn'];
  if (!s.online) return [s.pending ? `离线，${s.pending} 条待同步` : '离线', 'warn'];
  if (s.syncing) return ['正在同步…', 'busy'];
  if (s.error) return ['同步出错', 'warn'];
  if (s.pending) return [`${s.pending} 条待同步`, 'busy'];
  if (!s.lastSync) return ['尚未同步', 'busy'];
  const t = new Date(s.lastSync);
  return [`已同步 ${t.getHours()}:${String(t.getMinutes()).padStart(2, '0')}`, 'ok'];
}
