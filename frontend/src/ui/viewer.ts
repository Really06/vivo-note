// 看图：缩放、平移、切换、复制、另存。
import { api } from '../api';
import { h, iconButton } from './dom';
import { attempt, toast } from './toast';

export interface Picture { src: string; guid: string }
interface Size { w: number; h: number }
/** x、y 为图片中心相对窗口中心的偏移。 */
export interface View { scale: number; x: number; y: number }

const MAX_SCALE = 10;

export const fitScale = (img: Size, box: Size) => Math.min(1, box.w / img.w, box.h / img.h);

/** 以 (px, py) 为不动点缩放到 scale；坐标相对窗口中心。 */
export function zoomAt(v: View, scale: number, px: number, py: number): View {
  const k = scale / v.scale;
  return { scale, x: px - (px - v.x) * k, y: py - (py - v.y) * k };
}

/** 比窗口小的方向居中，大的方向不能拖出空白。 */
export function clampView(v: View, img: Size, box: Size): View {
  const lim = (n: number, size: number, room: number) => {
    const max = Math.max(0, (size * v.scale - room) / 2);
    return Math.max(-max, Math.min(max, n));
  };
  return { scale: v.scale, x: lim(v.x, img.w, box.w), y: lim(v.y, img.h, box.h) };
}

let current: HTMLElement | null = null;
export const viewerOpen = () => current !== null;

export function openViewer(pictures: Picture[], index: number): void {
  if (current || !pictures[index]) return;
  const previous = document.activeElement as HTMLElement | null;
  const app = document.getElementById('app');
  let view: View = { scale: 1, x: 0, y: 0 };
  let fitted = true;
  let drag: { x: number; y: number; view: View } | null = null;

  const img = h('img', { class: 'viewer-img', attrs: { alt: '图片', draggable: 'false' } });
  const count = h('span', { class: 'viewer-count' });
  const copyBtn = iconButton('copy', '复制图片 (Ctrl+C)', () => void copy());
  const saveBtn = iconButton('save', '另存为… (Ctrl+S)', () => void save());
  const stage = h('div', { class: 'viewer-stage' }, img);
  const el = h('div', { class: 'viewer', attrs: { role: 'dialog', 'aria-modal': 'true', 'aria-label': '查看图片', tabindex: '-1' } },
    stage, count, h('div', { class: 'viewer-tools' }, copyBtn, saveBtn, iconButton('close', '关闭 (Esc)', () => close())));

  const size = (): Size => ({ w: img.naturalWidth || 1, h: img.naturalHeight || 1 });
  const box = (): Size => ({ w: stage.clientWidth || innerWidth, h: stage.clientHeight || innerHeight });
  const set = (v: View) => {
    view = clampView(v, size(), box());
    img.style.transform = `translate(-50%, -50%) translate(${view.x}px, ${view.y}px) scale(${view.scale})`;
  };
  const fit = () => { fitted = true; set({ scale: fitScale(size(), box()), x: 0, y: 0 }); };
  const point = (e: MouseEvent): [number, number] => {
    const r = stage.getBoundingClientRect();
    return [e.clientX - r.left - r.width / 2, e.clientY - r.top - r.height / 2];
  };

  const show = (i: number) => {
    if (i < 0 || i >= pictures.length) return;
    index = i;
    count.textContent = pictures.length > 1 ? `${i + 1} / ${pictures.length}` : '';
    copyBtn.disabled = true;
    saveBtn.disabled = !pictures[i].guid;
    img.style.visibility = 'hidden'; // 换图后按新尺寸摆好再显示
    img.src = pictures[i].src;
  };
  img.addEventListener('load', () => { fit(); img.style.visibility = ''; copyBtn.disabled = false; });
  img.addEventListener('error', () => { count.textContent = '图片无法显示'; });

  const copy = async () => {
    if (copyBtn.disabled) return;
    if (await attempt('复制图片', async () => {
      const c = h('canvas');
      c.width = img.naturalWidth;
      c.height = img.naturalHeight;
      c.getContext('2d')!.drawImage(img, 0, 0);
      const png = new Promise<Blob>((ok, no) => c.toBlob((b) => (b ? ok(b) : no(new Error('图片过大'))), 'image/png'));
      await navigator.clipboard.write([new ClipboardItem({ 'image/png': png })]);
    })) toast('图片已复制');
  };
  const save = async () => {
    const { guid } = pictures[index];
    let saved = false;
    if (guid && await attempt('另存图片', async () => { saved = await api.saveImage(guid); }) && saved) toast('图片已保存');
  };

  stage.addEventListener('wheel', (e) => {
    e.preventDefault();
    const min = Math.min(fitScale(size(), box()), 0.2);
    const scale = Math.max(min, Math.min(MAX_SCALE, view.scale * Math.exp(-e.deltaY * (e.deltaMode ? 0.05 : 0.0015))));
    fitted = false;
    set(zoomAt(view, scale, ...point(e)));
  }, { passive: false });
  stage.addEventListener('dblclick', (e) => {
    if (view.scale === fitScale(size(), box())) { fitted = false; set(zoomAt(view, 1, ...point(e))); } else fit();
  });
  stage.addEventListener('pointerdown', (e) => {
    if (e.button !== 0) return;
    drag = { x: e.clientX, y: e.clientY, view };
    stage.setPointerCapture?.(e.pointerId);
    stage.classList.add('dragging');
  });
  stage.addEventListener('pointermove', (e) => {
    if (drag) set({ scale: view.scale, x: drag.view.x + e.clientX - drag.x, y: drag.view.y + e.clientY - drag.y });
  });
  const endDrag = () => { drag = null; stage.classList.remove('dragging'); };
  stage.addEventListener('pointerup', endDrag);
  stage.addEventListener('pointercancel', endDrag);

  const onResize = () => { if (fitted) fit(); else set(view); };
  // 挂在 document 的捕获阶段：焦点不在图层里时按键也有效，且不会落到后面的界面
  const onKey = (e: KeyboardEvent) => {
    if (e.key === 'Tab' || e.key === 'Enter' || e.key === ' ') return;
    e.stopImmediatePropagation();
    if (e.key === 'Escape') close();
    else if (e.key === 'ArrowLeft') show(index - 1);
    else if (e.key === 'ArrowRight') show(index + 1);
    else if (e.ctrlKey && e.key.toLowerCase() === 'c') void copy();
    else if (e.ctrlKey && e.key.toLowerCase() === 's') void save();
    else if (!e.ctrlKey) return;
    e.preventDefault();
  };
  const close = () => {
    window.removeEventListener('resize', onResize);
    document.removeEventListener('keydown', onKey, true);
    el.remove();
    current = null;
    if (app) app.inert = false;
    previous?.focus({ preventScroll: true });
  };

  current = el;
  window.addEventListener('resize', onResize);
  document.addEventListener('keydown', onKey, true);
  if (app) app.inert = true;
  document.body.append(el);
  el.focus();
  show(index);
}
