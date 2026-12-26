// 关键词定位，列表高亮与笔记内查找共用。只忽略 ASCII 字母的大小写，与后端搜索一致；不改变字符位置。
/** 只替换特殊空格。 */
const plain = (s: string) => s.replace(/\u00a0/g, ' ');
export const fold = (s: string) => s.replace(/[A-Z]+/g, (c) => c.toLowerCase()).replace(/\u00a0/g, ' ');

/** 各处命中的起始位置，互不重叠。 */
export function findAll(text: string, query: string, matchCase = false): number[] {
  const out: number[] = [];
  const norm = matchCase ? plain : fold;
  const q = norm(query);
  if (!q) return out;
  const s = norm(text);
  for (let i = s.indexOf(q); i >= 0; i = s.indexOf(q, i + q.length)) out.push(i);
  return out;
}
