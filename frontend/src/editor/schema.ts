// 文档结构。节点与标记对应 docs/API.md 第 6 节的正文格式；toDOM 只负责显示，保存走 serialize.ts。
import { Schema, type Attrs, type DOMOutputSpec, type Mark, type Node } from 'prosemirror-model';
import { toBody } from './html';

export const DEFAULT_SIZE = '16px';
export const HEADING_SIZE: Record<string, string> = { h1: '24px', h2: '20px', h3: '18px' };

const ALIGN = /^(left|center|right|start|end|justify)$/;
const SIZE = /^\d+(\.\d+)?(px|pt|em|rem|%)$/;
const CSS_COLOR = /^(rgba?\([\d., %]+\)|#[0-9a-f]{3,8})$/i;

const pick = (re: RegExp, v: unknown) => (typeof v === 'string' && re.test(v) ? v : null);

/** 块上的显示样式。只放行白名单内的值，正文内容不可信。 */
function blockAttrs(a: Attrs, more: Record<string, string | null> = {}) {
  const css: string[] = [];
  const align = pick(ALIGN, a.align), size = pick(SIZE, a.extra?.style['font-size']);
  if (align) css.push(`text-align: ${align}`);
  if (size) css.push(`font-size: ${size}`);
  return { style: css.length ? css.join('; ') : null, ...more };
}

function colorAttrs(name: string, prop: string, value: string | null) {
  const css = pick(CSS_COLOR, value);
  return { [name]: value, style: css ? `${prop}: ${css}` : null };
}

export function safeUrl(url: string | null | undefined): string | null {
  return url && /^(https?:\/\/|mailto:)/i.test(url.trim()) ? url.trim() : null;
}

/** 占位卡片的文字。只取文本，绝不把原始 HTML 放进页面。 */
const CARDS: Record<string, [string, string]> = {
  'vnote-audio': ['◉', '录音'], 'vnote-audio2': ['♪', '音频'], 'vnote-video': ['▶', '视频'], 'vnote-doc': ['▤', '文档'],
  'vnote-table': ['▦', '表格'], 'vnote-image': ['▣', '图片'], 'vnote-symbol': ['◆', '符号'], 'vnote-location': ['⌖', '位置'],
  'vnote-transfer': ['⇄', '转存内容'], 'vnote-shorthand': ['✎', '速记'], 'vnote-layout': ['▥', '版式'],
};
function card(html: string, tag: 'div' | 'span'): DOMOutputSpec {
  const el = toBody(html).firstElementChild;
  const name = el?.localName ?? '';
  // 空的列表、装饰符没有可看的内容，不占位置
  if (!el || /^(ul|ol|vnote-todo|vnote-font)$/.test(name) && !el.textContent) return [tag, { class: 'vn-hidden' }];
  const [icon, label] = CARDS[name] ?? ['□', '暂不支持的内容'];
  const detail = ['name', 'text', 'digest', 'filename'].map(k => el.getAttribute(k)).find(Boolean) || el.textContent || '';
  return [tag, { class: 'vn-card', contenteditable: 'false', title: '原样保留，暂不支持编辑' },
    ['span', { class: 'vn-card-icon' }, icon], ['span', { class: 'vn-card-label' }, label],
    ['span', { class: 'vn-card-text' }, detail.slice(0, 200)]];
}

const textAttrs = { empty: { default: null } }; // 空行里原有的空格式标记（Mark JSON 数组）
const itemAttrs = { align: { default: null }, extra: { default: null } };

export const schema = new Schema({
  nodes: {
    doc: { content: 'block+' },
    paragraph: {
      group: 'block', content: 'inline*',
      attrs: { ...textAttrs, align: { default: null }, indent: { default: 0 }, htype: { default: null }, extra: { default: null } },
      parseDOM: [{ tag: 'p' }],
      toDOM: n => ['p', blockAttrs(n.attrs, {
        'data-indent': n.attrs.indent ? String(Math.min(n.attrs.indent, 5)) : null, 'data-htype': n.attrs.htype,
      }), 0],
    },
    bullet_list: { group: 'block list', content: 'list_item+', attrs: { extra: { default: null } }, toDOM: () => ['ul', 0] },
    ordered_list: {
      group: 'block list', content: 'list_item+', attrs: { extra: { default: null } },
      toDOM: n => {
        const type = pick(/^(decimal|lower-alpha|lower-roman|none)$/, n.attrs.extra?.style['list-style-type']);
        return ['ol', { start: pick(/^\d{1,6}$/, n.attrs.extra?.attrs.start), style: type && `list-style-type: ${type}` }, 0];
      },
    },
    todo_list: { group: 'block list', content: 'todo_item+', attrs: { extra: { default: null } }, toDOM: () => ['div', { class: 'vn-todo' }, 0] },
    list_item: { content: 'item_text list*', attrs: itemAttrs, defining: true, toDOM: n => ['li', blockAttrs(n.attrs), 0] },
    todo_item: {
      content: 'item_text list*', attrs: { ...itemAttrs, done: { default: 'false' } }, defining: true,
      toDOM: n => ['div', blockAttrs(n.attrs, { class: 'vn-todo-item', 'data-done': String(n.attrs.done === 'true') }),
        ['span', { class: 'vn-check', contenteditable: 'false' }], ['div', { class: 'vn-item-body' }, 0]],
    },
    /** 列表项/待办自身的那一行文字，保存时没有对应标签。 */
    item_text: { content: 'inline*', attrs: textAttrs, toDOM: () => ['div', { class: 'vn-line' }, 0] },
    image: {
      group: 'block', atom: true, draggable: true, attrs: { guid: { default: null }, filename: { default: null }, extra: { default: null } },
      toDOM: n => ['div', { class: 'vn-image' }, ['img', { alt: n.attrs.filename ?? '图片', 'data-guid': imageGuid(n.attrs) }]],
    },
    divider: {
      group: 'block', atom: true, attrs: { extra: { default: null } },
      toDOM: n => {
        const a = n.attrs.extra?.attrs ?? {};
        return ['div', { class: 'vn-divider', 'data-type': a.type ?? 'line', 'data-size': a.size, ...colorAttrs('data-vcolor', 'color', a.vcolor ?? null) },
          ['span', a.text ?? '']];
      },
    },
    // 官方格式没有合并单元格和列宽；colspan 等只是 prosemirror-tables 要求的固定值，不保存。含这类属性的表格整体走 raw
    table: {
      group: 'block', content: 'table_row+', tableRole: 'table', isolating: true, attrs: { filename: { default: null }, extra: { default: null } },
      toDOM: () => ['div', { class: 'vn-table' }, ['table', ['tbody', 0]]],
    },
    table_row: { content: 'table_cell+', tableRole: 'row', attrs: { extra: { default: null } }, toDOM: () => ['tr', 0] },
    table_cell: {
      content: 'cell_line+', tableRole: 'cell', isolating: true,
      attrs: { extra: { default: null }, colspan: { default: 1 }, rowspan: { default: 1 }, colwidth: { default: null } }, toDOM: () => ['td', 0],
    },
    /** 单元格里的一行。p：true 原文有 <p> 包裹；false 只有一行时不包裹；null 原文是夹在 <p> 之间的裸文字。 */
    cell_line: {
      content: 'inline*', attrs: { ...textAttrs, p: { default: false }, extra: { default: null } },
      toDOM: n => ['div', blockAttrs({ align: n.attrs.extra?.style['text-align'], extra: n.attrs.extra }, { class: 'vn-line' }), 0],
    },
    raw: { group: 'block', atom: true, attrs: { html: {} }, toDOM: n => card(n.attrs.html, 'div') },
    raw_inline: { group: 'inline', inline: true, atom: true, attrs: { html: {} }, toDOM: n => card(n.attrs.html, 'span') },
    /** 夹在文字之间的空格式标签（如 <span vcolor="red"></span>），不可见，只为原样保留。 */
    empty_run: { group: 'inline', inline: true, atom: true, selectable: false, toDOM: () => ['span', { class: 'vn-hidden' }] },
    hard_break: { group: 'inline', inline: true, selectable: false, attrs: { extra: { default: null } }, parseDOM: [{ tag: 'br' }], toDOM: () => ['br'] },
    text: { group: 'inline' },
  },
  // 顺序即保存时由外到内的嵌套顺序
  marks: {
    wrap: { attrs: { tag: {}, extra: { default: null }, key: {} }, excludes: '', inclusive: false,
      // 录音转文字的片段：带上时间点，供点击跳转
      toDOM: m => ['span', m.attrs.tag === 'vnote-rt' ? { class: 'vn-wrap vn-rt', 'data-rt': m.attrs.extra?.attrs.rinfo } : { class: 'vn-wrap' }, 0] },
    link: {
      attrs: { href: { default: null }, extra: { default: null } }, inclusive: false,
      toDOM: m => ['a', { href: safeUrl(m.attrs.href), title: 'Ctrl+点击打开链接', rel: 'noreferrer' }, 0],
    },
    strong: { parseDOM: [{ tag: 'strong' }, { tag: 'b' }], toDOM: () => ['strong', 0] },
    em: { parseDOM: [{ tag: 'em' }, { tag: 'i' }], toDOM: () => ['em', 0] },
    font_size: {
      attrs: { size: {} }, parseDOM: [{ style: 'font-size', getAttrs: v => (SIZE.test(v) ? { size: v } : false) }],
      toDOM: m => ['span', { style: pick(SIZE, m.attrs.size) && `font-size: ${m.attrs.size}` }, 0],
    },
    highlight: {
      attrs: { vcolor: { default: null }, extra: { default: null } },
      toDOM: m => ['mark', colorAttrs('data-mark', 'background-color', m.attrs.vcolor), 0],
    },
    underline: { parseDOM: [{ tag: 'u' }], toDOM: () => ['u', 0] },
    strike: { parseDOM: [{ tag: 's' }], toDOM: () => ['s', 0] },
    color: {
      attrs: { vcolor: {} }, parseDOM: [{ tag: 'span[data-vcolor]', getAttrs: d => ({ vcolor: d.getAttribute('data-vcolor') }) }],
      toDOM: m => ['span', colorAttrs('data-vcolor', 'color', m.attrs.vcolor), 0],
    },
    span_extra: { attrs: { extra: { default: null } }, excludes: '', inclusive: false, toDOM: () => ['span', 0] },
  },
});

/** 图片资源 guid：优先 guid 属性；手机端插入的图片没有该属性，guid 写在文件名 …_guid(xxx)… 里。 */
export function imageGuid(a: Attrs): string {
  return a.guid || /guid\(([^)]+)\)/.exec(a.filename ?? '')?.[1] || '';
}

export const sizeMark = (size: string): Mark => schema.marks.font_size.create({ size });

/** 该行为空时，输入文字应带上的标记。 */
export function emptyMarks(block: Node): readonly Mark[] {
  if (block.attrs.empty) return block.attrs.empty.map((j: unknown) => schema.markFromJSON(j as object));
  if (block.type === schema.nodes.cell_line) return []; // 单元格里是不带格式的纯文字
  const size = HEADING_SIZE[block.attrs.htype];
  return size ? [schema.marks.strong.create(), sizeMark(size)] : [sizeMark(DEFAULT_SIZE)];
}

export const marksJSON = (marks: readonly Mark[]) => (marks.length ? marks.map(m => m.toJSON()) : null);
