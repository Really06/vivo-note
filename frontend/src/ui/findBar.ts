import type { FindState } from '../editor';
import { h, iconButton } from './dom';

interface Callbacks {
  query(q: string, matchCase: boolean): void;
  replace(text: string, all: boolean): void;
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
  private other = h('input', { attrs: { type: 'text', placeholder: '替换为', 'aria-label': '替换为', spellcheck: 'false' } });
  private caseBtn = h('button', { class: 'icon-btn case', attrs: { type: 'button', title: '区分大小写', 'aria-label': '区分大小写', 'aria-pressed': 'false' } }, 'Aa');
  private swap: HTMLElement;
  private swapBtns: HTMLButtonElement[];

  constructor(private cb: Callbacks) {
    this.buttons = [iconButton('up', '上一个 (Shift+Enter)', () => cb.step(-1)), iconButton('down', '下一个 (Enter)', () => cb.step(1))];
    this.swapBtns = [
      h('button', { class: 'dialog-btn', attrs: { type: 'button' }, on: { click: () => cb.replace(this.other.value, false) } }, '替换'),
      h('button', { class: 'dialog-btn', attrs: { type: 'button' }, on: { click: () => cb.replace(this.other.value, true) } }, '全部替换'),
    ];
    this.swap = h('div', { class: 'find-row', attrs: { hidden: '' } }, this.other, ...this.swapBtns);
    this.el = h('div', { class: 'find-bar', attrs: { role: 'search', hidden: '' } },
      h('div', { class: 'find-row' }, this.input, this.count, this.caseBtn, ...this.buttons, iconButton('close', '关闭 (Esc)', () => this.close(true))), this.swap);
    this.input.addEventListener('input', () => this.search());
    this.caseBtn.addEventListener('click', () => { this.caseBtn.setAttribute('aria-pressed', String(!this.matchCase)); this.search(); });
    this.el.addEventListener('keydown', (e) => {
      if (e.isComposing) return;
      if (e.key === 'Escape') this.close(true);
      else if (e.key === 'Enter' && e.target === this.input) cb.step(e.shiftKey ? -1 : 1);
      else if (e.key === 'Enter' && e.target === this.other) cb.replace(this.other.value, e.ctrlKey);
      else return;
      e.preventDefault();
      e.stopPropagation();
    });
  }

  private get matchCase(): boolean { return this.caseBtn.getAttribute('aria-pressed') === 'true'; }
  private search(): void { this.cb.query(this.input.value, this.matchCase); }

  /** 是否显示替换；只读笔记不显示。 */
  showReplace(on: boolean): void { this.swap.hidden = !on; }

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
    for (const b of [...this.buttons, ...this.swapBtns]) b.disabled = !s.total;
  }
}
