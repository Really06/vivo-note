import { h } from './dom';

const ROWS = 8, COLS = 8;

/** 选择表格大小：移动鼠标或用方向键选定范围，点击或回车确定。更大的表格插入后再加行列。 */
export function pickTable(anchor: HTMLElement, done: (rows: number, cols: number) => void): void {
  let r = 3, c = 3;
  const label = h('div', { class: 'table-size', attrs: { 'aria-live': 'polite' } });
  const cells = Array.from({ length: ROWS * COLS }, () => h('span'));
  const grid = h('div', { class: 'table-grid', attrs: { tabindex: '0', role: 'application', 'aria-label': '选择表格大小，方向键调整，回车确定' } }, ...cells);
  const el = h('div', { class: 'menu table-pick' }, grid, label);
  const draw = () => {
    cells.forEach((x, i) => x.classList.toggle('on', Math.floor(i / COLS) < r && i % COLS < c));
    label.textContent = `${r} 行 × ${c} 列`;
  };
  const close = () => { el.remove(); document.removeEventListener('pointerdown', outside, true); window.removeEventListener('resize', close); };
  const outside = (e: Event) => { if (!el.contains(e.target as Node)) close(); };
  const finish = () => { close(); done(r, c); };
  grid.addEventListener('pointermove', (e) => {
    const i = cells.indexOf(e.target as HTMLElement);
    if (i < 0) return;
    [r, c] = [Math.floor(i / COLS) + 1, (i % COLS) + 1];
    draw();
  });
  grid.addEventListener('click', finish);
  grid.addEventListener('keydown', (e) => {
    if (e.key === 'ArrowDown') r = Math.min(ROWS, r + 1);
    else if (e.key === 'ArrowUp') r = Math.max(1, r - 1);
    else if (e.key === 'ArrowRight') c = Math.min(COLS, c + 1);
    else if (e.key === 'ArrowLeft') c = Math.max(1, c - 1);
    else if (e.key === 'Enter' || e.key === ' ') finish();
    else if (e.key === 'Escape' || e.key === 'Tab') close();
    else return;
    e.preventDefault();
    e.stopPropagation();
    draw();
  });
  draw();
  document.body.append(el);
  const at = anchor.offsetWidth ? anchor : anchor.closest<HTMLElement>('.toolbar')!; // 按钮可能收在「更多」里
  const box = at.getBoundingClientRect();
  el.style.left = `${Math.max(8, Math.min(box.left, innerWidth - el.offsetWidth - 8))}px`;
  el.style.top = `${Math.min(box.bottom + 4, innerHeight - el.offsetHeight - 8)}px`;
  document.addEventListener('pointerdown', outside, true);
  window.addEventListener('resize', close);
  grid.focus();
}
