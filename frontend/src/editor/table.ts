// 表格：结构工具、命令、按键与上限。格式见 docs/API.md 第 6 节：单元格里只有纯文字，一行直接写，多行每行一个 <p>。
import { keymap } from 'prosemirror-keymap';
import { Fragment, Slice, type Mark, type Node } from 'prosemirror-model';
import { NodeSelection, Plugin, Selection, TextSelection, type Command as PMCommand, type EditorState, type Transaction } from 'prosemirror-state';
import {
  addColumnAfter, addColumnBefore, addRowAfter, addRowBefore, cellAround, CellSelection, deleteColumn, deleteRow, findTable, goToNextCell, selectedRect,
} from 'prosemirror-tables';
import type { EditorView } from 'prosemirror-view';
import { insertBlock } from './commands';
import type { Command } from './index';
import { DEFAULT_SIZE, schema, sizeMark } from './schema';

const { nodes: N, marks: M } = schema;
export const MAX_ROWS = 40, MAX_COLS = 12, MAX_TEXT = 200, MAX_TABLES = 50;
export type Notify = (message: string) => void;
type Grid = readonly (readonly Node[])[];

/** 字数，与官方一致：空白和零宽字符不算。 */
export const countText = (s: string) => s.replace(/[\uFEFF\s\u200B-\u200D\u2060]/g, '').length;

/** 光标或选区完全在某个表格的单元格里。 */
export function inTable(state: EditorState): boolean {
  const a = findTable(state.selection.$from);
  return !!a && a.pos === findTable(state.selection.$to)?.pos;
}

const blankLine = () => N.paragraph.create({ align: 'left' });
export const tablesIn = (doc: Node) => {
  const out: { node: Node; pos: number }[] = [];
  doc.forEach((node, pos) => { if (node.type === N.table) out.push({ node, pos }); });
  return out;
};

// —— 构造 ——
export function cellLines(text: string, marks: readonly Mark[] = []): Node[] {
  const lines = text.split('\n');
  return lines.map(s => N.cell_line.create({ p: lines.length > 1 }, s ? schema.text(s, marks) : null));
}
export const makeCell = (text = '') => N.table_cell.create(null, cellLines(text));
export const gridOf = (table: Node): Grid => table.children.map(r => r.children);

/** 由单元格拼成表格，不齐的行补空格子。 */
export function makeTable(grid: Grid, filename: string | null): Node {
  const width = Math.max(...grid.map(r => r.length));
  return N.table.create({ filename }, grid.map(r => N.table_row.create(null, [...r, ...Array.from({ length: width - r.length }, () => makeCell())])));
}

const cellText = (cell: Node, sep: string) => cell.children.map(l => l.textContent).join(sep);
/** 退回普通文字：每行一段，「a | b」。 */
export const tableAsText = (table: Node): Node[] => gridOf(table).map(r => {
  const s = r.map(c => cellText(c, ' ')).join(' | ');
  return N.paragraph.create({ align: 'left' }, schema.text(s, [sizeMark(DEFAULT_SIZE)]));
});

// —— 复制 ——
/** 选区内容，可独立粘贴：单元格选区成为一个小表格，单元格内的文字成为普通段落，只选中一部分的表格补齐。 */
export function copySlice(sel: Selection): Slice {
  const slice = sel.content();
  if (sel instanceof CellSelection) {
    const rows: (readonly Node[])[] = [];
    slice.content.descendants(n => { if (n.type === N.table_row) rows.push(n.children); return n.type === N.table; });
    if (rows.length > 1 || rows[0].length > 1) return new Slice(Fragment.from(makeTable(rows, null)), 0, 0);
  }
  if (sel instanceof CellSelection || cellAround(sel.$from) && cellAround(sel.$from)!.pos === cellAround(sel.$to)?.pos) {
    const lines: Node[] = [], size = sizeMark(DEFAULT_SIZE);
    slice.content.descendants(n => {
      if (n.type === N.cell_line) lines.push(N.paragraph.create({ align: 'left' }, n.children.map(c => (c.marks.some(m => m.type === M.font_size) ? c : c.mark(size.addToSet(c.marks))))));
      return !n.isTextblock;
    });
    return new Slice(Fragment.from(lines), 1, 1);
  }
  const { content, openStart, openEnd } = slice;
  if (!content.childCount) return slice;
  return new Slice(mapTables(content, t => [makeTable(gridOf(t), t.attrs.filename)]),
    content.firstChild!.type === N.table ? 0 : openStart, content.lastChild!.type === N.table ? 0 : openEnd);
}

export const mapTables = (content: Fragment, f: (table: Node) => Node[]) =>
  Fragment.from(content.content.flatMap(n => (n.type === N.table ? f(n) : [n])));

