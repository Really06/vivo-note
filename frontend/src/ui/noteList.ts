import { resUrl, type NoteItem, type Sort } from '../api';
import { h, icon } from './dom';
import { headline, listDate, skinClass } from './format';
import { clipToHit, highlight } from './highlight';

interface Row { el: HTMLElement; item: NoteItem; key: string }
interface Callbacks {
  open(guid: string): void;
  /** 多选内容变化（两条及以上）；空数组表示选中的笔记都已不在列表里。只剩一条时改为调用 open。 */
  multi(items: NoteItem[]): void;
  menu(items: NoteItem[], at: { x: number; y: number }): void;
  remove(items: NoteItem[]): void;
  edit(): void;
}

/** 笔记列表。按 guid 复用元素，只改动有变化的行，滚动位置不受影响。 */
export class NoteList {
  readonly el = h('div', { class: 'note-list', attrs: { role: 'listbox', 'aria-multiselectable': 'true', tabindex: '0', 'aria-label': '笔记列表' } });
  private empty = h('p', { class: 'empty' });
  private rows = new Map<string, Row>();
  private order: string[] = [];
  private selected: string | null = null; // 当前笔记；多选时为最后点到的一条
  private picked = new Set<string>();     // 多选的笔记，单选时为空
  private anchor: string | null = null;   // Shift 连选的起点
  private query = '';
  private sort: Sort = 'update';

  constructor(private cb: Callbacks) {
    this.el.addEventListener('click', (e) => {
      const r = this.rowAt(e);
      if (!r) return;
      if (e.shiftKey) this.pickRange(r.item.guid);
      else if (e.ctrlKey) this.toggle(r.item.guid);
      else cb.open(r.item.guid);
    });
    this.el.addEventListener('contextmenu', (e) => {
      e.preventDefault();
      const byKey = e.button !== 2; // 键盘菜单键：作用于选中项
      const r = byKey ? this.rows.get(this.selected ?? '') : this.rowAt(e);
      if (!r) return;
      const box = r.el.getBoundingClientRect();
      cb.menu(this.targets(r.item), byKey ? { x: box.left + 24, y: box.top + 24 } : { x: e.clientX, y: e.clientY });
    });
    this.el.addEventListener('keydown', (e) => this.onKey(e));
  }

  /** query 为当前搜索词，用于高亮。 */
  setItems(items: NoteItem[], sort: Sort, emptyText: string, query = ''): void {
    this.sort = sort;
    this.query = query;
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
    if (this.multi) {
      for (const guid of this.picked) if (!keep.has(guid)) this.picked.delete(guid);
      if (!this.picked.size) this.select(null);
      this.pickedChanged();
      return;
    }
    this.markSelected();
  }

  /** 就地更新一行，不调整顺序。 */
  update(item: NoteItem): void {
    const row = this.rows.get(item.guid);
    if (row) this.put({ ...item, snippet: item.snippet || row.item.snippet }); // 保存返回的数据不带搜索摘录
  }

  /** 单选（或取消选择），同时结束多选。 */
  select(guid: string | null, reveal = false): void {
    this.selected = this.anchor = guid;
    this.picked.clear();
    this.markSelected();
    if (reveal && guid) this.rows.get(guid)?.el.scrollIntoView({ block: 'nearest' });
  }

  scrollToTop(): void { this.el.scrollTop = 0; }
  get first(): string | null { return this.order[0] ?? null; }

  get multi(): boolean { return this.picked.size > 0; }
  /** 多选的笔记，按列表顺序。 */
  get pickedItems(): NoteItem[] { return this.order.filter((g) => this.picked.has(g)).map((g) => this.rows.get(g)!.item); }

  /** 操作某一行时实际作用的笔记：该行在多选之内则为全部选中项。 */
  targets(item: NoteItem): NoteItem[] { return this.picked.has(item.guid) ? this.pickedItems : [item]; }
  itemOf(row: HTMLElement): NoteItem | undefined { return this.rows.get(row.dataset.guid ?? '')?.item; }

  /** 移除这些笔记后应选中的相邻笔记。 */
  neighbour(guids: string[]): string | null {
    const gone = new Set(guids);
    const at = this.order.findLastIndex((g) => gone.has(g));
    if (at < 0) return null;
    return this.order.slice(at + 1).find((g) => !gone.has(g)) ?? this.order.slice(0, at).findLast((g) => !gone.has(g)) ?? null;
  }

  /** 取消多选，回到最后点到的那条。 */
  cancelMulti(): void { if (this.multi && this.selected) this.cb.open(this.selected); }

