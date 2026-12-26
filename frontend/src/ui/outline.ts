import type { Heading } from '../editor';
import { h, iconButton } from './dom';

/** 正文右侧的目录。 */
export class Outline {
  readonly el: HTMLElement;
  private list = h('div', { class: 'outline-list' });
  private last = '';

  constructor(private read: () => Heading[], private go: (pos: number) => void, toggled: (open: boolean) => void) {
    this.el = h('aside', { class: 'outline', attrs: { 'aria-label': '目录', hidden: '' } },
      h('header', {}, h('span', {}, '目录'), iconButton('close', '关闭目录', () => { this.toggle(false); toggled(false); })), this.list);
  }

  get isOpen(): boolean { return !this.el.hidden; }
  toggle(open: boolean): void { this.el.hidden = !open; this.last = ''; this.refresh(); }

  refresh(): void {
    if (this.el.hidden) return;
    const items = this.read();
    const now = JSON.stringify(items.map((x) => [x.level, x.text]));
    if (now === this.last) return;
    this.last = now;
    this.list.replaceChildren(...(items.length ? items.map((x, i) => {
      const b = h('button', { class: `outline-item l${x.level}`, attrs: { type: 'button', title: x.text }, on: { click: () => { const at = this.read()[i]; if (at) this.go(at.pos); } } }, x.text);
      return b;
    }) : [h('p', { class: 'set-hint' }, '还没有目录。把段落设为“标题 1–3”后会出现在这里。')]));
  }
}
