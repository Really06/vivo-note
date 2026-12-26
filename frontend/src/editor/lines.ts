// 段落 / 列表 / 待办之间的转换。
// 把选区涉及的顶层块摊平成「行」，改完行再按归属重新组成列表，这样各种互转、缩进只需一套逻辑。
import { Fragment, type Mark, type Node, type NodeType } from 'prosemirror-model';
import { TextSelection, type Transaction } from 'prosemirror-state';
import { DEFAULT_SIZE, HEADING_SIZE, emptyMarks, marksJSON, schema, sizeMark } from './schema';

const { nodes: N, marks: M } = schema;
// 官方代码支持嵌套，但手机上的显示尚未验证，暂不允许用 Tab 新建嵌套；验证后改大即可（已有的嵌套照常保留）
const MAX_DEPTH = 1;

export type ListKind = 'bullet' | 'ordered' | 'todo';
export const LIST_TYPE: Record<ListKind, NodeType> = { bullet: N.bullet_list, ordered: N.ordered_list, todo: N.todo_list };

/** 一个具体的列表。同一对象的行属于同一个列表。 */
interface List { type: NodeType; extra: unknown }
export interface Line {
  /** 图片、分割线等非文字块，原样放回 */
  raw?: Node;
  /** 所在的各层列表，空数组表示普通段落 */
  path: List[];
  attrs: { align?: string | null; extra?: unknown; done?: string | null; indent?: number; htype?: string | null };
  empty: unknown;
  content: Fragment;
  /** 文字在文档中的起点 */
  pos: number;
  selected: boolean;
}

export const newList = (kind: ListKind): List => ({
  type: LIST_TYPE[kind],
  extra: kind === 'ordered' ? { attrs: {}, style: { 'list-style-type': 'decimal' } } : null,
});

function flatten(node: Node, pos: number, path: List[], out: Line[]): void {
  if (node.type === N.paragraph) {
    const { empty, ...attrs } = node.attrs;
    out.push({ path, attrs, empty, content: node.content, pos: pos + 1, selected: false });
  } else if (node.type.isInGroup('list')) {
    const inner = [...path, { type: node.type, extra: node.attrs.extra }];
    node.forEach((item, at) => {
      const text = item.child(0), itemPos = pos + 1 + at;
      out.push({ path: inner, attrs: item.attrs, empty: text.attrs.empty, content: text.content, pos: itemPos + 2, selected: false });
      item.forEach((c, offset, i) => { if (i) flatten(c, itemPos + 1 + offset, inner, out); });
    });
  } else out.push({ raw: node, path, attrs: {}, empty: null, content: Fragment.empty, pos, selected: false });
}

/** 父级行被改走后，剩下的子级自动升级，保证每行最多比上一行深一层。 */
function fixDepth(lines: Line[]): void {
  let prev: List[] = [];
  for (const l of lines) {
    let same = 0;
    while (same < prev.length && same < l.path.length && prev[same] === l.path[same]) same++;
    if (l.path.length > same + 1) l.path = [...l.path.slice(0, same), l.path[l.path.length - 1]];
    prev = l.path;
  }
}

/** 行 → 块节点。粘贴也用它生成列表。 */
export function buildBlocks(lines: Line[]): Node[] {
  fixDepth(lines);
  return group(lines, 0, l => l.raw ?? N.paragraph.create({ ...l.attrs, empty: l.empty }, l.content));
}

function group(lines: Line[], depth: number, single: (l: Line) => Node): Node[] {
  const out: Node[] = [];
  for (let i = 0; i < lines.length;) {
    const list = lines[i].path[depth];
    if (!list) { out.push(single(lines[i++])); continue; }
    let end = i;
    while (end < lines.length && lines[end].path[depth] === list) end++;
    const items: Node[] = [];
    while (i < end) {
      const head = lines[i++], from = i;
      while (i < end && lines[i].path.length > depth + 1) i++;
      const todo = list.type === N.todo_list;
      const { align = null, extra = null, done = 'false' } = head.attrs;
      items.push(N[todo ? 'todo_item' : 'list_item'].create({ align, extra, ...(todo && { done }) },
        [N.item_text.create({ empty: head.empty }, head.content), ...group(lines.slice(from, i), depth + 1, single)]));
    }
    out.push(list.type.create({ extra: list.extra }, items));
  }
  return out;
}

