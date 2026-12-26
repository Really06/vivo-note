// 归一化比较：判断两段正文是否语义相同。load() 用它决定能否安全编辑，宁可误判为不同，不可漏判。
// 只忽略：style 的空格与末尾分号、属性顺序、行内格式的嵌套顺序、相邻同格式片段的合并。
import { parseStyle, toBody } from './html';

/** 纯格式标签：允许改变嵌套顺序、允许相邻同属性合并。 */
const FORMAT = new Set(['span', 'strong', 'em', 'a', 'vnote-mark']);
/** 包着文字、但每个都是独立对象的标签：允许与格式标签交换嵌套，不允许合并。 */
export const WRAP_TAGS = ['vnote-rt', 'vnote-rinfo', 'vnote-underline', 'vnote-i-jump'];

function attrList(el: Element): string[] {
  const out: string[] = [];
  for (const a of Array.from(el.attributes)) {
    if (a.name !== 'style') { out.push(`@${a.name}=${a.value}`); continue; }
    for (const [k, v] of parseStyle(a.value)) {
      const parts = v.split(/\s+/);
      const lines = k === 'text-decoration' && parts.every(p => p === 'underline' || p === 'line-through');
      for (const p of lines ? parts : [v]) out.push(`${k}:${p}`);
    }
  }
  return out.sort();
}

/** 把 DOM 展平成与写法无关的记号序列。 */
export function canonical(root: Element): string[] {
  const out: string[] = [];
  let run: { fmt: string; text: string } | null = null;
  let wraps = 0;
  const flush = () => { if (run) out.push('T' + run.fmt + JSON.stringify(run.text)); run = null; };
  const text = (fmt: string[], s: string) => {
    const key = JSON.stringify([...fmt].sort());
    if (run?.fmt === key) run.text += s;
    else { flush(); run = { fmt: key, text: s }; }
  };
  const walk = (parent: Node, fmt: string[]) => {
    for (const n of Array.from(parent.childNodes)) {
      if (n.nodeType === 3) { text(fmt, n.nodeValue!); continue; }
      if (n.nodeType !== 1) { flush(); out.push(`#${n.nodeType}${n.nodeValue}`); continue; }
      const el = n as Element, tag = el.localName, wrap = WRAP_TAGS.includes(tag);
      if (wrap || FORMAT.has(tag)) {
        const attrs = attrList(el);
        const own = tag === 'span' && attrs.length ? attrs.map(a => 'span ' + a)
          : [JSON.stringify([tag, attrs, wrap ? ++wraps : 0])];
        const inner = [...fmt, ...own];
        if (el.childNodes.length) walk(el, inner); else text(inner, '');
      } else {
        flush();
        out.push('<' + JSON.stringify([tag, attrList(el), [...fmt].sort()]));
        walk(el, []);
        flush();
        out.push('>');
      }
    }
  };
  walk(root, []);
  flush();
  return out;
}

export function equivalent(a: string, b: string): boolean {
  const x = canonical(toBody(a)), y = canonical(toBody(b));
  return x.length === y.length && x.every((t, i) => t === y[i]);
}

/** 原文 → 输出是否无损。另外核对标签总数，防止 HTML 解析阶段就悄悄丢弃或补出标签。 */
export function isLossless(original: string, output: string): boolean {
  const tags = original.match(/<[a-z][^\s/>]*(?:"[^"]*"|'[^']*'|[^>"'])*>/gi)?.length ?? 0;
  return tags === toBody(original).querySelectorAll('*').length && equivalent(original, output);
}
