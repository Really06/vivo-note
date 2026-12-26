// 设置页：盖在主卡片上，左侧分类，右侧内容。改动立即生效，失败时恢复原值并提示。
import { api, on, type Settings, type State } from '../api';
import { keymapGroups } from './keysPanel';
import { DEFAULT_KEYMAP, lookup, type Keymap } from '../keys';
import { setTheme } from '../theme';
import { h, icon, iconButton, type IconName } from './dom';
import { button, group, row, size } from './form';
import { fullTime, leftText } from './format';
import { McpPanel } from './mcpPanel';
import './settings.css';
import { attempt, toast } from './toast';

interface Callbacks { login(): void; relogin(): void; logout(): void; closed(): void; keymap(m: Keymap): void }

const LIGHT: [string, number][] = [['立即', 0], ['1 分钟', 1], ['5 分钟', 5], ['15 分钟', 15], ['30 分钟', 30], ['从不', -1]];
const THEMES: [string, Settings['theme']][] = [['跟随系统', 'system'], ['浅色', 'light'], ['深色', 'dark']];
const CLOSE: [string, Settings['closeAction']][] = [['留在托盘', 'tray'], ['直接退出', 'exit']];
const ZOOMS = [80, 90, 100, 110, 125, 150, 175, 200];
// 固定按键，不能修改
const KEYS: [string, string][] = [
  ['缩进 / 取消缩进', 'Tab / Shift+Tab'], ['缩放界面', 'Ctrl+滚轮'], ['打开链接', 'Ctrl+单击'],
  ['删除选中的笔记（焦点在列表）', 'Delete'], ['切换笔记（焦点在列表）', '↑ / ↓'], ['多选笔记', 'Ctrl+单击 / Shift+单击'],
  ['快速输入待办 / 列表（行首）', '[] / - / 1. 加空格'],
];

export class SettingsPage {
  readonly el: HTMLElement;
  private nav = h('nav', { class: 'set-nav', attrs: { 'aria-label': '设置分类' } });
  private body = h('div', { class: 'set-body' });
  private value: Settings | null = null;
  private state: State | null = null;
  private tab = 0;
  private exportNote = h('span', { class: 'set-hint' });
  private exporting = false;
  private saving = 0;
  private mcp = new McpPanel(() => { if (this.isOpen && this.tabs[this.tab].name === 'MCP') this.redraw(); });
  private readonly tabs: { name: string; icon: IconName; render(): (Node | false)[] }[] = [
    { name: '通用', icon: 'gear', render: () => this.general() },
    { name: '外观', icon: 'palette', render: () => this.look() },
    { name: '快捷键', icon: 'keyboard', render: () => this.keys() },
    { name: '数据', icon: 'database', render: () => this.data() },
    { name: 'MCP', icon: 'plug', render: () => this.mcp.render() },
    { name: '账号', icon: 'user', render: () => this.account() },
    { name: '关于', icon: 'info', render: () => this.about() },
  ];

  constructor(private cb: Callbacks) {
    this.el = h('section', { class: 'settings', attrs: { 'aria-label': '设置', hidden: '' } },
      h('header', { class: 'set-head' }, h('h1', {}, '设置'), iconButton('close', '关闭设置 (Esc)', () => this.close())),
      h('div', { class: 'set-main' }, this.nav, this.body));
    this.el.addEventListener('keydown', (e) => {
      if (e.key !== 'Escape' || e.defaultPrevented) return;
      e.preventDefault();
      this.close();
    });
    on('export', ({ done, total }) => { if (this.exporting) this.exportNote.textContent = `正在导出 ${done}/${total}…`; });
  }

  get isOpen(): boolean { return !this.el.hidden; }

  async open(): Promise<void> {
    if (this.isOpen) return;
    if (!await attempt('读取设置', () => this.load())) return;
    this.el.hidden = false;
    this.enter();
    (this.nav.children[this.tab] as HTMLElement).focus();
  }

