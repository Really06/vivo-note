// 复制与粘贴。内部复制保留完整格式；外来内容只转成 vivo 认识的格式。
import { DOMSerializer, Fragment, Slice, type Mark, type Node } from 'prosemirror-model';
import { Plugin, TextSelection } from 'prosemirror-state';
import { cellAround } from 'prosemirror-tables';
import type { EditorView } from 'prosemirror-view';
import { activeMarks, insertBlock } from './commands';
import { parseStyle, toBody } from './html';
import { buildBlocks, newList, setHeading, type Line } from './lines';
import { DEFAULT_SIZE, safeUrl, schema, sizeMark } from './schema';
import {
  copySlice, countText, inTable, makeCell, makeTable, mapTables, MAX_COLS, MAX_ROWS, MAX_TABLES, MAX_TEXT, pasteCells, pasteText, plainText, tableAsText, tablesIn, type Notify,
} from './table';

const { nodes: N, marks: M } = schema;

/** 最近一次复制的内容。剪贴板里只放编号，凭编号取回，不必信任剪贴板里的数据。 */
let copied: { id: string; slice: Slice } | null = null;

function copy(view: EditorView, e: ClipboardEvent, cut: boolean): boolean {
  const sel = view.state.selection;
  if (sel.empty || !e.clipboardData) return false;
  const slice = copySlice(sel);
  copied = { id: crypto.randomUUID(), slice };
  const box = document.createElement('div');
  box.setAttribute('data-vn-copy', copied.id);
  box.append(DOMSerializer.fromSchema(schema).serializeFragment(slice.content));
  box.querySelectorAll<HTMLElement>('table').forEach(t => { t.style.borderCollapse = 'collapse'; }); // 粘贴到 Word、邮件时有框线
  box.querySelectorAll<HTMLElement>('td').forEach(td => { td.style.border = '1px solid #d0d0d0'; });
  e.preventDefault();
  e.clipboardData.clearData();
  e.clipboardData.setData('text/html', box.outerHTML);
  e.clipboardData.setData('text/plain', plainText(slice.content));
  if (cut && view.editable) view.dispatch(view.state.tr.deleteSelection().scrollIntoView().setMeta('uiEvent', 'cut'));
  return true;
}

const line = (part: Partial<Line> = {}): Line =>
  ({ path: [], attrs: { align: 'left' }, empty: null, content: Fragment.empty, pos: 0, selected: false, ...part });

export function textToLines(text: string, marks: readonly Mark[]): Line[] {
  return text.replace(/\r\n?/g, '\n').split('\n').map(s => line({ content: s ? Fragment.from(schema.text(s, marks)) : Fragment.empty }));
}

const SKIP = /^(script|style|head|meta|link|title|template|noscript|iframe|object|svg|img|video|audio|canvas|select|button|textarea)$/;
const BLOCK = /^(p|div|h[1-6]|ul|ol|li|dl|dt|dd|table|thead|tbody|tfoot|tr|pre|blockquote|section|article|header|footer|main|nav|aside|figure|figcaption|hr|form|fieldset|address|todo-item|vnote-todo)$/;

/** 网页、Excel 的表格 → 可编辑表格。合并的格子拆开，空出的留白；嵌套、只有一格或超出上限的返回 null，仍按文字处理。 */
function tableFromHTML(el: HTMLTableElement): Node | null {
  const rows = Array.from(el.rows).filter(r => r.cells.length);
  if (el.querySelector('table') || !rows.length || rows.length > MAX_ROWS) return null;
  const grid: string[][] = rows.map(() => []);
  for (const [r, row] of rows.entries()) {
    let c = 0;
    for (const td of Array.from(row.cells)) {
      while (grid[r][c] !== undefined) c++;
      const text = htmlToLines(td).map(l => l.content.textBetween(0, l.content.size)).join('\n');
      if (countText(text) > MAX_TEXT || c + td.colSpan > MAX_COLS) return null;
      for (let y = r; y < Math.min(rows.length, r + (td.rowSpan || rows.length)); y++)
        for (let x = c; x < c + td.colSpan; x++) grid[y][x] = y === r && x === c ? text : '';
    }
  }
  const table = makeTable(grid.map(r => Array.from(r, s => makeCell(s ?? ''))), null);
  return table.textContent.trim() && table.childCount * table.firstChild!.childCount > 1 ? table : null;
}

