import { afterEach, beforeEach, expect, test, vi } from 'vitest';
import type { Draft, NoteDetail, SaveResult } from '../api';
import { NoteSession, Saver, type SessionView } from './session';

const note = (guid: string, content: string): NoteDetail => ({
  guid, title: '', digest: '', notebookGuid: '0', createTime: 0, updateTime: 0, stickTop: false, bgColor: '', type: 1,
  encrypted: false, trashed: false, pending: false, thumb: '', snippet: '', remoteRev: 0, content, contentReady: true, resources: [],
});

function setup() {
  const db: Record<string, NoteDetail> = { a: note('a', 'A0'), b: note('b', 'B0') };
  const calls: { draft: Draft; ok(): void; conflict(copy: string): void; fail(): void }[] = [];
  const shown = { title: '', html: '', base: '', renders: 0 };
  const view: SessionView = {
    getTitle: () => shown.title,
    getHTML: () => shown.html,
    isDirty: () => shown.html !== shown.base,
    render: (d) => { shown.title = d.title; shown.html = shown.base = d.content; shown.renders++; return !d.trashed; },
    updateMeta: () => {},
    setGuid: () => {},
    clear: () => {},
  };
  const saver = new Saver((draft) => new Promise<SaveResult>((resolve, reject) => {
    calls.push({
      draft,
      ok: () => { Object.assign(db[draft.guid], draft); resolve({ note: db[draft.guid], conflictGuid: '' }); },
      conflict: (copy: string) => { db[copy] = { ...db[draft.guid], ...draft, guid: copy, remoteRev: 0, title: '副本' }; resolve({ note: db[draft.guid], conflictGuid: copy }); },
      fail: () => reject(new Error('x')),
    });
  }), { saved: (d, i) => session.onSaved(d, i), conflict: (g, c) => { session.onConflict(g, c); }, status: () => {} });
  const session: NoteSession = new NoteSession(saver, view, async (g) => ({ ...db[g] }));
  const type = (html: string) => { shown.html = html; session.touch(); };
  const settle = () => vi.advanceTimersByTimeAsync(0);
  return { db, calls, shown, saver, session, type, settle };
}

beforeEach(() => { vi.useFakeTimers(); });
afterEach(() => { vi.useRealTimers(); });

test('停止输入 800ms 后才保存，没有实际变化不保存', async () => {
  const t = setup();
  await t.session.open('a');
  t.type('A1');
  await vi.advanceTimersByTimeAsync(799);
  expect(t.calls).toHaveLength(0);
  await vi.advanceTimersByTimeAsync(1);
  expect(t.calls.map((c) => c.draft)).toEqual([{ guid: 'a', remoteRev: 0, content: 'A1' }]);
  t.calls[0].ok(); await t.settle();
  t.type('A1');
  await vi.advanceTimersByTimeAsync(1000);
  expect(t.calls).toHaveLength(1);
  // 存过后撤销回原文仍要保存
  t.type('A0');
  await vi.advanceTimersByTimeAsync(1000);
  expect(t.calls[1].draft.content).toBe('A0');
});

test('切换时旧内容存到旧笔记，迟到的返回不影响新笔记', async () => {
  const t = setup();
  await t.session.open('a');
  t.type('A1');
  await t.session.open('b');
  expect(t.calls[0].draft).toEqual({ guid: 'a', remoteRev: 0, content: 'A1' });
  t.type('B1');
  t.calls[0].ok(); await t.settle();
  expect(t.shown.html).toBe('B1');
  t.session.capture();
  expect(t.calls[1].draft).toEqual({ guid: 'b', remoteRev: 0, content: 'B1' });
});

test('等待新笔记载入期间的输入仍归旧笔记', async () => {
  const t = setup();
  await t.session.open('a');
  const opening = t.session.open('b');
  t.type('A2');
  await opening;
  expect(t.calls[0].draft).toEqual({ guid: 'a', remoteRev: 0, content: 'A2' });
  expect(t.shown.html).toBe('B0');
});

test('连续切换只显示最后一条', async () => {
  const t = setup();
  const r = await Promise.all([t.session.open('a'), t.session.open('b')]);
  expect(r).toEqual([false, true]);
  expect(t.session.guid).toBe('b');
  expect(t.shown.renders).toBe(1);
});

test('保存途中的新输入排队再存，不被覆盖', async () => {
  const t = setup();
  await t.session.open('a');
  t.type('A1'); t.session.capture();
  t.type('A2'); t.session.capture();
  expect(t.calls).toHaveLength(1);
  t.calls[0].ok(); await t.settle();
  expect(t.calls[1].draft.content).toBe('A2');
  expect(t.shown.html).toBe('A2');
  t.calls[1].ok(); await t.settle();
  expect(t.db.a.content).toBe('A2');
});

test('保存失败保留内容，重新打开仍能看到，可重试', async () => {
  const t = setup();
  await t.session.open('a');
  t.type('A1');
  const opening = t.session.open('b');
  t.calls[0].fail(); await opening;
  expect(t.saver.failedCount).toBe(1);
  const back = t.session.open('a');
  t.calls[1].fail(); await back;
  expect(t.shown.html).toBe('A1');
  t.saver.retry();
  t.calls[2].ok(); await t.settle();
  expect(t.db.a.content).toBe('A1');
  expect(t.saver.failedCount).toBe(0);
  expect(t.saver.has('a')).toBe(false);
});

test('变更通知：自己的保存不重载，外部改动重载，有未存内容时不重载', async () => {
  const t = setup();
  await t.session.open('a');
  t.type('A1'); t.session.capture();
  await t.session.refresh();
  t.calls[0].ok(); await t.settle();
  await t.session.refresh();
  expect(t.shown.renders).toBe(1);
  t.db.a.content = 'R';
  t.type('A2');
  await t.session.refresh();
  expect(t.shown.html).toBe('A2');
  t.type('A1'); t.session.capture();
  await t.session.refresh();
  expect(t.shown.html).toBe('R');
  expect(t.shown.renders).toBe(2);
});

test('保存时发现远端已更新：之后的输入进入副本，不写回原笔记', async () => {
  const t = setup();
  await t.session.open('a');
  t.type('A1');
  await vi.advanceTimersByTimeAsync(800);
  Object.assign(t.db.a, { content: '手机', remoteRev: 1 });
  t.type('A2');
  await vi.advanceTimersByTimeAsync(800); // A2 排队中
  t.calls[0].conflict('c'); await t.settle();
  expect(t.session.guid).toBe('c');
  expect(t.calls[1].draft).toEqual({ guid: 'c', remoteRev: 0, content: 'A2' });
  t.calls[1].ok(); await vi.advanceTimersByTimeAsync(0);
  expect(t.db.a.content).toBe('手机');
  expect(t.shown.html).toBe('A2');
  t.type('A3');
  await vi.advanceTimersByTimeAsync(800);
  expect(t.calls[2].draft.guid).toBe('c');
});

test('保存失败后重新打开：仍带旧版本号，不会绕过冲突检查', async () => {
  const t = setup();
  await t.session.open('a');
  t.type('A1');
  await vi.advanceTimersByTimeAsync(800);
  t.calls[0].fail(); await t.settle();
  Object.assign(t.db.a, { content: '手机', remoteRev: 1 });
  await t.session.open('b');
  const opening = t.session.open('a'); await t.settle();
  t.calls[1].fail(); await opening;
  expect(t.shown.html).toBe('A1');
  expect(t.session.note?.remoteRev).toBe(0);
});
