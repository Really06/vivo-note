// @vitest-environment jsdom
// 用 mock 后端跑通整个界面的主要流程。
import { beforeAll, expect, test, vi } from 'vitest';

const $ = <T extends HTMLElement>(s: string) => document.querySelector<T>(s)!;
const rows = () => [...document.querySelectorAll<HTMLElement>('.note-item')];
const row = (guid: string) => rows().find((r) => r.dataset.guid === guid);
const button = (text: string) => [...document.querySelectorAll('button')].find((b) => b.textContent === text)!;
const title = () => $<HTMLInputElement>('input.title');
const ready = (fn: () => void) => vi.waitFor(fn, { timeout: 4000 });
const mock = () => (window as unknown as { mock: { failSave(b: boolean): void; remoteEdit(g: string): void; state(s: object): void } }).mock;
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
  window.dispatchEvent(new KeyboardEvent('keydown', { key: 'n', ctrlKey: true }));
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
