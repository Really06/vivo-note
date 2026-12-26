// @vitest-environment jsdom
import { afterEach, beforeAll, expect, it, vi } from 'vitest';
import { createEditor, type EditorHandle, type FindState } from './index';

beforeAll(() => { // jsdom 没有布局
  const rect = () => ({ left: 0, right: 0, top: 0, bottom: 0, width: 0, height: 0 });
  Object.assign(Range.prototype, { getClientRects: () => [rect()], getBoundingClientRect: rect });
});

let ed: EditorHandle | undefined;
afterEach(() => { ed?.destroy(); document.body.innerHTML = ''; });

function setup(html: string, readOnly = false) {
  const el = document.body.appendChild(document.createElement('div'));
  let last: FindState = { query: '', total: 0, index: -1 };
  const onChange = vi.fn();
  const e = ed = createEditor(el, { onChange, onState() {}, resUrl: () => '', onPasteImage() {}, onOpenLink() {}, onFind: (s) => { last = s; } });
  e.load(html, { readOnly });
  const marked = (cls = 'vn-find') => [...el.querySelectorAll(`.${cls}`)].map((n) => n.textContent);
  return { e, el, onChange, marked, state: () => [last.index, last.total] };
}
const DOC = '<p>Apple 与 a<strong>pp</strong>le</p><vnote-todo><todo-item done="false">买 APPLE</todo-item></vnote-todo><p>ap</p><p>ple</p>';

it('不分大小写、跨行内格式匹配，不跨段落，不改动文档', () => {
  const { e, onChange, marked, state } = setup(DOC);
  e.find('apple', true);
  expect(state()).toEqual([0, 3]);
  expect(marked()).toEqual(['Apple', 'a', 'pp', 'le', 'APPLE']);
  expect(marked('vn-find-cur')).toEqual(['Apple']);
  e.findStep(1);
  expect(marked('vn-find-cur').join('')).toBe('apple');
  e.findStep(1); e.findStep(1);
  expect(state()).toEqual([0, 3]);
  e.findStep(-1);
  expect([state(), marked('vn-find-cur')]).toEqual([[2, 3], ['APPLE']]);
  expect(marked()).toHaveLength(5);
  e.findToCursor();
  e.find('');
  expect(marked()).toEqual([]);
  expect([e.isDirty(), e.getHTML(), onChange.mock.calls.length]).toEqual([false, DOC, 0]);
});

it('只读笔记可用；重新载入后仍高亮并停在原处；特殊字符按原文匹配', () => {
  const { e, marked, state } = setup('<p>a.b a.b&nbsp;c axb</p>', true);
  e.find('a.b', true);
  expect(state()).toEqual([0, 2]);
  e.findStep(1);
  e.load('<p>新行</p><p>a.b a.b a.b</p>', { readOnly: true });
  expect(state()).toEqual([1, 3]);
  e.load('<p>a.b&nbsp;c</p>', { readOnly: true });
  e.find('b c');
  expect([state(), marked()]).toEqual([[0, 1], ['b\u00a0c']]);
  e.find('没有');
  expect([state(), marked()]).toEqual([[-1, 0], []]);
});

it('正文改动后自动更新，当前项跟着位置走', () => {
  const { e, state, onChange } = setup('<p>一 x</p><p>二 x</p>');
  e.find('x', true);
  e.findStep(1);
  e.run({ type: 'divider' }); // 在开头插入内容
  expect(onChange).toHaveBeenCalled();
  expect(state()).toEqual([1, 2]);
  e.run({ type: 'undo' });
  expect(state()).toEqual([1, 2]);
});

it('数千待办的长文足够快', () => {
  const items = Array.from({ length: 3000 }, (_, i) => `<todo-item done="false">第 ${i} 项，待办事项的内容</todo-item>`).join('');
  const { e, state } = setup(`<vnote-todo>${items}</vnote-todo>`);
  const time = (fn: () => void) => { const t = performance.now(); fn(); return Math.round(performance.now() - t); };
  const ms = { 查找: time(() => e.find('项', true)), 下一个: time(() => e.findStep(1)), 编辑: time(() => e.run({ type: 'bold' })), 清除: time(() => e.find('')) };
  console.log(JSON.stringify(ms));
  expect(state()).toEqual([-1, 0]);
  expect(ms.下一个).toBeLessThan(1000);
});
