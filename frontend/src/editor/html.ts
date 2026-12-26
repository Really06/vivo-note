// HTML 读写的底层小工具：解析、style 拆分、转义。

/** 用 DOMParser 解析（不执行脚本、不加载资源），返回 body。 */
export function toBody(html: string): HTMLElement {
  return new DOMParser().parseFromString('<!DOCTYPE html><html><body>' + html, 'text/html').body;
}

/** 拆分 style 声明，引号和括号内的分号不算分隔符。 */
export function parseStyle(style: string | null): [string, string][] {
  const decls: string[] = [];
  let cur = '', quote = '', depth = 0;
  for (const ch of style ?? '') {
    if (quote) { if (ch === quote) quote = ''; }
    else if (ch === '"' || ch === "'") quote = ch;
    else if (ch === '(') depth++;
    else if (ch === ')') depth = Math.max(0, depth - 1);
    else if (ch === ';' && !depth) { decls.push(cur); cur = ''; continue; }
    cur += ch;
  }
  decls.push(cur);
  return decls.filter(d => d.trim()).map(d => {
    const i = d.indexOf(':');
    return i < 0 ? [d.trim(), ''] : [d.slice(0, i).trim().toLowerCase(), d.slice(i + 1).trim()];
  });
}

/** 已知元素上编辑器不认识的属性与样式，原样带着走。 */
export interface Extra { attrs: Record<string, string>; style: Record<string, string> }

/** 取出认识的属性/样式，其余放进 extra（没有则为 null）。 */
export function splitAttrs(el: Element, attrNames: string[], styleNames: string[]) {
  const attrs: Record<string, string> = {}, style: Record<string, string> = {};
  const extra: Extra = { attrs: {}, style: {} };
  for (const a of Array.from(el.attributes)) {
    if (a.name !== 'style') (attrNames.includes(a.name) ? attrs : extra.attrs)[a.name] = a.value;
  }
  for (const [k, v] of parseStyle(el.getAttribute('style'))) (styleNames.includes(k) ? style : extra.style)[k] = v;
  const has = Object.keys(extra.attrs).length + Object.keys(extra.style).length > 0;
  return { attrs, style, extra: has ? extra : null };
}

export function escapeText(s: string): string {
  return s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/\u00a0/g, '&nbsp;');
}

type Values = Record<string, string | null | undefined>;

/** 生成开始标签。attrs/style 覆盖 extra 中的同名项，值为 null 表示不设置。 */
export function openTag(tag: string, attrs: Values = {}, style: Values = {}, extra: Extra | null = null): string {
  const allStyle: Values = { ...extra?.style }, allAttrs: Values = { ...attrs };
  for (const k in style) if (style[k] != null) allStyle[k] = style[k];
  for (const k in extra?.attrs) if (attrs[k] == null) allAttrs[k] = extra!.attrs[k];
  const css = Object.entries(allStyle).filter(([, v]) => v != null).map(([k, v]) => `${k}: ${v};`).join(' ');
  let out = '<' + tag;
  if (css) out += ` style="${escapeAttr(css)}"`;
  for (const [k, v] of Object.entries(allAttrs)) if (v != null) out += ` ${k}="${escapeAttr(v)}"`;
  return out + '>';
}

function escapeAttr(s: string): string {
  return escapeText(s).replace(/"/g, '&quot;');
}