/** 外部 HTML → 行。tables 为真时表格转成表格节点（尚无 filename），否则每行表格成为一行文字。只识别标题、列表、待办、对齐、加粗/斜体/下划线/删除线、链接，其余只取文字。 */
export function htmlToLines(root: Element, size: Mark = sizeMark(DEFAULT_SIZE), tables = false): Line[] {
  const lines: Line[] = [];
  let cur: Line | null = null, kids: ReturnType<typeof schema.text>[] = [], space: readonly Mark[] | null = null; // 待定的空格，后面还有文字才写入
  type Ctx = { marks: readonly Mark[]; path: Line['path']; pre: boolean; align: string; done: string | null };

  const flush = () => {
    if (cur) { cur.content = Fragment.from(kids); lines.push(cur); }
    cur = null; kids = []; space = null;
  };
  const open = (c: Ctx) => {
    if (cur) return;
    cur = line({ path: c.path, attrs: { align: c.align, ...(c.done != null && { done: c.done }) } });
  };
  const add = (s: string, c: Ctx) => {
    if (c.pre) {
      s.replace(/\r\n?/g, '\n').split('\n').forEach((part, i) => {
        if (i) { open(c); flush(); }
        if (part) { open(c); kids.push(schema.text(part, c.marks)); }
      });
      return;
    }
    const text = s.replace(/[ \t\r\n\f]+/g, ' ');
    const body = text.trim() === '' && !text.includes('\u00a0') ? '' : text.replace(/^ | $/g, '');
    if (text.startsWith(' ') && kids.length) space ??= c.marks;
    if (!body) return;
    open(c);
    if (space) kids.push(schema.text(' ', space));
    kids.push(schema.text(body, c.marks));
    space = text.endsWith(' ') ? c.marks : null;
  };

  const walk = (el: Element, c: Ctx) => {
    for (const n of Array.from(el.childNodes)) {
      if (n.nodeType === 3) { add(n.nodeValue!, c); continue; }
      if (n.nodeType !== 1) continue;
      const e = n as Element, tag = e.localName;
      if (SKIP.test(tag) || e.classList.contains('vn-hidden')) continue;
      if (tag === 'br') { open(c); flush(); continue; }
      if (tag === 'hr' || e.classList.contains('vn-divider')) {
        flush();
        lines.push(line({ raw: N.divider.create({ extra: { attrs: { vcolor: 'black', type: 'line', size: '1' }, style: {} } }) }));
        continue;
      }
      if (tag === 'input') {
        if (e.getAttribute('type') === 'checkbox') { flush(); c.done = String(e.hasAttribute('checked')); c.path = todoPath(c.path); }
        continue;
      }
      const style = Object.fromEntries(parseStyle(e.getAttribute('style')));
      if (style.display === 'none') continue;
      const table = tables && tag === 'table' && tableFromHTML(e as HTMLTableElement);
      if (table) { flush(); lines.push(line({ raw: table })); continue; }
      const next: Ctx = { ...c, marks: inlineMarks(e, style, c.marks) };
      if (/^pre/.test(style['white-space'] ?? '') || tag === 'pre') next.pre = true;
      if (!BLOCK.test(tag) && !/^(block|flex|list-item)$/.test(style.display ?? '')) { walk(e, next); continue; }

      if (tag === 'td' || tag === 'th') continue;
      flush();
      const align = style['text-align'] ?? e.getAttribute('align');
      if (/^(left|center|right)$/.test(align ?? '')) next.align = align!;
      if (tag === 'ul' || tag === 'ol') next.path = [...c.path, newList(tag === 'ul' ? 'bullet' : 'ordered')];
      else if (e.hasAttribute('data-done') || tag === 'todo-item') {
        next.done = String((e.getAttribute('data-done') ?? e.getAttribute('done')) === 'true');
        // 同一个父元素下的待办归为一组
        next.path = groups.get(el) ?? [...c.path, newList('todo')];
        groups.set(el, next.path);
      }
      const h = /^h([1-6])$/.exec(tag)?.[1] ?? /^h([1-3])$/.exec(e.getAttribute('data-htype') ?? '')?.[1];
      const from = lines.length;
      if (tag === 'tr') {
        const cells = Array.from(e.children).map(td => (td.textContent ?? '').replace(/\s+/g, ' ').trim());
        add(cells.join(' | '), { ...next, pre: true });
      } else walk(e, next);
      flush();
      if (tag === 'p' && lines.length === from && e.textContent === '' && !e.querySelector('img')) lines.push(line());
      if (h) for (const l of lines.slice(from)) if (!l.path.length && !l.raw) setHeading(l, Math.min(Number(h), 3) as 1 | 2 | 3);
    }
  };
  const groups = new Map<Element, Line['path']>();
  const todos = new Map<unknown, Line['path']>();
  const todoPath = (path: Line['path']) => {
    const last = path[path.length - 1];
    if (!todos.has(last)) todos.set(last, [...path.slice(0, -1), newList('todo')]);
    return todos.get(last)!;
  };
  walk(root, { marks: [size], path: [], pre: false, align: 'left', done: null });
  flush();
  return lines;
}

