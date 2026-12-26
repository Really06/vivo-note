// 文档 → vivo 正文 HTML，写法与官方编辑器的输出一致。
import type { Mark, Node } from 'prosemirror-model';
import { escapeText, openTag } from './html';
import { emptyMarks } from './schema';

const LIST_TAG: Record<string, string> = { bullet_list: 'ul', ordered_list: 'ol', todo_list: 'vnote-todo' };

export function serialize(doc: Node): string {
  return children(doc);
}

function children(node: Node, from = 0): string {
  let out = '';
  for (let i = from; i < node.childCount; i++) out += serializeBlock(node.child(i));
  return out;
}

export function serializeBlock(node: Node): string {
  const a = node.attrs;
  switch (node.type.name) {
    case 'paragraph':
      return openTag('p', { htype: a.htype, indent: a.indent ? String(a.indent) : null }, { 'text-align': a.align }, a.extra) + inline(node) + '</p>';
    case 'bullet_list': case 'ordered_list': case 'todo_list': {
      const tag = LIST_TAG[node.type.name];
      return `${openTag(tag, {}, {}, a.extra)}${children(node)}</${tag}>`;
    }
    case 'list_item': case 'todo_item': {
      const tag = node.type.name === 'todo_item' ? 'todo-item' : 'li';
      return `${openTag(tag, { done: a.done }, { 'text-align': a.align }, a.extra)}${inline(node.child(0))}${children(node, 1)}</${tag}>`;
    }
    case 'image': return openTag('vnote-image', { guid: a.guid, filename: a.filename }, {}, a.extra) + '</vnote-image>';
    case 'divider': return openTag('vnote-divider', {}, {}, a.extra) + '</vnote-divider>';
    case 'raw': return a.html;
    default: throw new Error('未知节点 ' + node.type.name);
  }
}

function inline(block: Node): string {
  let out = '';
  let open: Mark[] = [];
  const moveTo = (marks: readonly Mark[]) => {
    let keep = 0;
    while (keep < open.length && keep < marks.length && open[keep].eq(marks[keep])) keep++;
    for (let i = open.length; i > keep; i--) out += markTags(open[i - 1])[1];
    for (const m of marks.slice(keep)) out += markTags(m)[0];
    open = marks.slice();
  };
  if (!block.childCount && block.attrs.empty) moveTo(emptyMarks(block));
  block.forEach(n => {
    moveTo(n.marks);
    if (n.isText) out += escapeText(n.text!);
    else if (n.type.name === 'raw_inline') out += n.attrs.html;
    else if (n.type.name === 'hard_break') out += openTag('br', {}, {}, n.attrs.extra);
  });
  moveTo([]);
  return out;
}

function markTags(m: Mark): [string, string] {
  const a = m.attrs;
  switch (m.type.name) {
    case 'strong': case 'em': return [`<${m.type.name}>`, `</${m.type.name}>`];
    case 'link': return [openTag('a', { href: a.href }, {}, a.extra), '</a>'];
    case 'highlight': return [openTag('vnote-mark', { vcolor: a.vcolor }, {}, a.extra), '</vnote-mark>'];
    case 'wrap': return [openTag(a.tag, {}, {}, a.extra), `</${a.tag}>`];
    case 'font_size': return [openTag('span', {}, { 'font-size': a.size }), '</span>'];
    case 'underline': return [openTag('span', {}, { 'text-decoration': 'underline' }), '</span>'];
    case 'strike': return [openTag('span', {}, { 'text-decoration': 'line-through' }), '</span>'];
    case 'color': return [openTag('span', { vcolor: a.vcolor }), '</span>'];
    default: return [openTag('span', {}, {}, a.extra), '</span>'];
  }
}

/** 两份文档的保存结果是否不同。未改动的块是同一对象，直接跳过，不做全文序列化。 */
export function differs(a: Node, b: Node): boolean {
  if (a === b) return false;
  if (a.childCount !== b.childCount) return true;
  for (let i = 0; i < a.childCount; i++) {
    const x = a.child(i), y = b.child(i);
    if (x !== y && !x.eq(y) && serializeBlock(x) !== serializeBlock(y)) return true;
  }
  return false;
}