/** 纯文本。表格用制表符分列，可直接粘贴到 Excel。 */
export function plainText(content: Fragment): string {
  if (!content.content.some(n => n.type === N.table)) return content.textBetween(0, content.size, '\n');
  return content.content.map(n => (n.type === N.table
    ? gridOf(n).map(r => r.map(c => cellText(c, ' ').replace(/\t/g, ' ')).join('\t')).join('\n')
    : n.textBetween(0, n.content.size, '\n'))).join('\n');
}

// —— 粘贴到单元格 ——
/** 从光标所在格起逐格填入，不够时扩大表格。 */
export function pasteCells(view: EditorView, source: Node, notify: Notify): void {
  const { state } = view, { top, left, table, tableStart } = selectedRect(state);
  const grid = gridOf(table), from = gridOf(source);
  const height = Math.max(grid.length, top + from.length), width = Math.max(grid[0].length, left + from[0].length);
  if (height > MAX_ROWS || width > MAX_COLS) { notify(`放不下：表格最多 ${MAX_ROWS} 行 ${MAX_COLS} 列`); return; }
  const rows = Array.from({ length: height }, (_, r) => (table.maybeChild(r) ?? N.table_row.create()).copy(Fragment.from(
    Array.from({ length: width }, (_, c) => {
      const cell = from[r - top]?.[c - left];
      return cell ? (grid[r]?.[c] ?? cell).copy(cell.content) : grid[r]?.[c] ?? makeCell();
    }))));
  const next = table.copy(Fragment.from(rows));
  const tr = state.tr.replaceWith(tableStart - 1, tableStart - 1 + table.nodeSize, next);
  let end = tableStart; // 光标放到最后填入的一格末尾
  for (let r = 0; r < top + from.length - 1; r++) end += next.child(r).nodeSize;
  end++;
  for (let c = 0; c < left + from[0].length; c++) end += next.child(top + from.length - 1).child(c).nodeSize;
  view.dispatch(tr.setSelection(Selection.near(tr.doc.resolve(end - 1), -1)).scrollIntoView().setMeta('paste', true));
}

/** 取出放得下的前一段文字。 */
function fitText(text: string, room: number): string {
  let out = '';
  for (const ch of text) {
    room -= countText(ch);
    if (room < 0) break;
    out += ch;
  }
  return out;
}

export function pasteText(view: EditorView, raw: string, marks: readonly Mark[], notify: Notify): void {
  const { state } = view, tr = state.tr;
  if (state.selection instanceof CellSelection) { // 选中多格时只写入左上角一格
    const { map, left, top, table, tableStart } = selectedRect(state), pos = tableStart + map.positionAt(top, left, table);
    tr.setSelection(TextSelection.between(tr.doc.resolve(pos + 1), tr.doc.resolve(pos + table.nodeAt(pos - tableStart)!.nodeSize - 1)));
  }
  const { $from, from, to } = tr.selection, $cell = cellAround($from);
  if (!$cell) return;
  const text = raw.replace(/\r\n?/g, '\n').replace(/^\n+|\n+$/g, '');
  const used = countText($cell.nodeAfter!.textContent) - countText(tr.doc.textBetween(from, to));
  const fit = fitText(text, MAX_TEXT - used);
  if (fit !== text) notify(`每个单元格最多 ${MAX_TEXT} 字，超出的部分没有粘贴`);
  if (fit) view.dispatch(tr.replaceSelection(new Slice(Fragment.from(cellLines(fit, marks)), 1, 1)).scrollIntoView().setMeta('paste', true));
}

// —— 命令 ——
/** 单元格里只能有纯文字：完全在表格内时不执行；选区跨过表格时只作用于表格以外的部分。 */
export const outsideTable = (cmd: PMCommand): PMCommand => (state, dispatch, view) => {
  if (inTable(state)) return false;
  return cmd(state, dispatch && (tr => dispatch(restoreTables(state.doc, tr))), view);
};

function restoreTables(before: Node, tr: Transaction): Transaction {
  const old = tablesIn(before), now = tablesIn(tr.doc), { selection } = tr;
  if (!old.length || old.length !== now.length) return tr;
  let changed = false;
  now.forEach(({ node, pos }, i) => {
    if (node.eq(old[i].node) || node.nodeSize !== old[i].node.nodeSize) return;
    tr.replaceWith(pos, pos + node.nodeSize, old[i].node);
    changed = true;
  });
  if (changed) tr.setSelection(Selection.fromJSON(tr.doc, selection.toJSON()));
  return tr;
}

