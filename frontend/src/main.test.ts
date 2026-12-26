// @vitest-environment jsdom
// 用 mock 后端跑通整个界面的主要流程。
import { beforeAll, expect, test, vi } from 'vitest';

const $ = <T extends HTMLElement>(s: string) => document.querySelector<T>(s)!;
const rows = () => [...document.querySelectorAll<HTMLElement>('.note-item')];
const row = (guid: string) => rows().find((r) => r.dataset.guid === guid);
const button = (text: string) => [...document.querySelectorAll('button')].find((b) => b.textContent === text)!;
const title = () => $<HTMLInputElement>('input.title');
const ready = (fn: () => void) => vi.waitFor(fn, { timeout: 4000 });
const mock = () => (window as unknown as { mock: { failSave(b: boolean): void; failOn(...g: string[]): void; remoteEdit(g: string): void; state(s: object): void } }).mock;
const menu = (guid: string) => row(guid)!.dispatchEvent(new MouseEvent('contextmenu', { bubbles: true, cancelable: true, button: 2 }));
const setTitle = (v: string) => { title().value = v; title().dispatchEvent(new Event('input')); };

beforeAll(async () => {
  document.body.innerHTML = '<div id="app"></div>';
  window.matchMedia = (() => ({ matches: false, addEventListener() {} })) as never;
  Element.prototype.scrollIntoView = () => {};
  await import('./main');
});

test('启动后显示列表并打开第一条', () => {
  expect(rows().length).toBeGreaterThan(20);
  expect(title().value).toBe('周末采购清单');
  expect(document.querySelector('.note-title b')).toBeNull();
});

test('改标题后切换，存到原笔记', async () => {
  setTitle('采购');
  row('note-3')!.click();
  await ready(() => expect(title().value).toBe('湖边散步'));
  await ready(() => expect(row('note-1')!.querySelector('.note-title')!.textContent).toBe('采购'));
});

test('保存失败提示，重试后成功', async () => {
  mock().failSave(true);
  setTitle('湖边');
  window.dispatchEvent(new Event('blur'));
  await ready(() => expect($('.banner.error')).not.toBeNull());
  mock().failSave(false);
  button('重试').click();
  await ready(() => expect($('.banner.error')).toBeNull());
  await ready(() => expect(row('note-3')!.textContent).toContain('湖边'));
});

test('外部改动重新载入正文', async () => {
  mock().remoteEdit('note-3');
  await ready(() => expect($('.body').textContent).toContain('手机端追加的一行'));
});

test('只读笔记显示原因', async () => {
  for (const [guid, text] of [['note-8', '手机上查看'], ['note-10', '只能查看'], ['note-11', '正在下载']]) {
    row(guid)!.click();
    await ready(() => expect($('.notice').textContent).toContain(text));
    expect(title().readOnly).toBe(true);
  }
});

test('删除可撤销', async () => {
  row('note-4')!.click();
  await ready(() => expect(row('note-4')!.getAttribute('aria-selected')).toBe('true'));
  $('.note-list').dispatchEvent(new KeyboardEvent('keydown', { key: 'Delete' }));
  await ready(() => { expect(row('note-4')).toBeUndefined(); expect(button('撤销')).toBeTruthy(); });
  button('撤销').click();
  await ready(() => expect(row('note-4')?.getAttribute('aria-selected')).toBe('true'));
});

test('右键置顶、回收站只有恢复', async () => {
  menu('note-4');
  button('置顶').click();
  await ready(() => expect(row('note-4')!.querySelector('.note-pin')).not.toBeNull());
  $('[data-id="trash"]').click();
  await ready(() => expect(rows()).toHaveLength(2));
  menu(rows()[0].dataset.guid!);
  expect([...document.querySelectorAll('.menu-item')].map((b) => b.textContent)).toEqual(['恢复']);
  button('恢复').click();
  await ready(() => expect(rows()).toHaveLength(1));
});

