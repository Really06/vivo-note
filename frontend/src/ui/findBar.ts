import type { FindState } from '../editor';
import { h, iconButton } from './dom';

interface Callbacks {
  query(q: string): void;
  step(delta: 1 | -1): void;
  /** toBody：回到正文（按 Esc 或点关闭）。 */
  closed(toBody: boolean): void;
}

/** 笔记内查找条。 */
export class FindBar {
  readonly el: HTMLElement;
  private input = h('input', { attrs: { type: 'text', placeholder: '在笔记中查找', 'aria-label': '在笔记中查找', spellcheck: 'false' } });
  private count = h('span', { class: 'find-count', attrs: { role: 'status' } });
  private buttons: HTMLButtonElement[];

  constructor(private cb: Callbacks) {
    this.buttons = [iconButton('up', '上一个 (Shift+Enter)', () => cb.step(-1)), iconButton('down', '下一个 (Enter)', () => cb.step(1))];
    this.el = h('div', { class: 'find-bar', attrs: { role: 'search', hidden: '' } },
      this.input, this.count, ...this.buttons, iconButton('close', '关闭 (Esc)', () => this.close(true)));
    this.input.addEventListener('input', () => cb.query(this.input.value));
    this.el.addEventListener('keydown', (e) => {
      if (e.isComposing) return;
      if (e.key === 'Escape') this.close(true);
      else if (e.key === 'Enter' && e.target === this.input) cb.step(e.shiftKey ? -1 : 1);
      else return;
      e.preventDefault();
      e.stopPropagation();
    });
  }

  get isOpen(): boolean { return !this.el.hidden; }
  get query(): string { return this.input.value; }

  /** focus 为 false 时只显示，不抢焦点。 */
  open(query: string, focus: boolean): void {
    this.el.hidden = false;
    this.input.value = query;
    if (focus) { this.input.focus(); this.input.select(); }
  }

  close(toBody = false): void {
    if (this.el.hidden) return;
    this.el.hidden = true;
    this.input.value = '';
    this.cb.closed(toBody);
  }

  setState(s: FindState): void {
    this.count.textContent = s.query ? `${s.index + 1}/${s.total}` : '';
    this.el.classList.toggle('none', !!s.query && !s.total);
    for (const b of this.buttons) b.disabled = !s.total;
  }
}