const removeTable: PMCommand = (state, dispatch) => {
  const sel = state.selection, t = findTable(sel.$from);
  const pos = t?.pos ?? (sel instanceof NodeSelection && sel.node.type === N.table ? sel.from : -1);
  if (pos < 0) return false;
  const end = pos + state.doc.nodeAt(pos)!.nodeSize, tr = state.tr;
  if (state.doc.childCount === 1) tr.replaceWith(pos, end, blankLine());
  else tr.delete(pos, end);
  dispatch?.(tr.setSelection(Selection.near(tr.doc.resolve(pos))).scrollIntoView());
  return true;
};

/** 删到一行（列）不剩时，整张表一起删除。 */
const removeLines = (axis: 'row' | 'col'): PMCommand => (state, dispatch) => {
  if (!inTable(state)) return false;
  const { top, bottom, left, right, map } = selectedRect(state);
  const all = axis === 'row' ? bottom - top === map.height : right - left === map.width;
  return (all ? removeTable : axis === 'row' ? deleteRow : deleteColumn)(state, dispatch);
};

const insertTable = (rows: number, cols: number, filename: string): PMCommand => (state, dispatch) => {
  if (inTable(state)) return false;
  const table = makeTable(Array.from({ length: rows }, () => Array.from({ length: cols }, () => makeCell())), filename);
  return insertBlock(table)(state, dispatch && (tr => {
    const { pos } = tablesIn(tr.doc).find(t => t.node === table)!, after = pos + table.nodeSize;
    if (!tr.doc.nodeAt(after)!.isTextblock) tr.insert(after, blankLine()); // 后面总能接着写
    dispatch(tr.setSelection(Selection.near(tr.doc.resolve(pos + 1))).scrollIntoView());
  }));
};

const inCell = (cmd: PMCommand): PMCommand => (state, dispatch) => inTable(state) && cmd(state, dispatch);

/** 不是表格命令时返回 null。 */
export function tableCommand(cmd: Command, notify: Notify): PMCommand | null {
  switch (cmd.type) {
    case 'insertTable': {
      const { rows, cols, filename } = cmd;
      if (rows >= 1 && cols >= 1 && rows <= MAX_ROWS && cols <= MAX_COLS) return insertTable(rows, cols, filename);
      return () => { notify(`表格最多 ${MAX_ROWS} 行 ${MAX_COLS} 列`); return false; };
    }
    case 'addRowBefore': return inCell(addRowBefore);
    case 'addRowAfter': return inCell(addRowAfter);
    case 'addColBefore': return inCell(addColumnBefore);
    case 'addColAfter': return inCell(addColumnAfter);
    case 'deleteRow': return removeLines('row');
    case 'deleteCol': return removeLines('col');
    case 'deleteTable': return removeTable;
    default: return null;
  }
}

// —— 上限 ——
const LIMIT_TEXT = [`一条笔记最多 ${MAX_TABLES} 个表格`, `表格最多 ${MAX_ROWS} 行`, `表格最多 ${MAX_COLS} 列`, `每个单元格最多 ${MAX_TEXT} 字`];
const overCache = new WeakMap<Node, number[]>();
/** 各项超出上限的量，顺序同 LIMIT_TEXT。 */
function overLimit(doc: Node): number[] {
  const tables = tablesIn(doc), sum = [Math.max(0, tables.length - MAX_TABLES), 0, 0, 0];
  for (const { node } of tables) {
    let over = overCache.get(node);
    if (!over) {
      let text = 0;
      for (const row of node.children) for (const cell of row.children) text += Math.max(0, countText(cell.textContent) - MAX_TEXT);
      overCache.set(node, over = [0, Math.max(0, node.childCount - MAX_ROWS), Math.max(0, node.firstChild!.childCount - MAX_COLS), text]);
    }
    over.forEach((n, i) => { sum[i] += n; });
  }
  return sum;
}

/** 任何途径都不能让表格越过上限；已经超出的旧内容可以照常改小。输入法组字不能打断，结束后再截掉多出的字。 */
function limitPlugin(notify: Notify): Plugin {
  let allowed = MAX_TEXT;
  const cellCount = (state: EditorState) => countText(cellAround(state.selection.$from)?.nodeAfter?.textContent ?? '');
  return new Plugin({
    filterTransaction(tr, state) {
      if (!tr.docChanged || tr.getMeta('composition') !== undefined || tr.getMeta('history$')) return true;
      const before = overLimit(state.doc), hit = overLimit(tr.doc).findIndex((n, i) => n > before[i]);
      if (hit >= 0) notify(LIMIT_TEXT[hit]);
      return hit < 0;
    },
    props: {
      handleDOMEvents: {
        compositionstart: view => { allowed = Math.max(MAX_TEXT, cellCount(view.state)); return false; },
        compositionend: view => {
          if (inTable(view.state)) setTimeout(() => {
            if (view.isDestroyed || view.composing || !view.state.selection.empty) return;
            let extra = cellCount(view.state) - allowed;
            const { $from, from } = view.state.selection;
            if (extra <= 0 || !$from.parent.isTextblock) return;
            const before = $from.parent.textBetween(0, $from.parentOffset, undefined, '\ufffc');
            let cut = before.length;
            while (cut > 0 && extra > 0) extra -= countText(before[--cut]);
            if (/[\udc00-\udfff]/.test(before[cut] ?? '') && cut > 0) cut--; // 不留半个表情
            view.dispatch(view.state.tr.delete(from - (before.length - cut), from));
            notify(LIMIT_TEXT[3]);
          }, 60);
          return false;
        },
      },
    },
  });
}