  /** 读取设置并应用主题和快捷键；启动时也会调用。 */
  async load(): Promise<void> {
    this.value = await api.getSettings();
    this.value.keymap = { ...DEFAULT_KEYMAP, ...this.value.keymap, overrides: this.value.keymap?.overrides ?? {} };
    setTheme(this.value.theme);
    this.cb.keymap(this.value.keymap);
  }

  /** 调整界面缩放：1 放大，-1 缩小，0 恢复 100%。 */
  async zoom(delta: 1 | -1 | 0): Promise<void> {
    if (!this.value) await this.load();
    const now = this.value!.zoom;
    const next = !delta ? 100 : delta > 0 ? ZOOMS.find((z) => z > now) : ZOOMS.findLast((z) => z < now);
    if (next && next !== now) await this.save({ zoom: next });
    toast(`界面缩放 ${this.value!.zoom}%`);
  }

  close(): void {
    if (!this.isOpen) return;
    this.el.hidden = true;
    this.cb.closed();
  }

  setState(s: State): void {
    const changed = this.state?.loggedIn !== s.loggedIn || this.state?.needLogin !== s.needLogin;
    this.state = s;
    if (changed && this.isOpen && this.tabs[this.tab].name === '账号') this.render();
  }

  /** 打开或切换分类。 */
  private enter(): void {
    this.render();
    if (this.tabs[this.tab].name === 'MCP') void this.mcp.load();
  }

  private render(): void {
    this.nav.replaceChildren(...this.tabs.map((t, i) => {
      const b = h('button', { class: i === this.tab ? 'set-tab active' : 'set-tab', attrs: { type: 'button' }, on: { click: () => { this.tab = i; this.enter(); (this.nav.children[i] as HTMLElement).focus(); } } },
        icon(t.icon), t.name);
      if (i === this.tab) b.setAttribute('aria-current', 'page');
      return b;
    }));
    this.body.replaceChildren(h('h2', {}, this.tabs[this.tab].name), ...this.tabs[this.tab].render().filter((x): x is Node => !!x));
    this.body.scrollTop = 0;
  }

  private async save(patch: Partial<Settings>): Promise<void> {
    const before = this.value!;
    const apply = (v: Settings) => {
      this.value = v;
      if (patch.theme) setTheme(v.theme);
      if (patch.keymap) this.cb.keymap(v.keymap);
      if (this.isOpen) this.redraw();
    };
    // 先更新界面再保存；期间又有新的改动时，以最后一次的结果为准
    const seq = ++this.saving;
    apply({ ...before, ...patch });
    let done = before;
    const ok = await attempt('保存设置', async () => { done = await api.saveSettings(this.value!); });
    if (seq === this.saving) apply(ok ? done : before);
  }

  /** 重画当前分类，保留焦点和滚动位置。 */
  private redraw(): void {
    const focus = (document.activeElement as HTMLElement | null)?.dataset.key;
    const top = this.body.scrollTop;
    this.render();
    this.body.scrollTop = top;
    if (focus) this.body.querySelector<HTMLElement>(`[data-key="${CSS.escape(focus)}"]`)?.focus({ preventScroll: true });
  }

  // —— 各分类 ——
  private general(): (Node | false)[] {
    const v = this.value!;
    return [
      group('启动',
        row('开机自动启动', '登录 Windows 后自动运行，保持笔记同步', this.toggle('autostart')),
        v.autostart && row('启动后留在托盘', '开机启动时不弹出窗口', this.toggle('startHidden'))),
      group('窗口',
        row('记住窗口大小和位置', '', this.toggle('rememberWindow')),
        row('关闭窗口时', v.closeAction === 'exit' ? '保存内容后完全退出，不再同步；外部 MCP 也无法使用' : '继续在后台同步，点托盘图标或按快捷键重新打开',
          this.segment('closeAction', CLOSE, v.closeAction, (x) => ({ closeAction: x }))),
        v.closeAction !== 'exit' && row('留在托盘多久后进入轻量模式', '进入后释放界面占用的内存，只保留托盘和后台同步；再次打开会回到原来的位置',
          this.select('lightAfterMinutes', LIGHT, v.lightAfterMinutes, (x) => ({ lightAfterMinutes: x })))),
      group('快捷方式', row('桌面快捷方式', '在桌面创建「原子笔记」图标', button('创建', () => void attempt('创建快捷方式', async () => {
        await api.createShortcut();
        toast('已在桌面创建快捷方式');
      })))),
    ];
  }