test('新建笔记后光标在标题', async () => {
  window.dispatchEvent(new KeyboardEvent('keydown', { key: 'n', code: 'KeyN', ctrlKey: true }));
  await ready(() => { expect(document.activeElement).toBe(title()); expect(title().value).toBe(''); });
  expect(rows().some((r) => r.textContent!.includes('无标题') && r.classList.contains('selected'))).toBe(true);
});

test('登录与离线提示', () => {
  mock().state({ online: false });
  expect($('.banner').textContent).toContain('离线，改动已存在本地');
  mock().state({ needLogin: true });
  expect(button('登录')).toBeTruthy();
});

test('笔记本：新建、同名报错留在对话框、改名、删除后笔记移到上级', async () => {
  HTMLDialogElement.prototype.showModal ??= function (this: HTMLDialogElement) { this.setAttribute('open', ''); };
  HTMLDialogElement.prototype.close ??= function (this: HTMLDialogElement) { this.removeAttribute('open'); this.dispatchEvent(new Event('close')); };
  const input = () => $<HTMLInputElement>('.dialog input');
  const submit = () => $('.dialog form').dispatchEvent(new Event('submit', { cancelable: true }));
  const places = () => [...document.querySelectorAll('.place-row .place-name')].map((e) => e.textContent);
  const options = (name: string) => [...document.querySelectorAll('.place-row')].find((r) => r.textContent!.startsWith(name))!.dispatchEvent(new MouseEvent('contextmenu', { button: 2, bubbles: true, cancelable: true }));
  for (const expected of [null, '已有同名笔记本']) {
    $('[title="新建笔记本"]').click();
    input().value = '甲';
    submit();
    await ready(() => { if (expected) expect($('.dialog-error').textContent).toBe(expected); else { expect(document.querySelector('.dialog')).toBeNull(); expect(places()).toContain('甲'); } });
  }
  button('取消').click();
  options('甲');
  button('重命名').click();
  input().value = '乙';
  submit();
  await ready(() => { expect(places()).toContain('乙'); expect(places()).not.toContain('甲'); });
  options('乙');
  button('删除笔记本').click();
  expect($('.dialog').textContent).toContain('里面没有笔记');
  submit();
  await ready(() => expect(places()).not.toContain('乙'));
});

const list = () => $('.note-list');
const press = (el: Element, key: string, more: KeyboardEventInit = {}) => el.dispatchEvent(new KeyboardEvent('keydown', { key, code: /^[a-z]$/i.test(key) ? `Key${key.toUpperCase()}` : key === ',' ? 'Comma' : key, bubbles: true, cancelable: true, ...more }));
const click = (guid: string, more: MouseEventInit = {}) => row(guid)!.dispatchEvent(new MouseEvent('click', { bubbles: true, ...more }));
const picked = () => rows().filter((r) => r.classList.contains('selected')).map((r) => r.dataset.guid);
const toastText = () => document.querySelector('.toast')?.textContent ?? '';
const place = (id: string) => $(`[data-id="${id}"]`);

test('多选：切换前保存，Ctrl、Shift、全选与取消', async () => {
  place('all').click();
  await ready(() => expect(row('note-3')).toBeTruthy());
  click('note-3');
  await ready(() => expect(title().value).toBe('湖边'));
  setTitle('湖边二');
  click('note-1', { ctrlKey: true });
  expect($('.multi').textContent).toContain('已选中 2 条笔记');
  expect($('.multi').hidden).toBe(false);
  expect($('.doc').hidden).toBe(true);
  await ready(() => expect(row('note-3')!.textContent).toContain('湖边二'));
  expect(picked().sort()).toEqual(['note-1', 'note-3']);

  click('note-1', { ctrlKey: true }); // 只剩一条时回到单选并打开
  await ready(() => { expect($('.doc').hidden).toBe(false); expect(title().value).toBe('湖边二'); });
  expect(picked()).toEqual(['note-3']);

  const order = rows().map((r) => r.dataset.guid!);
  const i = order.indexOf('note-3');
  click(order[i + 3], { shiftKey: true });
  expect(picked()).toEqual(order.slice(i, i + 4));
  press(list(), 'a', { ctrlKey: true });
  expect(picked()).toHaveLength(order.length);
  press(list(), 'Escape');
  await ready(() => expect(picked()).toEqual([order[i + 3]]));
  click('note-3');
  await ready(() => expect(title().value).toBe('湖边二'));
});

