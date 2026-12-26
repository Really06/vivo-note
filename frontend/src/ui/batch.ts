import type { NoteItem } from '../api';

export interface BatchResult { done: NoteItem[]; failed: number; error: string }

/** 逐条执行，某条失败不影响其它。 */
export async function runBatch(items: NoteItem[], fn: (item: NoteItem) => Promise<unknown>): Promise<BatchResult> {
  const r: BatchResult = { done: [], failed: 0, error: '' };
  for (const item of items) {
    try {
      await fn(item);
      r.done.push(item);
    } catch (e) {
      r.failed++;
      r.error ||= e instanceof Error ? e.message.slice(0, 120) : '';
    }
  }
  return r;
}

/** 结果提示，如「已删除 3 条笔记」「删除：成功 2 条，失败 1 条（原因）」。 */
export function batchText(what: string, r: BatchResult, ok = `已${what} ${r.done.length} 条笔记`): string {
  if (!r.failed) return ok;
  const why = r.error ? `（${r.error}）` : '';
  return r.done.length ? `${what}：成功 ${r.done.length} 条，失败 ${r.failed} 条${why}` : `${what}失败${why || '，请重试'}`;
}