  private look(): Node[] {
    const v = this.value!;
    return [group('',
      row('主题', '', this.segment('theme', THEMES, v.theme, (x) => ({ theme: x }))),
      row('界面缩放', '文字和图标一起放大或缩小，不改变笔记本身的字号', this.select('zoom', ZOOMS.map((z) => [`${z}%`, z]), v.zoom, (x) => ({ zoom: x }))))];
  }

  private keys(): Node[] {
    const { hotkey } = this.value!;
    return [
      group('全局快捷键', row('显示或隐藏窗口', '在任何程序中都有效', this.recorder(hotkey),
        hotkey ? button('停用', () => void this.save({ hotkey: '' })) : null)),
      ...keymapGroups(this.value!.keymap, hotkey, (keymap) => void this.save({ keymap })),
      group('固定按键', ...KEYS.map(([name, keys]) => row(name, '', h('kbd', {}, keys)))),
    ];
  }

  private data(): Node[] {
    const path = h('span', { class: 'set-hint set-path' });
    const db = h('span', { class: 'set-hint' }, '…');
    const cache = h('span', { class: 'set-hint' }, '…');
    const refresh = () => attempt('读取占用空间', async () => {
      const i = await api.getAppInfo();
      path.textContent = i.dataDir;
      db.textContent = size(i.dbBytes);
      cache.textContent = size(i.cacheBytes);
    });
    void refresh();
    const run = button('导出…', () => void this.export(run), '', 'export');
    run.disabled = this.exporting;
    return [
      group('导出', row('导出全部笔记', '保存为 Markdown 文件，按笔记本分文件夹，图片一起导出。加密笔记无法导出', this.exportNote, run)),
      group('本地存储',
        row('笔记库', '所有笔记的本地副本，未加密', db),
        row('图片和附件缓存', '清理后，再次查看时会重新下载；还没上传的图片会保留', cache, button('清理', () => void attempt('清理缓存', async () => {
          toast(`已释放 ${size(await api.clearImageCache())}`);
          await refresh();
        }))),
        row('数据目录', path, button('打开', () => void attempt('打开目录', api.openDataDir)))),
    ];
  }

  private async export(run: HTMLButtonElement): Promise<void> {
    if (this.exporting) return;
    this.exporting = run.disabled = true;
    await attempt('导出', async () => {
      const dir = await api.exportNotes();
      if (dir) toast('导出完成，已打开所在文件夹');
    });
    this.exporting = false;
    this.exportNote.textContent = '';
    this.body.querySelector<HTMLButtonElement>('[data-key="export"]')?.removeAttribute('disabled');
  }

  private account(): Node[] {
    const s = this.state;
    const ok = !!s?.loggedIn && !s.needLogin;
    const until = h('span', { class: 'set-hint' }, '…');
    if (ok) {
      void api.getLogin().then((i) => {
        until.textContent = i.expires ? `${fullTime(i.expires)}（${leftText(i.expires - Date.now())}到期）。到期前三天会提醒` : '';
      }, () => {});
    }
    return [group('',
      row('vivo 账号', ok ? '已登录。登录凭证加密保存在本机' : '未登录，笔记暂不同步',
        ok ? button('退出登录', () => this.cb.logout(), 'danger') : button('登录', () => this.cb.login(), 'main')),
      ok && row('登录有效期', until, button('重新登录', () => this.cb.relogin())))];
  }

