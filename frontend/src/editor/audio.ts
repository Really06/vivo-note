// 录音播放器。录音转文字笔记里的文字片段带时间点，点击可跳到录音对应位置，播放时高亮当前片段。
import { imageGuid } from './schema';

const SPEEDS = [1, 1.25, 1.5, 2, 0.75];
const players = new Map<string, Player>(); // 录音 filename → 播放器

interface Host { resUrl(guid: string, filename: string): string; onSaveRes?(guid: string): void; onError?(message: string): void }

const el = <K extends keyof HTMLElementTagNameMap>(tag: K, cls: string, text = ''): HTMLElementTagNameMap[K] => {
  const e = document.createElement(tag);
  e.className = cls;
  if (text) e.textContent = text;
  return e;
};
const button = (cls: string, title: string, run: () => void, text = '') => {
  const b = el('button', cls, text);
  b.type = 'button';
  b.title = title;
  b.setAttribute('aria-label', title);
  b.addEventListener('click', run);
  return b;
};

export const clock = (sec: number): string => {
  const s = Math.max(0, Math.floor(sec)), h = Math.floor(s / 3600);
  const mm = String(Math.floor(s / 60) % 60).padStart(h ? 2 : 1, '0'), ss = String(s % 60).padStart(2, '0');
  return h ? `${h}:${mm}:${ss}` : `${mm}:${ss}`;
};

/** 服务端给的类型浏览器不一定认识，按文件头判断。 */
export function audioType(head: Uint8Array): string {
  const s = String.fromCharCode(...head.slice(0, 12));
  if (s.startsWith('RIFF')) return 'audio/wav';
  if (s.slice(4, 8) === 'ftyp') return 'audio/mp4';
  if (s.startsWith('OggS')) return 'audio/ogg';
  if (s.startsWith('fLaC')) return 'audio/flac';
  if (s.startsWith('ID3') || (head[0] === 0xff && (head[1] & 0xe0) === 0xe0)) return 'audio/mpeg';
  return '';
}

export class Player {
  readonly dom = el('div', 'vn-audio');
  private audio = new Audio();
  private play = button('vn-audio-play', '播放', () => void this.toggle());
  private bar = el('input', 'vn-audio-bar');
  private time = el('span', 'vn-audio-time');
  private speed = button('vn-audio-speed', '播放速度', () => this.nextSpeed(), '1×');
  private total: number;
  private blob = '';
  private loading: Promise<boolean> | null = null;
  private dragging = false;
  private closed = false;

  constructor(node: Element, private filename: string, private host: Host) {
    this.total = Number(node.getAttribute('duration')) / 1000 || 0;
    const guid = imageGuid({ filename });
    this.bar.type = 'range';
    this.bar.min = '0';
    this.bar.max = String(this.total || 1);
    this.bar.step = '0.1';
    this.bar.value = '0';
    this.bar.setAttribute('aria-label', '播放进度');
    this.bar.addEventListener('input', () => { this.dragging = true; this.draw(Number(this.bar.value)); });
    this.bar.addEventListener('change', () => { this.dragging = false; void this.seek(Number(this.bar.value), !this.audio.paused); });
    const head = el('div', 'vn-audio-head');
    head.append(el('span', 'vn-audio-name', node.getAttribute('name') || '录音'), this.time, this.speed);
    if (host.onSaveRes && guid) head.append(button('vn-audio-save', '另存录音', () => host.onSaveRes!(guid), '另存'));
    const main = el('div', 'vn-audio-main');
    main.append(head, this.bar);
    this.dom.append(this.play, main);
    this.audio.preservesPitch = true;
    this.audio.addEventListener('timeupdate', () => { if (!this.dragging) this.draw(this.audio.currentTime); });
    this.audio.addEventListener('loadedmetadata', () => { if (Number.isFinite(this.audio.duration)) { this.total = this.audio.duration; this.bar.max = String(this.total); this.draw(this.audio.currentTime); } });
    for (const e of ['play', 'pause', 'ended']) this.audio.addEventListener(e, () => this.sync());
    players.set(filename, this);
    this.draw(0);
    this.sync();
  }

  private sync(): void {
    const on = !this.audio.paused && !this.audio.ended;
    this.dom.classList.toggle('playing', on);
    this.play.title = on ? '暂停' : '播放';
    this.play.setAttribute('aria-label', this.play.title);
    if (on) for (const p of players.values()) if (p !== this) p.audio.pause(); // 同时只播一段
    if (!on && this.audio.ended) mark('');
  }

