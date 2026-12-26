// @vitest-environment jsdom
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { htmlToLines, linesToSlice } from './clipboard';
import { toBody } from './html';
import { createEditor, type EditorHandle } from './index';
import { schema } from './schema';
import { serialize } from './serialize';

beforeAll(() => { // jsdom 没有布局
  const rect = () => ({ left: 0, right: 0, top: 0, bottom: 0, width: 0, height: 0 });
  Object.assign(Range.prototype, { getClientRects: () => [rect()], getBoundingClientRect: rect });
});

let ed: EditorHandle | undefined;
function setup(html: string, readOnly = false) {
  const el = document.body.appendChild(document.createElement('div'));
  const cb = { onChange: vi.fn(), onState: vi.fn(), resUrl: (g: string) => '/res/' + g, onPasteImage: vi.fn(), onOpenLink: vi.fn() };
  const h = (ed = createEditor(el, cb));
  return { el, cb, h, res: h.load(html, { readOnly }) };
}
afterEach(() => { ed?.destroy(); document.body.innerHTML = ''; });

function fire(target: Element, type: string, clipboard: Record<string, string>, files: File[] = []) {
  const store = { ...clipboard };
  const e = new Event(type, { bubbles: true, cancelable: true });
  Object.assign(e, { clipboardData: { files, getData: (k: string) => store[k] ?? '', setData: (k: string, v: string) => { store[k] = v; }, clearData: () => {} } });
  target.dispatchEvent(e);
  return store;
}
const root = (el: Element) => el.querySelector('.vn-editor')!;
const todo = '<vnote-todo><todo-item done="false">a</todo-item><todo-item done="true">b</todo-item></vnote-todo>';

describe('createEditor', () => {
  it('载入不触发 onChange，未改动时原样返回', () => {
    const src = '<p style="text-align:left;"><span vcolor="red" style="font-size:16px">a</span></p>';
    const { h, cb, res } = setup(src);
    expect([res.lossless, h.isDirty(), h.getHTML(), h.textLength()]).toEqual([true, false, src, 1]);
    expect(cb.onChange).not.toHaveBeenCalled();
    expect(h.state()).toMatchObject({ color: 'red', fontSize: 16, list: null, canUndo: false });
  });
  it('空笔记可编辑', () => {
    const { h, res } = setup('');
    expect([res.lossless, h.getHTML(), h.isDirty()]).toEqual([true, '', false]);
    h.run({ type: 'todo' });
    expect(h.isDirty()).toBe(true);
    h.run({ type: 'undo' });
    expect([h.isDirty(), h.getHTML()]).toEqual([false, '']);
  });
  it('有损内容强制只读', () => {
    const { h, el, res, cb } = setup('<p>a</p>\n<p>b</p>');
    expect(res.lossless).toBe(false);
    h.setReadOnly(false);
    expect(root(el).getAttribute('contenteditable')).toBe('false');
    h.run({ type: 'todo' });
    h.insertImage('a.png');
    expect(cb.onChange).not.toHaveBeenCalled();
  });
  it('点击勾选待办；只读时不变', () => {
    const { h, el, cb } = setup(todo);
    const click = () => el.querySelector('.vn-check')!.dispatchEvent(new MouseEvent('mousedown', { bubbles: true, cancelable: true }));
    click();
    expect(h.getHTML()).toBe(todo.replace('false', 'true'));
    expect(cb.onChange).toHaveBeenCalledTimes(1);
    click();
    expect(h.isDirty()).toBe(false);
    h.setReadOnly(true);
    click();
    expect(h.getHTML()).toBe(todo);
  });
  it('插入图片与显示地址', () => {
    const { h, el } = setup('<vnote-image filename="IMG_1_guid(abc)_x.png"></vnote-image><p></p>');
    expect(el.querySelector('.vn-image img')!.getAttribute('src')).toBe('/res/abc');
    h.load('', { readOnly: false });
    h.insertImage('IMG_1_guid(g1).png');
    expect(h.getHTML()).toBe('<vnote-image filename="IMG_1_guid(g1).png"></vnote-image><p style="text-align: left;"></p>');
    expect(el.querySelector('.vn-image img')!.getAttribute('src')).toBe('/res/g1');
  });
  it('原始 HTML 不会进入页面', () => {
    const { el, res } = setup('<vnote-new><img src="x" onerror="alert(1)"><b>文字</b></vnote-new><vnote-table><table-tr><table-td><p><strong>1</strong><iframe src="//x"></iframe></p></table-td></table-tr></vnote-table>');
    expect(res.lossless).toBe(true);
    expect(root(el).querySelector('iframe, [onerror], vnote-new, .vn-card b')).toBeNull();
    expect(el.querySelector('.vn-card')!.textContent).toContain('文字');
    expect(el.querySelector('.vn-table td strong')!.textContent).toBe('1');
  });
  it('链接仅 Ctrl+点击且协议受限', () => {
    const { el, cb } = setup('<p><a href="https://a.b/">x</a><a href="javascript:alert(1)">y</a></p>');
    const [x, y] = Array.from(root(el).querySelectorAll('a'));
    const click = (a: Element, ctrlKey: boolean) => a.dispatchEvent(new MouseEvent('click', { bubbles: true, cancelable: true, ctrlKey }));
    expect(click(x, false)).toBe(false); // 默认跳转被阻止
    expect(cb.onOpenLink).not.toHaveBeenCalled();
    click(x, true); click(y, true);
    expect(cb.onOpenLink.mock.calls).toEqual([['https://a.b/']]);
    expect(y.hasAttribute('href')).toBe(false);
  });
});