// —— 按键 ——
const isTableSelected = (sel: Selection): sel is NodeSelection => sel instanceof NodeSelection && sel.node.type === N.table;

/** 退格/删除：先选中旁边的表格，再按一次才删；在单元格边缘不越界。 */
const erase = (dir: -1 | 1): PMCommand => (state, dispatch) => {
  const sel = state.selection, { $from } = sel;
  if (isTableSelected(sel)) return removeTable(state, dispatch);
  if (sel instanceof CellSelection) {
    if (!sel.isRowSelection() || !sel.isColSelection() || findTable($from)!.node.textContent.trim()) return false; // 有文字时只清空
    return removeTable(state, dispatch);
  }
  if (!sel.empty || !$from.parent.isTextblock) return false;
  const edge = dir < 0 ? $from.parentOffset === 0 : $from.parentOffset === $from.parent.content.size;
  if (!edge) return false;
  const $cell = cellAround($from);
  if ($cell) return $from.index(-1) === (dir < 0 ? 0 : $cell.nodeAfter!.childCount - 1);
  if ($from.depth !== 1 || dir < 0 && $from.parent.attrs.indent) return false;
  const $gap = state.doc.resolve(dir < 0 ? $from.before() : $from.after()), near = dir < 0 ? $gap.nodeBefore : $gap.nodeAfter;
  if (near?.type !== N.table) return false;
  dispatch?.(state.tr.setSelection(NodeSelection.create(state.doc, dir < 0 ? $gap.pos - near.nodeSize : $gap.pos)).scrollIntoView());
  return true;
};

/** 表格在正文最前或最后时，方向键走出表格会补一个空行。 */
const leave = (dir: -1 | 1, key: 'up' | 'down' | 'left' | 'right'): PMCommand => (state, dispatch, view) => {
  const sel = state.selection, t = findTable(sel.$from);
  const pos = t?.pos ?? (isTableSelected(sel) ? sel.from : -1);
  if (pos < 0) return false;
  const edge = dir < 0 ? pos : pos + state.doc.nodeAt(pos)!.nodeSize;
  if (edge !== (dir < 0 ? 0 : state.doc.content.size)) return false;
  if (t) {
    if (!(sel instanceof TextSelection) || !sel.empty || !view?.endOfTextblock(key)) return false;
    const rect = selectedRect(state), $p = sel.$from, vertical = key === 'up' || key === 'down';
    if ($p.index(-1) !== (dir < 0 ? 0 : $p.node(-1).childCount - 1)) return false;
    if (dir < 0 ? rect.top > 0 : rect.bottom < rect.map.height) return false;
    if (!vertical && (dir < 0 ? rect.left > 0 : rect.right < rect.map.width)) return false;
  }
  const tr = state.tr.insert(edge, blankLine());
  dispatch?.(tr.setSelection(TextSelection.create(tr.doc, edge + 1)).scrollIntoView());
  return true;
};

const tab = (dir: -1 | 1): PMCommand => (state, dispatch, view) => {
  if (!inTable(state)) return false;
  if (goToNextCell(dir)(state, dispatch) || dir < 0 || !view) return true;
  const rows = findTable(state.selection.$from)!.node.childCount;
  addRowAfter(state, view.dispatch);
  if (findTable(view.state.selection.$from)?.node.childCount !== rows) goToNextCell(1)(view.state, view.dispatch);
  return true;
};

/** 要排在普通编辑按键之前。 */
export function tablePlugins(notify: Notify): Plugin[] {
  const back = erase(-1), del = erase(1);
  return [
    limitPlugin(notify),
    keymap({
      Tab: tab(1), 'Shift-Tab': tab(-1),
      Enter: state => state.selection instanceof CellSelection,
      Backspace: back, 'Mod-Backspace': back, 'Shift-Backspace': back, Delete: del, 'Mod-Delete': del,
      ArrowUp: leave(-1, 'up'), ArrowDown: leave(1, 'down'), ArrowLeft: leave(-1, 'left'), ArrowRight: leave(1, 'right'),
    }),
  ];
}