/** 对选区涉及的顶层块按行修改，change 返回 false 表示不适用。光标留在原来的文字处。 */
export function editLines(tr: Transaction, change: (lines: Line[]) => boolean): boolean {
  const { $from, $to, anchor, head } = tr.selection, doc = tr.doc;
  let first = $from.index(0), last = Math.min(Math.max(first, $to.indexAfter(0) - 1), doc.childCount - 1);
  // 带上相邻的列表，转换后可以并入
  if (first > 0 && doc.child(first - 1).type.isInGroup('list')) first--;
  if (last < doc.childCount - 1 && doc.child(last + 1).type.isInGroup('list')) last++;
  let start = 0;
  for (let i = 0; i < first; i++) start += doc.child(i).nodeSize;
  const lines: Line[] = [];
  let end = start;
  for (let i = first; i <= last; i++) { flatten(doc.child(i), end, [], lines); end += doc.child(i).nodeSize; }
  for (const l of lines) l.selected = !l.raw && l.pos <= $to.pos && l.pos + l.content.size >= $from.pos;
  if (!lines.some(l => l.selected)) return false;

  const locate = (pos: number) => {
    const line = lines.findIndex(l => !l.raw && pos >= l.pos && pos <= l.pos + l.content.size);
    return line < 0 ? null : { line, offset: pos - lines[line].pos };
  };
  const a = locate(anchor), h = locate(head);
  if (!change(lines)) return false;
  const blocks = buildBlocks(lines);
  tr.replaceWith(start, end, blocks);

  const moved: Line[] = [];
  let pos = start;
  for (const b of blocks) { flatten(b, pos, [], moved); pos += b.nodeSize; }
  const at = (p: { line: number; offset: number }) => moved[p.line].pos + p.offset;
  if (a && h) tr.setSelection(TextSelection.create(tr.doc, at(a), at(h)));
  return true;
}

export const kindOf = (l: Line): NodeType | null => l.path[l.path.length - 1]?.type ?? null;

/** 把第 i 行换到新的层级，其子级跟随。 */
function movePath(lines: Line[], i: number, path: List[]): void {
  const depth = lines[i].path.length;
  lines[i].path = path;
  if (!depth || !path.length) return;
  for (let j = i + 1; j < lines.length && lines[j].path.length > depth; j++) lines[j].path = [...path, ...lines[j].path.slice(depth)];
}

export function toParagraph(l: Line): void {
  l.path = [];
  l.attrs = { align: l.attrs.align, extra: l.attrs.extra, indent: 0, htype: null };
}

/** 切换列表：选中的行已全部是该类型则变回段落，否则都转成该类型，并与相邻的同类列表合并。 */
export function toggleList(tr: Transaction, kind: ListKind): boolean {
  return editLines(tr, lines => {
    const type = LIST_TYPE[kind], picked = lines.filter(l => l.selected);
    if (picked.every(l => kindOf(l) === type)) { picked.forEach(toParagraph); return true; }
    const fresh = newList(kind);
    lines.forEach((l, i) => {
      if (!l.selected || kindOf(l) === type) return;
      if (l.attrs.htype) setHeading(l, 0);
      const parents = l.path.slice(0, -1), depth = parents.length;
      const near = lines[i - 1]?.path;
      const join = near?.[depth]?.type === type && parents.every((p, k) => near[k] === p);
      const list = join ? near![depth] : fresh;
      movePath(lines, i, [...parents, list]);
      l.attrs = { align: l.attrs.align, extra: l.attrs.extra };
      const next = lines[i + 1], old = next?.path[depth];
      if (next && !next.selected && old && old !== list && old.type === type && parents.every((p, k) => next.path[k] === p))
        for (const m of lines) if (m.path[depth] === old) m.path = m.path.map(p => (p === old ? list : p));
    });
    return true;
  });
}

/** 列表项缩进/减少缩进；段落改 indent 属性（0–5）。 */
export function indentLines(tr: Transaction, delta: 1 | -1): boolean {
  return editLines(tr, lines => {
    let changed = false, skipDeeper = Infinity;
    lines.forEach((l, i) => {
      const depth = l.path.length;
      if (!l.selected || depth > skipDeeper) return;
      skipDeeper = Infinity;
      if (!depth) {
        const indent = Math.max(0, Math.min(5, (l.attrs.indent ?? 0) + delta));
        changed ||= indent !== l.attrs.indent;
        l.attrs = { ...l.attrs, indent };
        return;
      }
      const prev = lines[i - 1]?.path;
      let path: List[] | null = null;
      if (delta < 0) path = depth > 1 ? l.path.slice(0, -1) : null;
      else if (depth < MAX_DEPTH && prev && prev.length >= depth && prev[depth - 1] === l.path[depth - 1])
        path = prev.length > depth ? prev.slice(0, depth + 1) : [...l.path, { ...l.path[depth - 1] }];
      skipDeeper = depth;
      if (path) { movePath(lines, i, path); changed = true; }
    });
    return changed;
  });
}

/** 设为标题（0 = 正文）。官方标题自带加粗和字号，这里一并处理。 */
export function setHeading(l: Line, level: 0 | 1 | 2 | 3): void {
  const was = l.attrs.htype;
  if (l.path.length) toParagraph(l);
  if (!level && !was) return;
  const htype = level ? 'h' + level : null;
  const restyle = (marks: readonly Mark[]) => {
    const size = sizeMark(htype ? HEADING_SIZE[htype] : DEFAULT_SIZE);
    const base = size.addToSet(marks);
    return htype ? M.strong.create().addToSet(base) : M.strong.removeFromSet(base);
  };
  l.empty = marksJSON(restyle(l.empty ? emptyMarks(N.paragraph.create({ empty: l.empty })) : []));
  l.attrs = { ...l.attrs, htype };
  const kids: Node[] = [];
  l.content.forEach(n => kids.push(n.mark(restyle(n.marks))));
  l.content = Fragment.from(kids);
}