test('批量删除：部分失败说明条数，可一次撤销', async () => {
  mock().failOn('note-5');
  click('note-3');
  for (const g of ['note-5', 'note-7']) click(g, { ctrlKey: true });
  press(list(), 'Delete');
  await ready(() => expect(toastText()).toContain('成功 2 条，失败 1 条'));
  expect([row('note-3'), row('note-7')]).toEqual([undefined, undefined]);
  await ready(() => expect(picked()).toEqual(['note-5'])); // 失败的一条仍在
  mock().failOn();
  button('撤销').click();
  await ready(() => { expect(row('note-3')).toBeTruthy(); expect(row('note-7')).toBeTruthy(); });
  expect(toastText()).toContain('已恢复 2 条笔记');
});

test('批量右键作用于全部选中项；全部删除后打开相邻笔记', async () => {
  click('note-3');
  click('note-5', { ctrlKey: true });
  menu('note-5');
  button('置顶').click();
  await ready(() => expect(row('note-3')!.querySelector('.note-pin') && row('note-5')!.querySelector('.note-pin')).toBeTruthy());
  expect($('.multi').textContent).toContain('取消置顶');
  menu('note-3');
  button('删除 2 条笔记').click();
  await ready(() => expect(toastText()).toContain('已删除 2 条笔记'));
  await ready(() => { expect(picked()).toHaveLength(1); expect($('.doc').hidden).toBe(false); });
  button('撤销').click();
  await ready(() => expect(row('note-5')).toBeTruthy());
});

/** 按住某行拖到目标上松开。 */
async function drag(guid: string, target: Element, hover?: () => void) {
  const at = (type: string, x: number, buttons: number) => new PointerEvent(type, { bubbles: true, clientX: x, clientY: 0, button: type === 'pointermove' ? -1 : 0, buttons });
  document.elementFromPoint = () => target;
  row(guid)!.dispatchEvent(at('pointerdown', 0, 1));
  window.dispatchEvent(at('pointermove', 50, 1));
  hover?.();
  window.dispatchEvent(at('pointerup', 50, 0));
  await new Promise((r) => setTimeout(r)); // 松开后的 click 会被吃掉
}

test('拖到笔记本移动，拖到最近删除可撤销，原处不接受', async () => {
  await drag('note-14', place('nb-work'), () => {
    expect(place('nb-work').classList.contains('drop-target')).toBe(true);
    expect($('.drag-ghost').textContent).toContain('尖括号');
  });
  expect(document.querySelector('.drag-ghost, .drop-target')).toBeNull();
  await ready(() => expect(toastText()).toBe('已移动到「工作」'));
  await drag('note-14', place('nb-work'), () => expect(document.querySelector('.drop-target')).toBeNull());
  await drag('note-14', place('all'), () => expect(document.querySelector('.drop-target')).toBeNull());

  click('note-14');
  click('note-16', { ctrlKey: true });
  await drag('note-16', place('unfiled'), () => expect($('.drag-ghost').textContent).toBe('2 条笔记'));
  await ready(() => expect(toastText()).toBe('已移动到「未分类」')); // note-16 本来就在未分类
  await drag('note-16', place('trash'));
  await ready(() => expect(row('note-14') ?? row('note-16')).toBeUndefined());
  button('撤销').click();
  await ready(() => expect(row('note-14') && row('note-16')).toBeTruthy());
});

test('Esc 取消拖动', async () => {
  const before = toastText();
  await drag('note-14', place('nb-work'), () => press(document.body, 'Escape'));
  await new Promise((r) => setTimeout(r, 80));
  expect(toastText()).toBe(before);
});