function inlineMarks(el: Element, style: Record<string, string>, marks: readonly Mark[]): readonly Mark[] {
  const tag = el.localName, weight = style['font-weight'], deco = (style['text-decoration'] ?? '') + (style['text-decoration-line'] ?? '');
  let out = marks;
  const set = (on: boolean, off: boolean, m: Mark) => { out = off ? m.removeFromSet(out) : on ? m.addToSet(out) : out; };
  set(tag === 'strong' || tag === 'b' || /^(bold|bolder|[6-9]00)$/.test(weight ?? ''), /^(normal|[1-5]00)$/.test(weight ?? ''), M.strong.create());
  set(tag === 'em' || tag === 'i' || style['font-style'] === 'italic', style['font-style'] === 'normal', M.em.create());
  set(tag === 'u' || tag === 'ins' || deco.includes('underline') && tag !== 'a', false, M.underline.create());
  set(/^(s|del|strike)$/.test(tag) || deco.includes('line-through'), false, M.strike.create());
  const href = tag === 'a' && safeUrl(el.getAttribute('href'));
  if (href) out = M.link.create({ href }).addToSet(out);
  return out;
}

/** 行 → 可插入的片段。首尾是普通段落时与光标处的文字相接。 */
export function linesToSlice(lines: Line[]): Slice {
  const blocks = buildBlocks(lines);
  const plain = (n = blocks[0]) => (n?.type === N.paragraph && !n.attrs.htype ? 1 : 0);
  return new Slice(Fragment.from(blocks), plain(), plain(blocks[blocks.length - 1]));
}

function insertLines(view: EditorView, lines: Line[]): void {
  if (!lines.length) return;
  const { $from } = view.state.selection;
  let slice: Slice;
  if ($from.parent.type === N.item_text && lines.length > 1 && lines.every(l => !l.raw && !l.path.length && !l.attrs.htype)) {
    // 在列表里粘贴多行文字：每行成为一个新项
    const item = $from.node(-1);
    slice = new Slice(Fragment.from(lines.map((l, i) => item.type.create(i ? null : item.attrs, N.item_text.create(null, l.content)))), 2, 2);
  } else slice = linesToSlice(lines);
  view.dispatch(view.state.tr.replaceSelection(slice).scrollIntoView().setMeta('paste', true));
}

export interface TableHooks {
  /** 为粘贴出的一张新表格取得 filename，null 表示已换了笔记。 */
  newTable?: () => Promise<string | null>;
  notify: Notify;
}

const isTable = (n: Node | undefined): n is Node => n?.type === N.table;

/** 先逐张取得 filename 再插入；取不到就按文字插入。同一个 filename 不能用两次，所以复制来的表格也要换新的。 */
async function insertTables(view: EditorView, slice: Slice, hooks: TableHooks): Promise<void> {
  const count = slice.content.content.filter(isTable).length;
  const names: string[] = [];
  let failed = !hooks.newTable;
  if (tablesIn(view.state.doc).length + count > MAX_TABLES) { failed = true; hooks.notify(`一条笔记最多 ${MAX_TABLES} 个表格，已粘贴为文字`); }
  try {
    while (!failed && names.length < count) {
      const name = await hooks.newTable!();
      if (name === null) return;
      if (!name) throw new Error('没有取得 filename');
      names.push(name);
    }
  } catch { failed = true; hooks.notify('表格创建失败，已粘贴为文字'); }
  if (view.isDestroyed || !view.editable) return;
  if (inTable(view.state)) { hooks.notify('表格内不能再放表格'); return; }
  const content = mapTables(slice.content, t => (failed ? tableAsText(t) : [N.table.create({ filename: names.shift() }, t.content)]));
  if (content.childCount === 1 && isTable(content.firstChild!)) {
    insertBlock(content.firstChild!)(view.state, tr => view.dispatch(tr.setMeta('paste', true)));
    return;
  }
  const tr = view.state.tr.replaceSelection(new Slice(content, slice.openStart, slice.openEnd));
  if (isTable(tr.doc.lastChild!)) tr.insert(tr.doc.content.size, N.paragraph.create({ align: 'left' }));
  view.dispatch(tr.scrollIntoView().setMeta('paste', true));
}