describe('粘贴', () => {
  it('图片文件交给界面，有文字时以文字为准', () => {
    const { el, cb, h } = setup('');
    const f = new File(['x'], 'a.png', { type: 'image/png' });
    fire(root(el), 'paste', {}, [f]);
    expect(cb.onPasteImage).toHaveBeenCalledWith(f);
    fire(root(el), 'paste', { 'text/plain': 'x\r\ny' }, [f]);
    expect(cb.onPasteImage).toHaveBeenCalledTimes(1);
    expect(h.getHTML()).toBe('<p style="text-align: left;"><span style="font-size: 16px;">x</span></p><p style="text-align: left;"><span style="font-size: 16px;">y</span></p>');
  });
  it('待办里粘贴多行文字成为多项', () => {
    const { el, h } = setup('<vnote-todo><todo-item done="true"></todo-item></vnote-todo>');
    fire(root(el), 'paste', { 'text/plain': 'x\ny' });
    const s = (t: string) => `<span style="font-size: 16px;">${t}</span>`;
    expect(h.getHTML()).toBe(`<vnote-todo><todo-item done="true">${s('x')}</todo-item><todo-item done="false">${s('y')}</todo-item></vnote-todo>`);
  });
  it('内部复制保留全部格式', () => {
    const src = '<vnote-image guid="g" filename="a.png"></vnote-image><vnote-audio name="r"></vnote-audio>';
    const { el, h } = setup(src);
    const data = fire(root(el), 'copy', {});
    expect(data['text/html']).toContain('data-vn-copy');
    h.load('<p></p>', { readOnly: false });
    fire(root(el), 'paste', data);
    expect(h.getHTML()).toContain('<vnote-image guid="g" filename="a.png"></vnote-image>');
  });
  const conv = (html: string) => serialize(schema.nodes.doc.create(null, linesToSlice(htmlToLines(toBody(html))).content))
    .replace(/ style="text-align: left;"/g, '').replace(/<span style="font-size: 16px;">(.*?)<\/span>/g, '$1');
  it.each([
    ['标题段落', '<h1>T</h1>\n<p>a <b>b</b>\n c<br>d</p>', '<p htype="h1"><strong><span style="font-size: 24px;">T</span></strong></p><p>a <strong>b</strong> c</p><p>d</p>'],
    ['嵌套列表', '<ul>\n<li><p>a</p>\n<ol><li>b</li></ol></li><li>c</li></ul>', '<ul><li>a<ol style="list-style-type: decimal;"><li>b</li></ol></li><li>c</li></ul>'],
    ['复选框', '<ul><li><input type="checkbox" checked> a</li><li><input type="checkbox"> b</li></ul>', '<vnote-todo><todo-item done="true">a</todo-item><todo-item done="false">b</todo-item></vnote-todo>'],
    ['表格转文字', '<table><tr><td>1</td><td>2</td></tr></table>', '<p>1 | 2</p>'],
    ['危险内容', '<script>x()</script><a href="javascript:x()">a</a><a href="https://b.c">d</a><custom-x onclick="1">e</custom-x>', '<p>a<a href="https://b.c">d</a>e</p>'],
    ['代码保留空格', '<pre>a\n  b</pre>', '<p>a</p><p>  b</p>'],
    ['待办降级恢复', '<div class="vn-todo"><div data-done="true"><span class="vn-check"></span><div>a</div></div><div data-done="false">b</div></div>', '<vnote-todo><todo-item done="true">a</todo-item><todo-item done="false">b</todo-item></vnote-todo>'],
  ])('外部 HTML：%s', (_n, html, want) => expect(conv(html)).toBe(want));
});