test('搜索：摘要取命中处并高亮，打开后正文高亮且不抢焦点，不触发保存', async () => {
  const box = $<HTMLInputElement>('.search input');
  press(window as never, 'f', { ctrlKey: true, shiftKey: true });
  expect(document.activeElement).toBe(box);
  box.value = '第 77 站';
  box.dispatchEvent(new Event('input'));
  await ready(() => expect(rows()).toHaveLength(1));
  expect($('.note-digest mark').textContent).toBe('第 77 站');
  click('note-9');
  await ready(() => expect($('.vn-find-cur').textContent).toBe('第 77 站'));
  expect($('.find-bar').hidden).toBe(false);
  expect($('.find-count').textContent).toBe('1/1');
  expect(document.activeElement).toBe(box);
  expect($('.save-state').textContent).toBe('');
  box.value = '';
  box.dispatchEvent(new Event('input'));
  await ready(() => expect(rows().length).toBeGreaterThan(5));
  expect([$('.find-bar').hidden, document.querySelector('.vn-find')]).toEqual([true, null]);
});

test('笔记内查找：Ctrl+F、上下切换、Esc 回到正文', async () => {
  press(window as never, 'f', { ctrlKey: true });
  const input = $<HTMLInputElement>('.find-bar input');
  expect(document.activeElement).toBe(input);
  input.value = '薄荷';
  input.dispatchEvent(new Event('input'));
  expect($('.find-count').textContent).toBe('1/120');
  press(input, 'Enter');
  expect($('.find-count').textContent).toBe('2/120');
  press(input, 'Enter', { shiftKey: true });
  press(input, 'Enter', { shiftKey: true });
  expect($('.find-count').textContent).toBe('120/120');
  press(input, 'Escape');
  expect($('.find-bar').hidden).toBe(true);
  expect($('.body').contains(document.activeElement)).toBe(true);
  press(window as never, 'f', { ctrlKey: true });
  click('note-14');
  await ready(() => expect(title().value).toContain('尖括号'));
  expect($('.find-bar').hidden).toBe(true);
});

test('双击图片打开查看层，期间全局快捷键不生效', async () => {
  click('note-3');
  await ready(() => expect(document.querySelector('.vn-image img')).not.toBeNull());
  const n = rows().length;
  $('.vn-image img').dispatchEvent(new MouseEvent('dblclick', { bubbles: true }));
  expect($('.viewer')).not.toBeNull();
  press(document.body, 'n', { ctrlKey: true });
  press(document.body, 'Escape');
  expect(document.querySelector('.viewer')).toBeNull();
  expect(rows()).toHaveLength(n);
});

test('回收站多选为恢复；设置打开时列表按键不生效', async () => {
  place('trash').click();
  await ready(() => expect(rows()).toHaveLength(1));
  place('all').click();
  await ready(() => expect(rows().length).toBeGreaterThan(5));
  click('note-3');
  click('note-5', { ctrlKey: true });
  press(list(), 'Delete');
  await ready(() => expect(row('note-5')).toBeUndefined());
  place('trash').click();
  await ready(() => expect(rows()).toHaveLength(3));
  press(list(), 'a', { ctrlKey: true });
  expect([...document.querySelectorAll('.multi-btn')].map((b) => b.textContent)).toEqual(['恢复', '取消选择']);
  button('恢复').click();
  await ready(() => expect(rows()).toHaveLength(0));
  place('all').click();
  await ready(() => expect(row('note-5')).toBeTruthy());
  press(window as never, ',', { ctrlKey: true });
  await ready(() => expect($('.settings').hidden).toBe(false));
  press(list(), 'a', { ctrlKey: true });
  expect(picked().length).toBeLessThan(2);
});

