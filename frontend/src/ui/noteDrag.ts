// 把笔记拖到笔记本栏。用指针事件而不是 HTML5 拖放：与拖入图片互不干扰，编辑器也不会收到。
import type { NoteItem } from '../api';
import { h } from './dom';
import { headline } from './format';

interface Options {
  /** 从某行开始拖动时，实际拖动哪些笔记；空数组表示不能拖。 */
  items(row: HTMLElement): NoteItem[];
  /** 能放到该位置则返回 true。target 为笔记本 guid、'unfiled' 或 'trash'。 */
  accepts(items: NoteItem[], target: string): boolean;
  drop(items: NoteItem[], target: string): void;
}

const THRESHOLD = 6;
const EDGE = 28;

/** 拖动松开后浏览器可能补发 click，不能当作打开笔记。 */
function swallowClick(): void {
  const eat = (e: Event) => { e.stopPropagation(); e.preventDefault(); };
  window.addEventListener('click', eat, true);
  setTimeout(() => window.removeEventListener('click', eat, true));
}

export function enableNoteDrag(list: HTMLElement, sidebar: HTMLElement, o: Options): void {
  list.addEventListener('pointerdown', (down) => {
    const row = (down.target as Element).closest<HTMLElement>('.note-item');
    if (!row || down.button !== 0 || down.pointerType === 'touch' || down.ctrlKey || down.shiftKey) return;
    let items: NoteItem[] = [];
    let ghost: HTMLElement | null = null;
    let over: HTMLElement | null = null;
    let at = { x: down.clientX, y: down.clientY };
    let scroll: ReturnType<typeof setInterval> | undefined;

    const hover = () => {
      const place = document.elementFromPoint(at.x, at.y)?.closest('.place-row, .place') ?? null;
      const el = place && sidebar.contains(place) ? (place.matches('.place') ? place as HTMLElement : place.querySelector<HTMLElement>('.place')) : null;
      const next = el && o.accepts(items, el.dataset.id!) ? el : null;
      if (next !== over) over?.classList.remove('drop-target');
      over = next;
      over?.classList.add('drop-target');
      document.body.classList.toggle('no-drop', !over);
    };
    const begin = () => {
      items = o.items(row);
      if (!items.length) { stop(); return; }
      ghost = h('div', { class: 'drag-ghost' }, items.length > 1 ? `${items.length} 条笔记` : headline(items[0]).title);
      document.body.append(ghost);
      document.body.classList.add('dragging-notes');
      // 笔记本多到需要滚动时，停在上下边缘自动滚
      scroll = setInterval(() => {
        const places = sidebar.querySelector('.places');
        const r = places?.getBoundingClientRect();
        if (!places || !r || at.x < r.left || at.x > r.right) return;
        const d = at.y < r.top + EDGE ? -8 : at.y > r.bottom - EDGE && at.y < r.bottom ? 8 : 0;
        if (d) { places.scrollTop += d; hover(); }
      }, 16);
    };
    const move = (e: PointerEvent) => {
      if (e.pointerId !== down.pointerId) return;
      if (!e.buttons) { stop(); return; } // 在窗口外松开了
      at = { x: e.clientX, y: e.clientY };
      if (!ghost) {
        if (Math.hypot(at.x - down.clientX, at.y - down.clientY) < THRESHOLD) return;
        begin();
        if (!ghost) return;
      }
      ghost!.style.transform = `translate(${at.x + 12}px, ${at.y + 10}px)`;
      hover();
    };
    const up = (e: PointerEvent) => {
      if (e.pointerId !== down.pointerId) return;
      const dragged = !!ghost;
      if (dragged) { at = { x: e.clientX, y: e.clientY }; hover(); }
      const target = over?.dataset.id;
      stop();
      if (!dragged) return;
      swallowClick();
      if (target) o.drop(items, target);
    };
    const key = (e: KeyboardEvent) => {
      if (!ghost || e.key !== 'Escape') return;
      e.preventDefault();
      e.stopImmediatePropagation();
      stop();
      window.addEventListener('pointerup', swallowClick, { once: true });
    };
    const stop = () => {
      clearInterval(scroll);
      ghost?.remove();
      ghost = null;
      over?.classList.remove('drop-target');
      over = null;
      document.body.classList.remove('dragging-notes', 'no-drop');
      window.removeEventListener('pointermove', move);
      window.removeEventListener('pointerup', up);
      window.removeEventListener('pointercancel', stop);
      window.removeEventListener('blur', stop);
      window.removeEventListener('keydown', key, true);
    };
    window.addEventListener('pointermove', move);
    window.addEventListener('pointerup', up);
    window.addEventListener('pointercancel', stop);
    window.addEventListener('blur', stop);
    window.addEventListener('keydown', key, true);
  });
}
