// 三栏宽度：拖动分隔条、方向键调整，双击恢复默认。窄窗口下不生效（见 extras.css）。
import { h } from './dom';

type Col = 'side' | 'list';
const LIMITS = { side: { min: 160, max: 320, init: 200 }, list: { min: 220, max: 460, init: 280 } };
const GAPS = 30; // 外框留白和笔记本栏右侧间距
export const EDITOR_MIN = 420;

const clamp = (n: number, min: number, max: number) => Math.round(Math.max(min, Math.min(max, n)));

/** 按窗口宽度收缩两栏，先让列表再让笔记本栏，保证编辑区宽度。side 为 0 表示未显示。 */
export function fitColumns(total: number, side: number, list: number): { side: number; list: number } {
  const room = total - GAPS - EDITOR_MIN;
  if (side) side = clamp(side, LIMITS.side.min, LIMITS.side.max);
  list = clamp(list, LIMITS.list.min, Math.max(LIMITS.list.min, Math.min(LIMITS.list.max, room - side)));
  if (side) side = clamp(side, LIMITS.side.min, Math.max(LIMITS.side.min, room - list));
  return { side, list };
}

export class Columns {
  readonly sideHandle = this.handle('side', '调整笔记本栏宽度');
  readonly listHandle = this.handle('list', '调整笔记列表宽度');
  private want = { side: load('side'), list: load('list') };
  private now = { side: LIMITS.side.init, list: LIMITS.list.init };

  constructor(private shell: () => HTMLElement, private sideOpen: () => boolean) {
    window.addEventListener('resize', () => this.layout());
  }

  layout(): void {
    const { side, list } = fitColumns(innerWidth, this.sideOpen() ? this.want.side : 0, this.want.list);
    this.now = { side: side || this.want.side, list };
    const { style } = this.shell();
    style.setProperty('--side-w', `${this.now.side}px`);
    style.setProperty('--list-w', `${list}px`);
    this.sideHandle.setAttribute('aria-valuenow', String(this.now.side));
    this.listHandle.setAttribute('aria-valuenow', String(list));
  }

  private set(col: Col, px: number, save = true): void {
    // 另一栏按眼下的宽度算，拖一栏时不挤动另一栏
    const other = col === 'side' ? this.now.list : this.sideOpen() ? this.now.side : 0;
    const { min, max } = LIMITS[col];
    this.want[col] = clamp(px, min, Math.max(min, Math.min(max, innerWidth - GAPS - EDITOR_MIN - other)));
    if (save) localStorage.setItem(`width-${col}`, String(this.want[col]));
    this.layout();
  }

  private handle(col: Col, label: string): HTMLElement {
    const { min, max, init } = LIMITS[col];
    const el = h('div', {
      class: `split split-${col}`,
      attrs: { role: 'separator', tabindex: '0', 'aria-orientation': 'vertical', 'aria-label': label, 'aria-valuemin': String(min), 'aria-valuemax': String(max), title: '拖动调整宽度，双击恢复默认' },
    });
    let start: { x: number; width: number } | null = null;
    el.addEventListener('pointerdown', (e) => {
      if (e.button !== 0) return;
      start = { x: e.clientX, width: this.now[col] };
      el.setPointerCapture?.(e.pointerId);
      el.classList.add('dragging');
    });
    el.addEventListener('pointermove', (e) => { if (start) this.set(col, start.width + e.clientX - start.x, false); });
    const end = () => {
      if (!start) return;
      const moved = this.now[col] !== start.width;
      start = null;
      el.classList.remove('dragging');
      if (moved) this.set(col, this.now[col]);
    };
    el.addEventListener('pointerup', end);
    el.addEventListener('pointercancel', end);
    el.addEventListener('dblclick', () => this.set(col, init));
    el.addEventListener('keydown', (e) => {
      if (e.key !== 'ArrowLeft' && e.key !== 'ArrowRight') return;
      e.preventDefault();
      this.set(col, this.now[col] + (e.key === 'ArrowLeft' ? -10 : 10));
    });
    return el;
  }
}

function load(col: Col): number {
  const { min, max, init } = LIMITS[col];
  const n = Number(localStorage.getItem(`width-${col}`));
  return n ? clamp(n, min, max) : init;
}
