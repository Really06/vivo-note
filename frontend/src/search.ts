// 关键词定位，列表高亮与笔记内查找共用。只忽略 ASCII 字母的大小写，与后端搜索一致；不改变字符位置。
export const fold = (s: string) => s.replace(/[A-Z]+/g, (c) => c.toLowerCase()).replace(/\u00a0/g, ' ');

/** 各处命中的起始位置，互不重叠。 */
export function findAll(text: string, query: string): number[] {
  const out: number[] = [];
  const q = fold(query);
  if (!q) return out;
  const s = fold(text);
  for (let i = s.indexOf(q); i >= 0; i = s.indexOf(q, i + q.length)) out.push(i);
  return out;
}
