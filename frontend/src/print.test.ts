// @vitest-environment jsdom
import { expect, test } from 'vitest';
import { printDocument } from './print';

test('只含标题和正文，去掉屏幕专用元素、查找高亮和末尾空行', () => {
  const el = document.createElement('div');
  el.className = 'vn-editor ProseMirror';
  el.setAttribute('contenteditable', 'true');
  el.innerHTML = '<p>甲<mark class="vn-find vn-find-cur">乙</mark></p><div class="vn-table-tools">上插行</div><div class="vn-image" draggable="true"><img src="/res/abc" loading="lazy"></div><p><br class="ProseMirror-trailingBreak"></p>';
  const doc = new DOMParser().parseFromString(printDocument('标<题>', el), 'text/html');
  expect(doc.title).toBe('标<题>');
  expect(doc.body.innerHTML).toBe('<h1 class="print-title">标&lt;题&gt;</h1><div class="vn-editor"><p>甲<mark class="">乙</mark></p><div class="vn-image"><img src="/res/abc"></div></div>');
  expect(el.querySelector('.vn-table-tools')).not.toBeNull(); // 不影响界面上的编辑器
  const paged = new DOMParser().parseFromString(printDocument('', el, true), 'text/html');
  expect(paged.querySelector('.paged tbody td .vn-editor')).not.toBeNull();
  expect(paged.querySelector('.print-title')).toBeNull();
});
