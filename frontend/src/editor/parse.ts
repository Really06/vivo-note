// vivo 正文 HTML → 文档。不认识的内容整体存为 raw / raw_inline，不做任何猜测。
import { Mark, type Node } from 'prosemirror-model';
import { WRAP_TAGS } from './compare';
import { splitAttrs, toBody } from './html';
import { marksJSON, schema } from './schema';

const { nodes: N, marks: M } = schema;
const LISTS: Record<string, [string, string]> = {
  ul: ['bullet_list', 'li'], ol: ['ordered_list', 'li'], 'vnote-todo': ['todo_list', 'todo-item'],
};
const INLINE = new Set(['span', 'strong', 'em', 'a', 'vnote-mark', 'br', 'vnote-symbol', 'vnote-font', ...WRAP_TAGS]);
let wrapKey = 0;

export function parseHTML(html: string): Node {
  const blocks = html ? parseBlocks(toBody(html)) : [];
  return N.doc.create(null, blocks.length ? blocks : N.paragraph.create({ align: 'left' }));
}

export function parseBlocks(parent: ParentNode): Node[] {
  const out: Node[] = [];
  let loose: ChildNode[] = []; // 没有段落包裹的行内内容：照常显示，但比较不会通过，因此只读
  const flush = () => { if (loose.length) out.push(textblock('paragraph', {}, loose)); loose = []; };
  for (const n of Array.from(parent.childNodes)) {
    if (n.nodeType === 3 ? loose.length || n.nodeValue!.trim() : n.nodeType === 1 && INLINE.has((n as Element).localName)) loose.push(n);
    else if (n.nodeType === 1) { flush(); out.push(parseBlock(n as Element)); }
  }
  flush();
  return out;
}

function parseBlock(el: Element): Node {
  const tag = el.localName, leaf = !el.childNodes.length;
  if (tag === 'p') {
    const indent = /^[1-9]$/.test(el.getAttribute('indent') ?? '');
    const { attrs, style, extra } = splitAttrs(el, indent ? ['htype', 'indent'] : ['htype'], ['text-align']);
    return textblock('paragraph', { align: style['text-align'] ?? null, indent: Number(attrs.indent ?? 0), htype: attrs.htype ?? null, extra }, el.childNodes);
  }
  if (tag === 'vnote-image' && leaf) {
    const { attrs, extra } = splitAttrs(el, ['guid', 'filename'], []);
    return N.image.create({ ...attrs, extra });
  }
  if (tag === 'vnote-divider' && leaf) return N.divider.create({ extra: splitAttrs(el, [], []).extra });
  return (tag === 'vnote-table' && parseTable(el)) || (LISTS[tag] && parseList(el)) || N.raw.create({ html: el.outerHTML });
}

/** 结构不符合「文字在前、子列表在后」时返回 null，由调用方整体保留。 */
function parseList(el: Element): Node | null {
  const [listType, itemTag] = LISTS[el.localName];
  const items: Node[] = [];
  for (const c of Array.from(el.childNodes)) {
    if (c.nodeType === 3 && !c.nodeValue!.trim()) continue;
    if (c.nodeType !== 1 || (c as Element).localName !== itemTag) return null;
    const kids = Array.from(c.childNodes);
    const isList = (n: ChildNode) => n.nodeType === 1 && (n as Element).localName in LISTS;
    const at = kids.findIndex(isList), split = at < 0 ? kids.length : at;
    const lists: Node[] = [];
    for (const k of kids.slice(split)) {
      const list = isList(k) && parseList(k as Element);
      if (!list) return null;
      lists.push(list);
    }
    const todo = itemTag === 'todo-item';
    const { attrs, style, extra } = splitAttrs(c as Element, todo ? ['done'] : [], ['text-align']);
    items.push(N[todo ? 'todo_item' : 'list_item'].create(
      { align: style['text-align'] ?? null, extra, ...(todo && { done: attrs.done ?? null }) },
      [textblock('item_text', {}, kids.slice(0, split)), ...lists]));
  }
  return items.length ? N[listType].create({ extra: splitAttrs(el, [], []).extra }, items) : null;
}

/** 只接受行列整齐、单元格里只有文字的表格，其余返回 null，整体保留为只读。 */
function parseTable(el: Element): Node | null {
  const rows: Node[] = [];
  for (const tr of Array.from(el.childNodes) as Element[]) {
    if (tr.localName !== 'table-tr') return null;
    const cells: Node[] = [];
    for (const td of Array.from(tr.childNodes) as Element[]) {
      const lines = td.localName === 'table-td' && !td.hasAttribute('colspan') && !td.hasAttribute('rowspan') && parseCell(td);
      if (!lines) return null;
      cells.push(N.table_cell.create({ extra: splitAttrs(td, [], []).extra }, lines));
    }
    if (!cells.length || rows.length && rows[0].childCount !== cells.length) return null;
    rows.push(N.table_row.create({ extra: splitAttrs(tr, [], []).extra }, cells));
  }
  const { attrs, extra } = splitAttrs(el, ['filename'], []);
  return rows.length ? N.table.create({ filename: attrs.filename ?? null, extra }, rows) : null;
}