  private draw(at: number): void {
    this.time.textContent = `${clock(at)} / ${clock(this.total)}`;
    if (!this.dragging) this.bar.value = String(at);
    this.bar.style.setProperty('--at', `${this.total ? Math.min(100, (at / this.total) * 100) : 0}%`);
    if (!this.audio.paused) mark(segmentAt(this.dom.closest('.vn-editor'), this.filename, at));
  }

  private load(): Promise<boolean> {
    if (this.blob) return Promise.resolve(true);
    return this.loading ??= (async () => {
      this.dom.classList.add('loading');
      try {
        const url = this.host.resUrl(imageGuid({ filename: this.filename }), this.filename);
        const r = url ? await fetch(url).catch(() => null) : null;
        if (!r?.ok) throw new Error('录音暂时无法下载，请确认已联网');
        const data = await r.arrayBuffer();
        const type = audioType(new Uint8Array(data, 0, Math.min(12, data.byteLength)));
        if (!type) throw new Error('不支持播放这种录音格式，可以另存后用其他程序打开');
        if (this.closed) return false;
        this.blob = URL.createObjectURL(new Blob([data], { type }));
        this.audio.src = this.blob;
        return true;
      } catch (e) {
        this.host.onError?.(e instanceof Error ? e.message : '录音无法播放');
        return false;
      } finally {
        this.loading = null;
        this.dom.classList.remove('loading');
      }
    })();
  }

  async toggle(): Promise<void> {
    if (!this.audio.paused) { this.audio.pause(); return; }
    if (await this.load()) await this.start();
  }

  private async start(): Promise<void> {
    try { await this.audio.play(); } catch (e) {
      if ((e as Error).name !== 'AbortError') this.host.onError?.('录音无法播放');
    }
  }

  async seek(sec: number, play = true): Promise<void> {
    if (!await this.load()) return;
    if (this.audio.readyState < 1) await new Promise((r) => this.audio.addEventListener('loadedmetadata', r, { once: true }));
    this.audio.currentTime = sec;
    this.draw(sec);
    if (play) await this.start();
  }

  private nextSpeed(): void {
    const i = SPEEDS.indexOf(this.audio.playbackRate);
    const v = SPEEDS[(i + 1) % SPEEDS.length];
    this.audio.playbackRate = this.audio.defaultPlaybackRate = v;
    this.speed.textContent = `${v}×`;
  }

  destroy(): void {
    this.closed = true;
    this.audio.pause();
    this.audio.removeAttribute('src');
    if (this.blob) URL.revokeObjectURL(this.blob);
    if (players.get(this.filename) === this) players.delete(this.filename);
    mark('');
  }
}

/** rinfo 形如「录音 filename,3,0,字数,起始秒」。 */
export function parseSegment(rinfo: string): { filename: string; at: number } | null {
  const parts = rinfo.split(',');
  const at = Number(parts.at(-1));
  return parts.length >= 5 && parts[0] && Number.isFinite(at) && at >= 0 ? { filename: parts.slice(0, -4).join(','), at } : null;
}

function segmentAt(root: Element | null, filename: string, at: number): string {
  let hit = '', best = -1;
  for (const e of root?.querySelectorAll<HTMLElement>('[data-rt]') ?? []) {
    const s = parseSegment(e.dataset.rt!);
    if (s && s.filename === filename && s.at <= at + 0.05 && s.at >= best) { hit = e.dataset.rt!; best = s.at; }
  }
  return hit;
}

// 高亮用单独的样式规则实现：直接改正文里的 class 会被编辑器当成内容变化
let rule: HTMLStyleElement | null = null;
function mark(rinfo: string): void {
  if (!rule) { if (!rinfo) return; rule = document.head.appendChild(document.createElement('style')); }
  const css = rinfo ? `.vn-editor [data-rt="${CSS.escape(rinfo)}"] { background: var(--vn-todo-hover); border-radius: 4px; }` : '';
  if (rule.textContent !== css) rule.textContent = css;
}

/** 点击文字片段：跳到录音对应位置并播放。返回是否处理。 */
export function playSegment(target: Element): boolean {
  const rt = target.closest<HTMLElement>('[data-rt]')?.dataset.rt;
  const s = rt && parseSegment(rt);
  const p = s && players.get(s.filename);
  if (!p) return false;
  void p.seek(s.at);
  return true;
}