  private toggle(guid: string): void {
    if (!this.multi && this.selected && this.rows.has(this.selected)) this.picked.add(this.selected);
    if (!this.picked.delete(guid)) { this.picked.add(guid); this.selected = guid; }
    else if (this.picked.size) this.selected = [...this.picked].pop()!;
    else this.picked.add(guid); // 唯一选中的一条不取消
    this.anchor = guid;
    this.pickedChanged();
  }

  private pickRange(guid: string): void {
    const from = this.order.indexOf(this.anchor ?? this.selected ?? '');
    const to = this.order.indexOf(guid);
    this.picked = new Set(from < 0 ? [guid] : this.order.slice(Math.min(from, to), Math.max(from, to) + 1));
    this.selected = guid;
    this.pickedChanged();
  }

  private pickedChanged(): void {
    if (this.picked.size === 1) {
      const [only] = this.picked;
      this.picked.clear();
      this.cb.open(only);
      return;
    }
    this.markSelected();
    this.cb.multi(this.pickedItems);
  }

  private rowAt(e: Event): Row | undefined {
    const el = (e.target as Element).closest<HTMLElement>('.note-item');
    return el ? this.rows.get(el.dataset.guid!) : undefined;
  }

  private put(item: NoteItem): Row {
    const key = this.sort + this.query + JSON.stringify(item);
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
    el.classList.toggle('selected', this.isSelected(item.guid));
    const { title, digest } = headline(item);
    const summary = !item.encrypted && item.snippet || digest;
    const src = item.thumb && !item.encrypted ? resUrl(item.thumb, true) : '';
    let img = el.querySelector('img');
    if (!src) img = null;
    else if (img?.getAttribute('src') !== src) {
      img = h('img', { class: 'thumb', attrs: { src, alt: '', loading: 'lazy', decoding: 'async', draggable: 'false' } });
      img.addEventListener('error', () => img!.remove());
    }
    el.replaceChildren(
      h('div', { class: 'note-text' },
        h('div', { class: 'note-title' }, item.encrypted && icon('lock'), h('span', {}, ...highlight(title, this.query))),
        summary && h('div', { class: 'note-digest' }, ...highlight(clipToHit(summary, this.query), this.query)),
        h('div', { class: 'note-foot' },
          h('span', { class: 'note-date' }, listDate(this.sort === 'create' ? item.createTime : item.updateTime)),
          item.stickTop && h('span', { class: 'note-pin', attrs: { title: '已置顶' } }, icon('pin')),
          item.pending && h('span', { class: 'note-pending', attrs: { title: '等待同步' } }))),
      ...(img ? [img] : []));
  }

  private isSelected(guid: string): boolean { return this.multi ? this.picked.has(guid) : guid === this.selected; }

  private markSelected(): void {
    for (const [guid, { el }] of this.rows) {
      const on = this.isSelected(guid);
      el.classList.toggle('selected', on);
      el.setAttribute('aria-selected', String(on));
    }
    const row = this.rows.get(this.selected ?? '');
    if (row) this.el.setAttribute('aria-activedescendant', row.el.id);
    else this.el.removeAttribute('aria-activedescendant');
  }

  private onKey(e: KeyboardEvent): void {
    if (e.ctrlKey && !e.shiftKey && !e.altKey && e.key.toLowerCase() === 'a') {
      e.preventDefault();
      if (!this.order.length) return;
      this.picked = new Set(this.order);
      if (!this.selected || !this.picked.has(this.selected)) this.selected = this.anchor = this.order[0];
      this.pickedChanged();
      return;
    }
    if (e.ctrlKey || e.altKey || e.metaKey) return;
    const i = this.order.indexOf(this.selected ?? '');
    const go = (n: number) => {
      const guid = this.order[Math.max(0, Math.min(this.order.length - 1, n))];
      if (guid && (this.multi || guid !== this.selected)) this.cb.open(guid);
    };
    if (e.key === 'ArrowDown') go(i + 1);
    else if (e.key === 'ArrowUp') go(i - 1);
    else if (e.key === 'Home') go(0);
    else if (e.key === 'End') go(this.order.length - 1);
    else if (e.key === 'Enter') { if (!this.multi) this.cb.edit(); }
    else if (e.key === 'Escape' && this.multi) this.cancelMulti();
    else if (e.key === 'Delete') { const r = this.rows.get(this.selected ?? ''); if (r) this.cb.remove(this.targets(r.item)); }
    else return;
    e.preventDefault();
  }
}
