// @vitest-environment jsdom
// 待办视图：用 mock 后端在完整界面里跑主要流程。
import { beforeAll, expect, test, vi } from 'vitest';
import { api } from '../api';

const $ = <T extends HTMLElement>(s: string, root: ParentNode = document) => root.querySelector<T>(s)!;
const $$ = <T extends HTMLElement>(s: string, root: ParentNode = document) => [...root.querySelectorAll<T>(s)];
const ready = (fn: () => void) => vi.waitFor(fn, { timeout: 4000 });
const later = (ms: number) => new Promise((r) => setTimeout(r, ms));
const mock = () => (window as unknown as { mock: { failOn(...g: string[]): void; remoteEdit(g: string): void } }).mock;
const group = (guid: string) => $(`.todo-group[data-guid="${guid}"]`);
const texts = (guid: string) => $$('.todo-row', group(guid)).map((r) => ($('.todo-check', r).getAttribute('aria-checked') === 'true' ? 'x ' : '') + $('.todo-text', r).textContent);
const check = (guid: string, text: string) => $('.todo-check', $$('.todo-row', group(guid)).find((r) => $('.todo-text', r).textContent === text)!);
const count = () => $('[data-id="todos"] .place-count').textContent;
const filter = (f: string) => $(`[data-filter="${f}"]`).click();
const press = (el: Element, key: string, more: KeyboardEventInit = {}) => el.dispatchEvent(new KeyboardEvent('keydown', { key, bubbles: true, cancelable: true, ...more }));
const search = (v: string) => { const i = $<HTMLInputElement>('.todos .search input'); i.value = v; i.dispatchEvent(new Event('input')); };
const enter = async () => {
  $('[data-id="todos"]').click();
  await ready(() => expect($('.todos').hidden).toBe(false));
  await later(120);
};

beforeAll(async () => {
  document.body.innerHTML = '<div id="app"></div>';
  window.matchMedia = (() => ({ matches: false, addEventListener() {} })) as never;
  Element.prototype.scrollIntoView = vi.fn();
  document.hasFocus = () => true;
  await import('../main');
});

test('从侧栏进入：默认未完成，按笔记分组，编辑区不可操作', async () => {
  expect(count()).toBe('4');
  await enter();
  await ready(() => expect($$('.todo-group').map((g) => g.dataset.guid)).toEqual(['note-1', 'note-7']));
  expect(texts('note-1')).toEqual(['全麦面包', '番茄和鸡蛋']);
  expect($('.todo-progress', group('note-1')).textContent).toBe('2/4');
  expect($('.todo-meta', group('note-1')).textContent).toContain('生活');
  expect($('[data-id="todos"]').classList.contains('active')).toBe(true);
  expect(document.querySelectorAll('.place.active')).toHaveLength(1);
  expect($('.editor-pane').hasAttribute('inert') && $('.list-pane').hasAttribute('inert')).toBe(true);
});

test('勾选后留在原位；切换筛选后才移走；编辑器同步更新', async () => {
  const box = check('note-1', '全麦面包');
  box.click();
  expect(box.getAttribute('aria-checked')).toBe('true'); // 立即生效
  expect($('.todo-progress', group('note-1')).textContent).toBe('3/4');
  await ready(() => expect(count()).toBe('3'));
  expect(texts('note-1')).toEqual(['x 全麦面包', '番茄和鸡蛋']);
  expect(check('note-1', '全麦面包')).toBe(box); // 刷新时复用元素
  await ready(() => expect($$('.body .vn-todo-item').filter((t) => t.dataset.done === 'true')).toHaveLength(3));
  filter('done');
  await ready(() => expect(texts('note-1')).toEqual(['x 牛奶两盒', 'x 全麦面包', 'x 洗衣液']));
  expect(group('note-7')).toBeNull();
  filter('open');
  await ready(() => expect(texts('note-1')).toEqual(['番茄和鸡蛋']));
});

test('连点以最后一次为准；最后一项勾完后整组仍在', async () => {
  const box = check('note-1', '番茄和鸡蛋');
  box.click(); box.click(); box.click();
  await ready(() => expect(count()).toBe('2'));
  await later(300);
  expect(texts('note-1')).toEqual(['x 番茄和鸡蛋']);
  box.click();
  await ready(() => expect(count()).toBe('3'));
  await later(300);
  expect(texts('note-1')).toEqual(['番茄和鸡蛋']);
});

test('失败时恢复并提示', async () => {
  mock().failOn('note-7');
  check('note-7', '发会议纪要').click();
  expect(texts('note-7')[0]).toBe('x 发会议纪要');
  await ready(() => expect($('.toast').textContent).toContain('勾选失败'));
  expect(texts('note-7')).toEqual(['发会议纪要', '更新排期表']);
  expect($('.todo-progress', group('note-7')).textContent).toBe('0/2');
  mock().failOn();
});

