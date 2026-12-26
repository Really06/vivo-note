import { shortcut } from '../keys';
import { h, icon, type IconName } from './dom';

export interface MenuItem {
  label: string;
  icon?: IconName;
  checked?: boolean;
  danger?: boolean;
  swatch?: string;   // 颜色方块
  indent?: number;
  hint?: string;     // 动作 id，右侧显示其快捷键
  run(): void;
}
type Anchor = HTMLElement | { x: number; y: number };

let closeCurrent: (() => void) | null = null;

/** 弹出菜单。anchor 为按钮（显示在其下方）或坐标。 */
export function openMenu(anchor: Anchor, items: (MenuItem | '-')[], opts: { label: string; grid?: boolean }): void {
  closeCurrent?.();
  const previous = document.activeElement as HTMLElement | null;
  const buttons: HTMLButtonElement[] = [];

  const close = (restore: boolean) => {
    if (closeCurrent !== dismiss) return;
    closeCurrent = null;
    document.removeEventListener('pointerdown', onOutside, true);
    window.removeEventListener('blur', dismiss);
    window.removeEventListener('resize', dismiss);
    if (anchor instanceof HTMLElement) anchor.setAttribute('aria-expanded', 'false');
    el.remove();
    if (restore) previous?.focus({ preventScroll: true });
  };
  const dismiss = () => close(false);
  const onOutside = (e: Event) => {
    if (el.contains(e.target as Node)) return;
    // 再次点击触发按钮时只关闭，不重新打开
    if (anchor instanceof HTMLElement && anchor.contains(e.target as Node)) {
      anchor.addEventListener('click', (c) => c.stopImmediatePropagation(), { capture: true, once: true });
    }
    close(false);
  };

  const el = h('div', { class: opts.grid ? 'menu menu-grid' : 'menu', attrs: { role: 'menu', 'aria-label': opts.label } });
  for (const item of items) {
    if (item === '-') { el.append(h('hr')); continue; }
    const b = h('button', {
      class: item.danger ? 'menu-item danger' : 'menu-item',
      attrs: { type: 'button', role: item.checked === undefined ? 'menuitem' : 'menuitemradio', tabindex: '-1', title: item.label },
      on: { click: () => { close(true); item.run(); } },
    });
    if (item.checked !== undefined) b.setAttribute('aria-checked', String(item.checked));
    if (item.indent) b.style.paddingLeft = `${10 + item.indent * 14}px`;
    if (opts.grid) {
      b.setAttribute('aria-label', item.label);
      const s = h('span', { class: item.swatch ? 'swatch' : 'swatch none' });
      if (item.swatch) s.style.background = item.swatch;
      b.append(s);
    } else {
      if (item.icon) b.append(icon(item.icon));
      b.append(h('span', { class: 'menu-label' }, item.label));
      const key = item.hint && shortcut(item.hint);
      if (key) b.append(h('span', { class: 'menu-key' }, key));
      if (item.checked) b.append(icon('check'));
    }
    buttons.push(b);
    el.append(b);
  }

  el.addEventListener('keydown', (e) => {
    const i = buttons.indexOf(document.activeElement as HTMLButtonElement);
    const go = (n: number) => buttons[(n + buttons.length) % buttons.length]?.focus();
    if (e.key === 'ArrowDown' || e.key === 'ArrowRight') go(i + 1);
    else if (e.key === 'ArrowUp' || e.key === 'ArrowLeft') go(i < 0 ? -1 : i - 1);
    else if (e.key === 'Home') go(0);
    else if (e.key === 'End') go(-1);
    else if (e.key === 'Escape' || e.key === 'Tab') close(true);
    else return;
    e.preventDefault();
    e.stopPropagation();
  });
  el.addEventListener('contextmenu', (e) => e.preventDefault());

  document.body.append(el);
  let x: number, y: number;
  if (anchor instanceof HTMLElement) {
    const r = anchor.getBoundingClientRect();
    [x, y] = [r.left, r.bottom + 4];
    anchor.setAttribute('aria-expanded', 'true');
  } else {
    ({ x, y } = anchor);
  }
  el.style.left = `${Math.max(8, Math.min(x, innerWidth - el.offsetWidth - 8))}px`;
  el.style.top = `${Math.max(8, Math.min(y, innerHeight - el.offsetHeight - 8))}px`;

  closeCurrent = dismiss;
  document.addEventListener('pointerdown', onOutside, true);
  window.addEventListener('blur', dismiss);
  window.addEventListener('resize', dismiss);
  (buttons.find((b) => b.getAttribute('aria-checked') === 'true') ?? buttons[0])?.focus({ preventScroll: true });
}