  private about(): Node[] {
    const ver = h('span', { class: 'set-hint' });
    const last = h('span', { class: 'set-hint' }, '记录启动、同步错误和崩溃，不含笔记内容');
    void api.getAppInfo().then((i) => {
      ver.textContent = i.version;
      const c = i.lastCrash;
      if (c) last.textContent = `上次没有正常退出（${fullTime(c.time)}）：${c.crashed ? '程序崩溃，点右侧查看记录' : '没有崩溃记录，可能是被结束进程、关机或断电'}`;
    }, () => {});
    return [group('', row('版本', '', ver),
      row('运行日志', last, button('打开', () => void attempt('打开日志', api.openLog))),
      row('说明', '非官方客户端，仅供个人使用。通过 vivo 办公套件网页版的接口同步，对方改版可能导致暂时无法同步，本地笔记不受影响'))];
  }

  // —— 控件 ——
  private toggle(key: 'autostart' | 'startHidden' | 'rememberWindow'): HTMLElement {
    const on = this.value![key];
    return h('button', { class: 'switch', attrs: { type: 'button', role: 'switch', 'aria-checked': String(on), 'data-key': key }, on: { click: () => void this.save({ [key]: !on }) } });
  }

  private select<T extends string | number>(key: string, items: [string, T][], current: T, patch: (v: T) => Partial<Settings>): HTMLElement {
    const el = h('select', { attrs: { 'data-key': key } }, ...items.map(([name, v], i) => {
      const o = h('option', { attrs: { value: String(i) } }, name);
      o.selected = v === current;
      return o;
    }));
    el.addEventListener('change', () => void this.save(patch(items[Number(el.value)][1])));
    return el;
  }

  private segment<T extends string>(key: string, items: [string, T][], current: T, patch: (v: T) => Partial<Settings>): HTMLElement {
    return h('div', { class: 'segment', attrs: { role: 'radiogroup' } }, ...items.map(([name, v]) =>
      h('button', { attrs: { type: 'button', role: 'radio', 'aria-checked': String(v === current), 'data-key': `${key}-${v}` }, on: { click: () => void this.save(patch(v)) } }, name)));
  }

  private recorder(current: string): HTMLElement {
    const b = h('button', { class: 'recorder', attrs: { type: 'button', 'data-key': 'hotkey', title: '点击后按下新的快捷键' } }, current || '未设置');
    let active = false;
    const stop = () => { active = false; b.classList.remove('active'); b.textContent = this.value!.hotkey || '未设置'; };
    b.addEventListener('click', () => { active = true; b.classList.add('active'); b.textContent = '请按下新的快捷键…'; });
    b.addEventListener('blur', stop);
    b.addEventListener('keydown', (e) => {
      if (!active || e.key === 'Tab') return;
      e.preventDefault();
      e.stopPropagation();
      if (e.key === 'Escape') { stop(); return; }
      const combo = accelerator(e);
      if (!combo) return;
      const used = lookup(this.value!.keymap).get(combo);
      if (used) { toast(`${combo} 已用于「${used.name}」，请换一个`); return; }
      stop();
      if (combo !== this.value!.hotkey) void this.save({ hotkey: combo });
    });
    return b;
  }
}

/** 按键事件 → 「Ctrl+Alt+N」；还没按完整（缺修饰键或主键）时返回空串。 */
export function accelerator(e: Pick<KeyboardEvent, 'code' | 'ctrlKey' | 'altKey' | 'shiftKey' | 'metaKey'>): string {
  const m = /^(?:Key([A-Z])|Digit(\d)|(F\d{1,2})|(Space))$/.exec(e.code);
  const key = m && (m[1] ?? m[2] ?? m[3] ?? m[4]);
  if (!key) return '';
  const mods = [e.ctrlKey && 'Ctrl', e.altKey && 'Alt', e.shiftKey && 'Shift', e.metaKey && 'Super'].filter(Boolean);
  // 单独的 Shift 或无修饰键会影响正常打字；功能键除外
  if (!e.ctrlKey && !e.altKey && !e.metaKey && !m![3]) return '';
  return [...mods, key].join('+');
}