function parseCell(td: Element): Node[] | null {
  const lines: Node[] = [];
  let loose: ChildNode[] = [];
  const flush = () => { if (loose.length) lines.push(textblock('cell_line', {}, loose)); loose = []; };
  for (const n of Array.from(td.childNodes)) {
    if (n.nodeType === 1 && (n as Element).localName === 'p') {
      flush();
      lines.push(textblock('cell_line', { p: true, extra: splitAttrs(n as Element, [], []).extra }, n.childNodes));
    } else if (n.nodeType === 3 || n.nodeType === 1 && INLINE.has((n as Element).localName)) loose.push(n);
    else return null;
  }
  flush();
  if (lines.some(l => l.children.some(c => c.type === N.raw_inline))) return null;
  if (lines.length > 1) return lines.map(l => (l.attrs.p ? l : l.type.create({ ...l.attrs, p: null }, l.content)));
  return lines.length ? lines : [N.cell_line.create()];
}

function textblock(type: string, attrs: object, children: Iterable<ChildNode>): Node {
  const inline: Node[] = [];
  for (const c of children) parseInline(c, Mark.none, inline);
  // 空格式标签与相邻文字格式相同就是多余的；整行只有一个时记到行上，方便在空行里输入
  const mergeable = (n?: Node) => !!n && (n.isText || n.type === N.empty_run);
  const kept: Node[] = [];
  inline.forEach((n, i) => {
    const near = [kept[kept.length - 1], inline[i + 1]];
    if (n.type !== N.empty_run || !near.some(m => mergeable(m) && Mark.sameSet(m!.marks, n.marks))) kept.push(n);
  });
  if (kept.length === 1 && kept[0].type === N.empty_run) return N[type].create({ ...attrs, empty: marksJSON(kept[0].marks) });
  return N[type].create(attrs, kept);
}

function parseInline(n: ChildNode, marks: readonly Mark[], out: Node[]): void {
  if (n.nodeType === 3) { out.push(schema.text(n.nodeValue!, marks)); return; }
  if (n.nodeType !== 1) return;
  const el = n as Element;
  const own = parseMarks(el);
  if (own) {
    const inner = own.reduce((set, m) => m.addToSet(set), marks);
    if (el.childNodes.length) el.childNodes.forEach(c => parseInline(c, inner, out));
    else out.push(N.empty_run.create(null, null, inner));
  } else if (el.localName === 'br') out.push(N.hard_break.create({ extra: splitAttrs(el, [], []).extra }, null, marks));
  else out.push(N.raw_inline.create({ html: el.outerHTML }, null, marks));
}

function parseMarks(el: Element): Mark[] | null {
  const tag = el.localName;
  if (tag === 'strong' || tag === 'em') return el.attributes.length ? null : [M[tag].create()];
  if (tag === 'a') {
    const { attrs, extra } = splitAttrs(el, ['href'], []);
    return [M.link.create({ href: attrs.href ?? null, extra })];
  }
  if (tag === 'vnote-mark') {
    const { attrs, extra } = splitAttrs(el, ['vcolor'], []);
    return [M.highlight.create({ vcolor: attrs.vcolor ?? null, extra })];
  }
  if (WRAP_TAGS.includes(tag)) return el.childNodes.length ? [M.wrap.create({ tag, extra: splitAttrs(el, [], []).extra, key: ++wrapKey })] : null;
  if (tag !== 'span') return null;

  const { attrs, style, extra } = splitAttrs(el, ['vcolor'], ['font-size', 'text-decoration']);
  const out: Mark[] = [];
  let rest = extra;
  if ('font-size' in style) out.push(M.font_size.create({ size: style['font-size'] }));
  if ('text-decoration' in style) {
    const parts = style['text-decoration'].split(/\s+/);
    if (parts.every(p => p === 'underline' || p === 'line-through')) {
      for (const p of parts) out.push(M[p === 'underline' ? 'underline' : 'strike'].create());
    } else rest = { attrs: { ...rest?.attrs }, style: { ...rest?.style, 'text-decoration': style['text-decoration'] } };
  }
  if ('vcolor' in attrs) out.push(M.color.create({ vcolor: attrs.vcolor }));
  if (rest || !out.length) out.push(M.span_extra.create({ extra: rest }));
  return out;
}