test('分栏：方向键调整并记住，双击恢复', () => {
  const s = $('.split-list');
  press(s, 'ArrowRight');
  expect([s.getAttribute('aria-valuenow'), localStorage.getItem('width-list')]).toEqual(['290', '290']);
  s.dispatchEvent(new MouseEvent('dblclick'));
  expect($('.shell').style.getPropertyValue('--list-w')).toBe('280px');
});

test('MCP：开关、范围勾选、撤销', async () => {
  const click = (s: string) => $(s).click();
  click('[title^="设置"]');
  await ready(() => expect($('.settings').hidden).toBe(false));
  [...document.querySelectorAll<HTMLElement>('.set-tab')].find((b) => b.textContent === 'MCP')!.click();
  await ready(() => expect($('[data-key="mcp-enabled"]').getAttribute('aria-checked')).toBe('false'));
  click('[data-key="mcp-enabled"]');
  await ready(() => expect($('[data-key="mcp-enabled"]').getAttribute('aria-checked')).toBe('true'));
  click('[data-key="开放范围-except"]');
  await ready(() => expect($<HTMLInputElement>('[data-key="book-0"]').checked).toBe(false)); // 换方式时不沿用旧的勾选
  click('[data-key="book-0"]');
  await ready(() => expect($('.settings').textContent).toContain('已勾选 1 个，这些笔记本不开放'));
  click('[data-key="undo-1"]');
  await ready(() => expect(document.querySelector('[data-key="undo-1"]')).toBeNull());
  click('[title^="关闭设置"]');
});

test('外部修改的确认框：刚弹出时不能点允许，回应后关闭', async () => {
  (mock() as unknown as { confirm(): void }).confirm();
  await ready(() => expect($('.confirm').textContent).toContain('想修改这条笔记的文字'));
  expect((button('允许') as HTMLButtonElement).disabled).toBe(true);
  await ready(() => expect((button('允许') as HTMLButtonElement).disabled).toBe(false));
  button('允许').click();
  await ready(() => expect(document.querySelector('.confirm')).toBeNull());
});

test('快捷键：Ctrl+D 建待办、改键、切换模板', async () => {
  const press = (code: string, on: Element, mods: KeyboardEventInit = { ctrlKey: true }) => {
    const e = new KeyboardEvent('keydown', { code, bubbles: true, cancelable: true, ...mods });
    on.dispatchEvent(e);
    return e.defaultPrevented;
  };
  press('KeyN', document.body);
  await ready(() => { expect(document.activeElement).toBe(title()); expect(title().value).toBe(''); });
  const editor = () => $('.vn-editor');
  expect(press('KeyD', title())).toBe(false); // 标题里不生效
  editor().focus();
  expect(press('KeyD', editor())).toBe(true);
  expect(editor().querySelectorAll('.vn-check')).toHaveLength(1);
  press('Enter', editor());
  expect($('.vn-todo-item').dataset.done).toBe('true');
  expect($('[data-action="todo"]').title).toBe('待办 (Ctrl+D)');

  const tab = async () => {
    $('[data-action="settings"]').click();
    await ready(() => expect($('.settings').hidden).toBe(false));
    [...document.querySelectorAll<HTMLElement>('.set-tab')].find((b) => b.textContent === '快捷键')!.click();
  };
  await tab();
  $('[data-key="add-divider"]').click();
  press('KeyD', $('[data-key="add-divider"]'));
  await ready(() => expect($('[data-action="divider"]').title).toBe('分割线 (Ctrl+D)'));
  expect($('[data-action="todo"]').title).toBe('待办');
  $('[data-key="快捷键模板-notion"]').click();
  await ready(() => expect($('[data-action="todo"]').title).toBe('待办 (Ctrl+Shift+4)'));
  button('撤销').click();
  await ready(() => expect($('[data-action="divider"]').title).toBe('分割线 (Ctrl+D)'));
  $('[data-key="keys-reset"]').click();
  await ready(() => expect($('[data-action="todo"]').title).toBe('待办 (Ctrl+D)'));
  $('[title^="关闭设置"]').click();
});
