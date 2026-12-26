// @vitest-environment jsdom
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { audioType, clock, parseSegment } from './audio';
import { createEditor } from './index';

const bytes = (s: string) => Uint8Array.from(s, (c) => c.charCodeAt(0));
const play = vi.fn(async function (this: HTMLMediaElement) { Object.defineProperty(this, 'paused', { value: false, configurable: true }); this.dispatchEvent(new Event('play')); });

beforeEach(() => {
  document.elementFromPoint = () => null; // jsdom 没有布局
  HTMLMediaElement.prototype.play = play as never;
  HTMLMediaElement.prototype.pause = function () { Object.defineProperty(this, 'paused', { value: true, configurable: true }); this.dispatchEvent(new Event('pause')); };
  Object.defineProperty(HTMLMediaElement.prototype, 'readyState', { value: 1, configurable: true });
  URL.createObjectURL = () => 'blob:x';
  URL.revokeObjectURL = vi.fn();
  CSS.escape ??= (s) => s.replace(/[^\w]/g, '\\$&');
});
afterEach(() => { document.body.innerHTML = ''; play.mockClear(); vi.unstubAllGlobals(); });

it('时间、格式识别、片段解析', () => {
  expect([clock(5), clock(65), clock(3671)]).toEqual(['0:05', '1:05', '1:01:11']);
  expect(audioType(bytes('RIFF....WAVE'))).toBe('audio/wav');
  expect(audioType(bytes('\0\0\0 ftypM4A '))).toBe('audio/mp4');
  expect(audioType(bytes('#!AMR\n......'))).toBe('');
  expect(parseSegment('RECD_1_guid(x)_a,3,0,12,88')).toEqual({ filename: 'RECD_1_guid(x)_a', at: 88 });
  expect(parseSegment('坏数据')).toBeNull();
});

it('播放录音、点文字跳转、切换笔记时停止，正文不变', async () => {
  const el = document.body.appendChild(document.createElement('div'));
  const fetcher = vi.fn(async () => ({ ok: true, arrayBuffer: async () => bytes('RIFF....WAVE').buffer }));
  vi.stubGlobal('fetch', fetcher);
  const save = vi.fn(), onChange = vi.fn();
  const e = createEditor(el, { onChange, onState() {}, resUrl: (g) => `/res/${g}`, onPasteImage() {}, onOpenLink() {}, onSaveRes: save });
  const html = '<vnote-audio duration="59000" filename="RECD_1_guid(abc)_x" name="会议" index="1"></vnote-audio><p><vnote-rt rinfo="RECD_1_guid(abc)_x,3,0,2,42">片段</vnote-rt></p>';
  expect(e.load(html, { readOnly: true }).lossless).toBe(true);
  expect(el.querySelector('.vn-audio')!.textContent).toContain('会议0:00 / 0:59');
  el.querySelector<HTMLElement>('.vn-rt')!.click();
  await vi.waitFor(() => expect(play).toHaveBeenCalledTimes(1));
  expect(fetcher).toHaveBeenCalledWith('/res/abc');
  expect(el.querySelector('.vn-audio')!.textContent).toContain('0:42 / 0:59');
  expect(el.querySelector('.vn-audio')!.classList.contains('playing')).toBe(true);
  el.querySelector<HTMLElement>('.vn-audio-save')!.click();
  expect(save).toHaveBeenCalledWith('abc');
  e.load('<p>别的</p>', { readOnly: false });
  expect(URL.revokeObjectURL).toHaveBeenCalled();
  expect(onChange).not.toHaveBeenCalled();
  e.destroy();
});
