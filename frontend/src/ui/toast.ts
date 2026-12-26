import { h } from './dom';

const region = h('div', { class: 'toasts', attrs: { role: 'status', 'aria-live': 'polite' } });
let timer: ReturnType<typeof setTimeout> | undefined;

/** 底部提示，同时只显示一条。 */
export function toast(text: string, action?: { label: string; run(): void }): void {
  if (!region.isConnected) document.body.append(region);
  clearTimeout(timer);
  const hide = () => region.replaceChildren();
  region.replaceChildren(h('div', { class: 'toast' }, h('span', {}, text), action && h('button', {
    attrs: { type: 'button' }, on: { click: () => { hide(); action.run(); } },
  }, action.label)));
  timer = setTimeout(hide, action ? 8000 : 4000);
}

/** 执行操作，失败时提示。返回是否成功。 */
export async function attempt(what: string, fn: () => Promise<unknown>): Promise<boolean> {
  try {
    await fn();
    return true;
  } catch (e) {
    const detail = e instanceof Error && e.message ? `：${e.message.slice(0, 120)}` : '';
    toast(`${what}失败${detail}`);
    return false;
  }
}
