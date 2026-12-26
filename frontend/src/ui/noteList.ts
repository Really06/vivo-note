import { resUrl, type NoteItem, type Sort } from '../api';
import { h, icon } from './dom';
import { headline, listDate, skinClass } from './format';

interface Row { el: HTMLElement; item: NoteItem; key: string }
interface Callbacks {
  open(guid: string): void;
  menu(item: NoteItem, at: { x: number; y: number }): void;
  remove(item: NoteItem): void;
  edit(): void;
}

/** 笔记列表。按 guid 复用元素，只改动有变化的行，滚动位置不受影响。 */
export class NoteList {
  readonly el = h('div', { class: 'note-list', attrs: { role: 'listbox', tabindex: '0', 'aria-label': '笔记列表' } });
  private empty = h('p', { class: 'empty' });
  private rows = new Map<string, Row>();
  private order: string[] = [];
  private selected: string | null = null;
  private sort: Sort = 'update';

  constructor(private cb: Callbacks) {
    this.el.addEventListener('click', (e) => { const r = this.rowAt(e); if (r) cb.open(r.item.guid); });
    this.el.addEventListener('contextmenu', (e) => {
      e.preventDefault();
      const byKey = e.button !== 2; // 键盘菜单键：作用于选中项
      const r = byKey ? this.rows.get(this.selected ?? '') : this.rowAt(e);
      if (!r) return;
      const box = r.el.getBoundingClientRect();
      cb.menu(r.item, byKey ? { x: box.left + 24, y: box.top + 24 } : { x: e.clientX, y: e.clientY });
    });
    this.el.addEventListener('keydown', (e) => this.onKey(e));
  }

  setItems(items: NoteItem[], sort: Sort, emptyText: string): void {
    this.sort = sort;
    this.order = items.map((n) => n.guid);
    const keep = new Set(this.order);
    for (const [guid, r] of this.rows) if (!keep.has(guid)) { r.el.remove(); this.rows.delete(guid); }
    let next = this.el.firstElementChild;
    for (const item of items) {
      const { el } = this.put(item);
      if (el === next) next = next.nextElementSibling;
      else this.el.insertBefore(el, next);
    }
    this.empty.textContent = emptyText;
    if (items.length) this.empty.remove(); else this.el.append(this.empty);
    this.markSelected();
  }

  /** 就地更新一行，不调整顺序。 */
  update(item: NoteItem): void { if (this.rows.has(item.guid)) this.put(item); }

  select(guid: string | null, reveal = false): void {
    this.selected = guid;
    this.markSelected();
    if (reveal && guid) this.rows.get(guid)?.el.scrollIntoView({ block: 'nearest' });
  }

  scrollToTop(): void { this.el.scrollTop = 0; }
  get first(): string | null { return this.order[0] ?? null; }

  /** 移除某条后应选中的相邻笔记。 */
  neighbour(guid: string): string | null {
    const i = this.order.indexOf(guid);
    return i < 0 ? null : this.order[i + 1] ?? this.order[i - 1] ?? null;
  }

  private rowAt(e: Event): Row | undefined {
    const el = (e.target as Element).closest<HTMLElement>('.note-item');
    return el ? this.rows.get(el.dataset.guid!) : undefined;
  }

  private put(item: NoteItem): Row {
    const key = this.sort + JSON.stringify(item);
    let row = this.rows.get(item.guid);
    if (!row) {
      const el = h('div', { attrs: { role: 'option', id: `note-${item.guid}`, 'data-guid': item.guid } });
      row = { el, item, key: '' };
      this.rows.set(item.guid, row);
    }
    row.item = item;
    if (row.key !== key) { row.key = key; this.fill(row); }
    return row;
  }

  private fill({ el, item }: Row): void {
    el.className = `note-item ${(skinClass(item.bgColor) || (item.stickTop && !item.trashed ? 'skin-105' : ''))}`;
    el.classList.toggle('selected', item.guid === this.selected);
    const { title, digest } = headline(item);
    const src = item.thumb && !item.encrypted ? resUrl(item.thumb, true) : '';
    let img = el.querySelector('img');
    if (!src) img = null;
    else if (img?.getAttribute('src') !== src) {
      img = h('img', { class: 'thumb', attrs: { src, alt: '', loading: 'lazy', decoding: 'async', draggable: 'false' } });
      img.addEventListener('error', () => img!.remove());
    }
    el.replaceChildren(
      h('div', { class: 'note-text' },
        h('div', { class: 'note-title' }, item.encrypted && icon('lock'), h('span', {}, title)),
        digest && h('div', { class: 'note-digest' }, digest),
        h('div', { class: 'note-foot' },
          h('span', { class: 'note-date' }, listDate(this.sort === 'create' ? item.createTime : item.updateTime)),
          item.stickTop && h('span', { class: 'note-pin', attrs: { title: '已置顶' } }, icon('pin')),
          item.pending && h('span', { class: 'note-pending', attrs: { title: '等待同步' } }))),
      ...(img ? [img] : []));
  }

  private markSelected(): void {
    this.el.querySelector('.note-item.selected')?.classList.remove('selected');
    this.el.querySelector('[aria-selected="true"]')?.setAttribute('aria-selected', 'false');
    const row = this.rows.get(this.selected ?? '');
    row?.el.classList.add('selected');
    row?.el.setAttribute('aria-selected', 'true');
    if (row) this.el.setAttribute('aria-activedescendant', row.el.id);
    else this.el.removeAttribute('aria-activedescendant');
  }

  private onKey(e: KeyboardEvent): void {
    if (e.ctrlKey || e.altKey || e.metaKey) return;
    const i = this.order.indexOf(this.selected ?? '');
    const go = (n: number) => {
      const guid = this.order[Math.max(0, Math.min(this.order.length - 1, n))];
      if (guid && guid !== this.selected) this.cb.open(guid);
    };
    if (e.key === 'ArrowDown') go(i + 1);
    else if (e.key === 'ArrowUp') go(i - 1);
    else if (e.key === 'Home') go(0);
    else if (e.key === 'End') go(this.order.length - 1);
    else if (e.key === 'Enter') this.cb.edit();
    else if (e.key === 'Delete') { const r = this.rows.get(this.selected ?? ''); if (r) this.cb.remove(r.item); }
    else return;
    e.preventDefault();
  }
}
