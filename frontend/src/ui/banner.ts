import type { LoginInfo, State } from '../api';
import { h } from './dom';
import { leftText } from './format';

/** 顶部状态条：保存失败、登录、首次同步、离线。 */
export class Banner {
  readonly el = h('div', { class: 'banners', attrs: { role: 'status' } });
  private state: State | null = null;
  private failed = 0;
  private key = '';

  private login: LoginInfo | null = null;

  constructor(private cb: { login(): void; relogin(): void; retry(): void }) {}

  setState(s: State): void { this.state = s; this.render(); }
  setLogin(i: LoginInfo): void { this.login = i; this.render(); }
  setFailed(n: number): void { this.failed = n; this.render(); }

  private render(): void {
    const s = this.state;
    const first = s?.loggedIn && !s.needLogin ? s.firstSync : undefined;
    const kind = !s ? '' : s.needLogin || !s.loggedIn ? (s.needLogin && s.lastSync ? 'relogin' : 'login') : !s.online ? 'offline' : first ? 'first' : '';
    // 快到期的提醒每天可以关掉一次
    const today = new Date().toDateString();
    const soon = !kind && this.login?.soon && localStorage.getItem('login-later') !== today ? leftText(this.login.expires - Date.now()) : '';
    const key = JSON.stringify([kind, this.failed, first, soon]);
    if (key === this.key) return; // 避免无变化时重建、丢失按钮焦点
    this.key = key;
    const button = (text: string, run: () => void) => h('button', { class: 'primary', attrs: { type: 'button' }, on: { click: run } }, text);
    const rows: HTMLElement[] = [];
    if (this.failed) {
      rows.push(h('div', { class: 'banner error' }, h('span', {}, `${this.failed} 条笔记未能保存，内容仍保留在窗口中，请勿关闭`), button('重试', this.cb.retry)));
    }
    if (kind === 'login' || kind === 'relogin') {
      const text = kind === 'relogin' ? '登录已失效，改动会先存在本地，重新登录后继续同步' : '登录 vivo 账号后即可同步笔记';
      rows.push(h('div', { class: 'banner' }, h('span', {}, text), button('登录', this.cb.login)));
    } else if (kind === 'offline') {
      rows.push(h('div', { class: 'banner' }, h('span', {}, '离线，改动已存在本地')));
    } else if (first) {
      const bar = h('progress', { attrs: { 'aria-label': '首次同步进度' } });
      if (first.total > 0) { bar.max = first.total; bar.value = first.done; }
      rows.push(h('div', { class: 'banner' }, h('span', {}, first.total ? `首次同步 ${first.done}/${first.total}` : '正在准备首次同步…'), bar));
    }
    if (soon) {
      rows.push(h('div', { class: 'banner' }, h('span', {}, `vivo 登录${soon}到期，到期后会暂停同步`), button('现在重新登录', this.cb.relogin),
        h('button', { class: 'banner-later', attrs: { type: 'button' }, on: { click: () => { localStorage.setItem('login-later', today); this.render(); } } }, '今天不再提醒')));
    }
    this.el.replaceChildren(...rows);
  }
}