test('添加：回车后继续输入，期间刷新不打断；失败时文字还在', async () => {
  $('.todo-add', group('note-7')).click();
  const input = $<HTMLInputElement>('.todo-form input', group('note-7'));
  expect(document.activeElement).toBe(input);
  input.value = '新 <一>';
  press(input, 'Enter');
  expect(input.value).toBe('');
  input.value = '正在输';
  mock().remoteEdit('note-1');
  await ready(() => expect(texts('note-7')).toEqual(['发会议纪要', '更新排期表', '新 <一>']));
  await later(300);
  expect([document.activeElement === input, input.value]).toEqual([true, '正在输']);
  press(input, 'Enter', { isComposing: true }); // 输入法选词的回车不算
  expect(input.value).toBe('正在输');
  mock().failOn('note-7');
  press(input, 'Enter');
  await ready(() => expect(input.value).toBe('正在输'));
  mock().failOn();
  press(input, 'Escape');
  expect($('.todo-form', group('note-7')).hidden).toBe(true);
  expect(document.activeElement).toBe($('.todo-add', group('note-7')));
});

test('折叠会记住；搜索时先展开；键盘移动', async () => {
  $('.todo-fold', group('note-7')).click();
  expect(texts('note-7')).toEqual([]);
  expect(localStorage.getItem('todo-folded')).toBe('["note-7"]');
  search('排期');
  await ready(() => expect($$('.todo-group')).toHaveLength(1));
  expect(texts('note-7')).toEqual(['更新排期表']);
  expect($('.todo-text mark').textContent).toBe('排期');
  search('不存在的');
  await ready(() => expect($('.todos .empty').textContent).toBe('没有找到相关待办'));
  search('');
  await ready(() => expect($$('.todo-group')).toHaveLength(2));
  expect(texts('note-7')).toEqual([]);
  $('.todo-fold', group('note-7')).click();
  const first = $('.todo-check', $$('.todo-group')[0]);
  first.focus();
  press(first, 'End');
  expect(document.activeElement).toBe($$('.todo-check').at(-1));
  press(document.activeElement!, 'ArrowUp');
  expect(document.activeElement).toBe($$('.todo-check').at(-2));
  press(document.activeElement!, 'Home');
  expect(document.activeElement).toBe(first);
});

test('编辑器里有未保存的改动：先保存再勾选，不产生冲突副本', async () => {
  $('[data-id="all"]').click();
  expect($('.todos').hidden).toBe(true);
  expect($('.editor-pane').hasAttribute('inert')).toBe(false);
  await ready(() => expect($('.note-item[data-guid="note-1"]')).not.toBeNull());
  $('.note-item[data-guid="note-1"]').click();
  await enter();
  await ready(() => expect(group('note-1')).not.toBeNull());
  const title = $<HTMLInputElement>('input.title');
  title.value = '刚改的标题';
  title.dispatchEvent(new Event('input'));
  check('note-1', '番茄和鸡蛋').click();
  await ready(() => expect($('.todo-title', group('note-1')).textContent).toBe('刚改的标题'));
  const d = await api.getNote('note-1');
  expect(d.title).toBe('刚改的标题');
  expect(d.content).toContain('done="true">番茄和鸡蛋');
  expect(await api.listNotes({ scope: 'all', sort: 'update', query: '冲突副本' })).toHaveLength(0);
});

test('打开笔记并定位；当前列表里没有这条时回到全部', async () => {
  $('[data-id="nb-trip"]').click();
  await enter();
  await ready(() => expect(group('note-7')).not.toBeNull());
  vi.mocked(Element.prototype.scrollIntoView).mockClear();
  $('.todo-go', $$('.todo-row', group('note-7'))[1]).click();
  await ready(() => expect($<HTMLInputElement>('input.title').value).toBe('项目周会要点'));
  await ready(() => expect(vi.mocked(Element.prototype.scrollIntoView).mock.contexts
    .some((el) => (el as Element).matches('.vn-todo-item') && (el as Element).textContent === '更新排期表')).toBe(true));
  expect($('.todos').hidden).toBe(true);
  expect($('.place-title').textContent).toBe('全部');
  expect($('.note-item.selected').dataset.guid).toBe('note-7');
  expect($('.save-state').textContent).toBe(''); // 高亮不算改动
});

test('快捷键进入和离开；盖住编辑区时查找落在待办搜索框', async () => {
  const key = (code: string, mods: KeyboardEventInit) => document.body.dispatchEvent(new KeyboardEvent('keydown', { code, bubbles: true, cancelable: true, ...mods }));
  key('KeyD', { ctrlKey: true, shiftKey: true });
  await ready(() => expect($('.todos').hidden).toBe(false));
  key('KeyF', { ctrlKey: true });
  expect(document.activeElement).toBe($('.todos .search input'));
  key('F11', {});
  expect($('.shell').classList.contains('focus-mode')).toBe(false);
  key('KeyD', { ctrlKey: true, shiftKey: true });
  expect($('.todos').hidden).toBe(true);
});
