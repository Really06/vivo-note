import { findAll } from '../search';
import { h } from './dom';

/** 把命中的关键词包上 <mark>，其余仍是纯文本。 */
export function highlight(text: string, query: string): (Node | string)[] {
  const out: (Node | string)[] = [];
  let at = 0;
  for (const i of findAll(text, query)) {
    out.push(text.slice(at, i), h('mark', {}, text.slice(i, i + query.length)));
    at = i + query.length;
  }
  out.push(text.slice(at));
  return out;
}

const LEAD = 8;

/** 单行显示放不下时，从命中处前几个字开始，保证关键词看得见。 */
export function clipToHit(text: string, query: string): string {
  const i = findAll(text, query)[0] ?? 0;
  if (i <= LEAD + 2) return text;
  let from = i - LEAD;
  if (/[\udc00-\udfff]/.test(text[from])) from++; // 不拆开表情等双字符
  return `…${text.slice(from)}`;
}