/** 光标在单元格里：表格逐格填入，其余只取文字。 */
function insertInCell(view: EditorView, body: HTMLElement | null, slice: Slice | null, text: string, marks: readonly Mark[], hooks: TableHooks): void {
  const blocks = slice ? slice.content.content : body ? htmlToLines(body, undefined, true).map(l => l.raw) : [];
  if (blocks.length === 1 && isTable(blocks[0])) { pasteCells(view, blocks[0], hooks.notify); return; }
  if (!text && body) text = htmlToLines(body).map(l => l.content.textBetween(0, l.content.size)).join('\n');
  pasteText(view, text, marks, hooks.notify);
}

function insertData(view: EditorView, data: DataTransfer, plain: boolean, onImage: (f: File) => void, hooks: TableHooks): boolean {
  const html = plain ? '' : data.getData('text/html'), text = data.getData('text/plain');
  const images = Array.from(data.files ?? []).filter(f => f.type.startsWith('image/'));
  // Excel、Word 会同时给出文字和截图，有文字时以文字为准
  const inCell = inTable(view.state);
  if (images.length && !text) {
    if (inCell) hooks.notify('表格内不能插入图片');
    else images.forEach(f => onImage(f));
    return true;
  }
  const body = html ? toBody(html) : null;
  const id = body?.querySelector('[data-vn-copy]')?.getAttribute('data-vn-copy');
  const slice = id && copied?.id === id ? copied.slice : null;
  const marks = activeMarks(view.state).filter(m => m.type !== M.link && m.type !== M.wrap);
  if (inCell) { insertInCell(view, body, slice, text, marks, hooks); return true; }
  if (slice) {
    if (slice.content.content.some(isTable)) void insertTables(view, slice, hooks);
    else view.dispatch(view.state.tr.replaceSelection(slice).scrollIntoView().setMeta('paste', true));
    return true;
  }
  let lines = body ? htmlToLines(body, marks.find(m => m.type === M.font_size), !!hooks.newTable) : [];
  if (lines.some(l => isTable(l.raw))) { void insertTables(view, linesToSlice(lines), hooks); return true; }
  if (!lines.length && text) lines = textToLines(text, marks);
  insertLines(view, lines);
  return true;
}

export function clipboardPlugin(onImage: (f: File) => void, hooks: TableHooks): Plugin {
  let shift = false;
  return new Plugin({
    props: {
      handleKeyDown: (_v, e) => { shift = e.shiftKey; return false; },
      handleDOMEvents: {
        copy: (view, e) => copy(view, e, false),
        cut: (view, e) => copy(view, e, true),
        paste: (view, e) => {
          if (!e.clipboardData) return false;
          e.preventDefault();
          return !view.editable || insertData(view, e.clipboardData, shift, onImage, hooks); // Ctrl+Shift+V 只粘贴文字
        },
        drop: (view, e) => {
          if (!e.dataTransfer) return false;
          const at = view.posAtCoords({ left: e.clientX, top: e.clientY });
          if (view.dragging) { // 编辑器内部拖动交给 ProseMirror；涉及表格的不支持，以免拆散表格
            const { $from, $to } = view.state.selection;
            const table = cellAround($from) || cellAround($to) || view.dragging.slice.content.content.some(isTable) || at && cellAround(view.state.doc.resolve(at.pos));
            if (table) e.preventDefault();
            return !!table;
          }
          e.preventDefault();
          if (!view.editable) return true;
          if (at) view.dispatch(view.state.tr.setSelection(TextSelection.near(view.state.doc.resolve(at.pos))));
          return insertData(view, e.dataTransfer, false, onImage, hooks);
        },
      },
    },
  });
}
