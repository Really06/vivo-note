// @vitest-environment jsdom
import { expect, test } from 'vitest';
import type { NoteItem } from '../api';
import { batchText, runBatch } from './batch';
import { clipToHit, highlight } from './highlight';
import { EDITOR_MIN, fitColumns } from './split';
import { clampView, fitScale, openViewer, viewerOpen, zoomAt } from './viewer';

const html = (parts: (Node | string)[]) => { const d = document.createElement('div'); d.append(...parts); return d.innerHTML; };

test('关键词高亮只拼文本，不解析 HTML', () => {
  expect(html(highlight('<b>Ab</b> aB', 'ab'))).toBe('&lt;b&gt;<mark>Ab</mark>&lt;/b&gt; <mark>aB</mark>');
  expect(html(highlight('İabc', 'ABC'))).toBe('İ<mark>abc</mark>');
  expect(html(highlight('原文', ''))).toBe('原文');
  expect(clipToHit('一二三四五六七八九十甲乙丙关键词', '关键词')).toBe('…六七八九十甲乙丙关键词');
  expect(clipToHit('前面关键词', '关键词')).toBe('前面关键词');
});

test('批量操作：部分失败继续执行并说明条数', async () => {
  const items = ['a', 'b', 'c'].map((guid) => ({ guid }) as NoteItem);
  const seen: string[] = [];
  const r = await runBatch(items, async (n) => { seen.push(n.guid); if (n.guid === 'b') throw new Error('原因'); });
  expect(seen).toEqual(['a', 'b', 'c']);
  expect(r.done.map((n) => n.guid)).toEqual(['a', 'c']);
  expect(batchText('删除', r)).toBe('删除：成功 2 条，失败 1 条（原因）');
  expect(batchText('删除', { done: items, failed: 0, error: '' })).toBe('已删除 3 条笔记');
  expect(batchText('删除', { done: [], failed: 3, error: '原因' })).toBe('删除失败（原因）');
});

test('分栏宽度保证编辑区最小宽度', () => {
  expect(fitColumns(1400, 320, 460)).toEqual({ side: 320, list: 460 });
  for (let w = 1000; w < 1400; w += 7) {
    const { side, list } = fitColumns(w, 320, 460);
    expect(w - 30 - side - list).toBeGreaterThanOrEqual(EDITOR_MIN);
  }
  expect(fitColumns(1000, 0, 460)).toEqual({ side: 0, list: 460 });
});

test('缩放以指针为中心，平移不拖出空白', () => {
  const v = zoomAt({ scale: 1, x: 10, y: 0 }, 2, 50, 20);
  expect((50 - v.x) / 2).toBe(50 - 10); // 指针下仍是图片上的同一点
  expect((20 - v.y) / 2).toBe(20);
  expect(fitScale({ w: 100, h: 50 }, { w: 800, h: 600 })).toBe(1);
  expect(clampView({ scale: 1, x: 900, y: 50 }, { w: 1000, h: 300 }, { w: 800, h: 600 })).toEqual({ scale: 1, x: 100, y: 0 });
});

test('看图：左右键切换，Esc 关闭并还原焦点', () => {
  const b = document.body.appendChild(document.createElement('button'));
  b.focus();
  openViewer([{ src: 'data:,1', guid: '1' }, { src: 'data:,2', guid: '2' }], 0);
  const press = (key: string) => document.body.dispatchEvent(new KeyboardEvent('keydown', { key, bubbles: true }));
  const count = () => document.querySelector('.viewer-count')!.textContent;
  press('ArrowLeft');
  expect(count()).toBe('1 / 2');
  press('ArrowRight');
  expect([count(), document.querySelector('.viewer-img')!.getAttribute('src')]).toEqual(['2 / 2', 'data:,2']);
  press('Escape');
  expect([viewerOpen(), document.querySelector('.viewer'), document.activeElement]).toEqual([false, null, b]);
});
