// 设置页共用的小部件。
import { h } from './dom';

export const size = (n: number) => (n < 1024 * 1024 ? `${Math.max(n / 1024, 0).toFixed(0)} KB` : `${(n / 1024 / 1024).toFixed(1)} MB`);

export const group = (title: string, ...rows: (Node | false)[]) =>
  h('section', { class: 'set-group' }, title && h('h3', {}, title), h('div', { class: 'set-card' }, ...rows));

export function row(name: string, hint: string | Node, ...controls: (Node | null)[]): HTMLElement {
  return h('div', { class: 'set-row' },
    h('div', { class: 'set-label' }, h('span', {}, name), typeof hint === 'string' ? hint && h('span', { class: 'set-hint' }, hint) : hint),
    ...controls);
}

export const button = (label: string, run: () => void, kind = '', key = '') =>
  h('button', { class: `dialog-btn ${kind}`, attrs: { type: 'button', ...(key && { 'data-key': key }) }, on: { click: run } }, label);

/** 开关。 */
export const toggle = (on: boolean, key: string, label: string, run: () => void): HTMLButtonElement =>
  h('button', { class: 'switch', attrs: { type: 'button', role: 'switch', 'aria-checked': String(on), 'aria-label': label, 'data-key': key }, on: { click: run } });

/** 带说明的单选卡片。 */
export function cards<T extends string>(label: string, items: { value: T; name: string; hint: string }[], current: T, run: (v: T) => void, columns = 3): HTMLElement {
  return h('div', { class: columns === 2 ? 'cards two' : 'cards', attrs: { role: 'radiogroup', 'aria-label': label } }, ...items.map(({ value, name, hint }) =>
    h('button', { class: 'choice', attrs: { type: 'button', role: 'radio', 'aria-checked': String(value === current), 'data-key': `${label}-${value}` }, on: { click: () => { if (value !== current) run(value); } } },
      h('span', { class: 'choice-dot' }), h('span', {}, h('strong', {}, name), h('span', { class: 'set-hint' }, hint)))));
}