it('上千待办的长文载入与编辑', () => {
  const items = Array.from({ length: 1500 }, (_, i) => `<todo-item done="${i % 2 === 0}"><span style="font-size: 16px;">第 ${i} 项待办的文字内容，长度大约四十个字符左右，用来模拟真实笔记</span></todo-item>`).join('');
  const { h, el } = setup(`<vnote-todo>${items}</vnote-todo>`);
  const t = performance.now();
  for (let i = 0; i < 20; i++) {
    root(el).querySelectorAll('.vn-check')[i].dispatchEvent(new MouseEvent('mousedown', { bubbles: true, cancelable: true }));
  }
  const ms = (performance.now() - t) / 20;
  console.log(`长文单次修改 ${ms.toFixed(1)} ms`);
  expect(h.isDirty()).toBe(true);
}, 60_000);

it('格式刷：文字格式、标题级别和对齐；待办里只套文字格式', () => {
  const { h, el } = setup('<p htype="h2" style="text-align: center;"><strong><span style="font-size: 20px;"><span vcolor="red">标题</span></span></strong></p><p style="text-align: left;"><span style="font-size: 16px;">正文</span></p><vnote-todo><todo-item done="false"><span style="font-size: 16px;">待办</span></todo-item></vnote-todo>');
  const at = (text: string) => {
    const w = document.createTreeWalker(el, NodeFilter.SHOW_TEXT);
    while (w.nextNode()) if (w.currentNode.textContent === text) break;
    el.querySelector<HTMLElement>('.vn-editor')!.focus();
    getSelection()!.setBaseAndExtent(w.currentNode, 0, w.currentNode, text.length);
    document.dispatchEvent(new Event('selectionchange'));
  };
  h.run({ type: 'pasteFormat' });
  expect(h.isDirty()).toBe(false); // 还没复制过格式
  at('标题'); h.run({ type: 'copyFormat' });
  at('正文'); h.run({ type: 'pasteFormat' });
  expect(h.getHTML()).toContain('<p style="text-align: center;" htype="h2"><strong><span style="font-size: 20px;"><span vcolor="red">正文</span></span></strong></p>');
  at('待办'); h.run({ type: 'pasteFormat' });
  expect(h.getHTML()).toMatch(/<todo-item[^>]*done="false"[^>]*><strong><span style="font-size: 20px;"><span vcolor="red">待办/);
});
