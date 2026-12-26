// 设置页「MCP」：总开关、权限等级、开放范围、接入配置、调用记录。
import { agent, api, on, UNFILED, type AgentCall, type AgentConfig, type AgentStatus, type ClientConfig, type Notebook } from '../api';
import { h } from './dom';
import { button, cards, group, row, toggle } from './form';
import { flattenBooks } from './sidebar';
import { attempt, toast } from './toast';

const LEVELS: { value: AgentConfig['level']; name: string; hint: string }[] = [
  { value: 'read', name: '只读', hint: '只能搜索、读取笔记和汇总待办，不能做任何修改。' },
  { value: 'basic', name: '基础操作', hint: '可直接新建、追加、添加和勾选待办；改文字、移动、删除时，每条笔记在窗口里各确认一次。' },
  { value: 'full', name: '完全访问', hint: '以上操作都不再询问。删除只会移入最近删除。' },
];
const SCOPES: { value: AgentConfig['scope']; name: string; hint: string }[] = [
  { value: 'all', name: '所有笔记本', hint: '包含当前和以后新建的笔记本。' },
  { value: 'only', name: '仅开放指定笔记本', hint: '只开放勾选的；以后新建的不会自动开放。' },
  { value: 'except', name: '不开放指定笔记本', hint: '除勾选的以外都开放，包含以后新建的。' },
];
const ABILITIES: [string, string, string, string][] = [
  ['搜索、读取笔记，汇总待办', 'ok', 'ok', 'ok'],
  ['新建、追加、添加和勾选待办', 'no', 'ok', 'ok'],
  ['改文字和标题', 'no', 'ask', 'ok'],
  ['移动到其他笔记本、置顶', 'no', 'ask', 'ok'],
  ['移入最近删除', 'no', 'ask', 'ok'],
  ['永久删除、加密笔记、账号凭证', 'no', 'no', 'no'],
];
const MARKS: Record<string, string> = { ok: '允许', ask: '每条确认一次', no: '禁止' };
const RESULTS: Record<AgentCall['result'], string> = { ok: '成功', denied: '已拒绝', timeout: '确认超时', error: '失败', unknown: '结果未知' };
const PAGE = 20;

export class McpPanel {
  private status: AgentStatus | null = null;
  private books: Notebook[] = [];
  private configs: ClientConfig[] = [];
  private client = 0;
  private calls: AgentCall[] = [];
  private total = 0;
  private visible = false;

  constructor(private redraw: () => void) {
    on('agent-status', (s) => { this.status = s; if (this.visible) this.redraw(); });
    on('agent-call', () => { if (this.visible && document.querySelector('.mcp-calls')) void this.loadCalls(Math.max(this.calls.length, PAGE)); });
  }

  render(): (Node | false)[] {
    const s = this.status;
    if (!s) return [h('p', { class: 'set-hint' }, '正在读取…')];
    const c = s.config;
    return [
      group('', row('允许外部 AI 工具访问笔记', '让 Claude Code 等工具通过 MCP 使用你的笔记。它们读取的内容会发送给对应的模型服务商',
        toggle(c.enabled, 'mcp-enabled', '允许外部 AI 工具访问笔记', () => void this.save({ enabled: !c.enabled }))),
        !!s.error && h('div', { class: 'set-row mcp-error' }, s.error),
        c.enabled && row('当前连接', '', h('span', { class: 'set-hint' }, s.clients.length ? s.clients.map((x) => x.name || '未知客户端').join('、') : '暂无'))),
      ...(c.enabled ? [
        this.level(c, s), this.scope(c), this.connect(),
      ] : []),
      (c.enabled || this.total > 0) && this.history(),
    ];
  }

  /** 每次进入本页时调用：笔记本、调用记录等可能已经变化。 */
  async load(): Promise<void> {
    this.visible = true;
    await attempt('读取 MCP 设置', async () => {
      const [status, books, configs, calls] = await Promise.all([agent.status(), api.listNotebooks(), agent.clientConfigs(), agent.calls(0, PAGE)]);
      this.status = status;
      this.books = books.books;
      this.configs = configs;
      this.calls = calls.items;
      this.total = calls.total;
    });
    this.redraw();
  }

  private async save(patch: Partial<AgentConfig>): Promise<void> {
    const before = this.status!;
    this.status = { ...before, config: { ...before.config, ...patch } };
    this.redraw();
    if (!await attempt('保存 MCP 设置', async () => { this.status = await agent.save(this.status!.config); })) this.status = before;
    this.redraw();
  }

  private level(c: AgentConfig, s: AgentStatus): HTMLElement {
    const col = LEVELS.findIndex((l) => l.value === c.level) + 1;
    const table = h('table', { class: 'mcp-table' },
      h('thead', {}, h('tr', {}, h('th', {}, '能力'), ...LEVELS.map((l, i) => h('th', { class: i + 1 === col ? 'on' : '' }, l.name)))),
      h('tbody', {}, ...ABILITIES.map(([name, ...marks]) => h('tr', {}, h('td', {}, name),
        ...marks.map((m, i) => h('td', { class: `${m}${i + 1 === col ? ' on' : ''}` }, MARKS[m]))))));
    return group('权限',
      h('div', { class: 'set-block' }, cards('权限等级', LEVELS, c.level, (level) => void this.save({ level }))),
      c.level === 'full' && h('div', { class: 'set-row mcp-warn' }, '完全访问会跳过所有确认。每次修改前仍会备份，可在下方调用记录里撤销。'),
      h('div', { class: 'set-block' }, table),
      c.level === 'basic' && row('已确认的操作', s.grants ? `本次运行中已允许 ${s.grants} 项，再次操作同一笔记时不再询问` : '还没有。允许后，在程序退出前对同一笔记的同类操作不再询问',
        s.grants ? button('清除', () => void attempt('清除已确认的操作', async () => { await agent.clearGrants(); this.status = await agent.status(); this.redraw(); }), '', 'mcp-grants') : null));
  }

  private scope(c: AgentConfig): HTMLElement {
    return group('开放范围',
      h('div', { class: 'set-block' }, cards('开放范围', SCOPES, c.scope, (scope) => void this.save({ scope, notebooks: scope === 'all' ? c.notebooks : [] }))),
      c.scope !== 'all' && this.picker(c));
  }

  private picker(c: AgentConfig): HTMLElement {
    const chosen = new Set(c.notebooks);
    const under = (guid: string): string[] => this.books.filter((b) => b.parentGuid === guid).flatMap((b) => [b.guid, ...under(b.guid)]);
    const set = (guids: string[], on: boolean) => {
      for (const g of guids) if (on) chosen.add(g); else chosen.delete(g);
      void this.save({ notebooks: [...chosen] });
    };
    const item = (guid: string, name: string, depth: number) => {
      const input = h('input', { attrs: { type: 'checkbox', 'data-key': `book-${guid}` } });
      input.checked = chosen.has(guid);
      input.addEventListener('change', () => set([guid], input.checked));
      const kids = under(guid);
      const all = kids.length > 0 && button(input.checked && kids.every((k) => chosen.has(k)) ? '取消含子笔记本' : '含子笔记本', () => {
        const every = chosen.has(guid) && kids.every((k) => chosen.has(k));
        set([guid, ...kids], !every);
      }, 'link', `kids-${guid}`);
      const el = h('div', { class: 'mcp-book' }, h('label', {}, input, h('span', {}, name)), all);
      el.style.paddingLeft = `${depth * 22}px`;
      return el;
    };
    const verb = c.scope === 'only' ? '开放' : '不开放';
    return h('div', { class: 'set-block' },
      h('p', { class: 'set-hint' }, chosen.size ? `已勾选 ${chosen.size} 个，这些笔记本${verb}。` : c.scope === 'only' ? '还没有勾选，外部工具看不到任何笔记。' : '还没有勾选，目前全部开放。'),
      c.scope === 'except' && h('p', { class: 'set-hint' }, '注意：删除一个不开放的笔记本时，里面的笔记会移到上级或“未分类”，可能因此变为开放'),
      h('div', { class: 'mcp-books' }, item(UNFILED, '未分类', 0), ...flattenBooks(this.books).map(({ book, depth }) => item(book.guid, book.name || '未命名笔记本', depth))));
  }

  private connect(): HTMLElement | false {
    const cfg = this.configs[this.client];
    if (!cfg) return false;
    return group('接入配置', h('div', { class: 'set-block' },
      h('div', { class: 'segment', attrs: { role: 'tablist' } }, ...this.configs.map((c, i) =>
        h('button', { attrs: { type: 'button', role: 'tab', 'aria-checked': String(i === this.client), 'aria-selected': String(i === this.client), 'data-key': `client-${i}` }, on: { click: () => { this.client = i; this.redraw(); } } }, c.name))),
      h('p', { class: 'set-hint' }, cfg.hint),
      h('pre', { class: 'mcp-code' }, cfg.text),
      button('复制', () => void attempt('复制', async () => { await navigator.clipboard.writeText(cfg.text); toast('已复制，粘贴到对应位置即可'); }), 'main', 'mcp-copy')));
  }

  private history(): HTMLElement {
    const list = this.calls.map((c) => {
      const when = new Date(c.time);
      const bad = c.result !== 'ok';
      return h('div', { class: 'set-row mcp-call' },
        h('div', { class: 'set-label' },
          h('span', {}, c.summary || c.tool, c.title && `「${c.title}」`),
          h('span', { class: 'set-hint' }, `${when.toLocaleString('zh-CN', { hour12: false })} · ${c.client || '未知客户端'}${bad && c.message ? ` · ${c.message}` : ''}`)),
        h('span', { class: `mcp-result ${c.result}` }, c.undone ? '已撤销' : RESULTS[c.result]),
        c.undoable && !c.undone ? button('撤销', () => void attempt('撤销', async () => { await agent.undo(c.id); toast('已恢复到修改之前'); await this.loadCalls(this.calls.length); }), '', `undo-${c.id}`) : null);
    });
    return group('调用记录', h('div', { class: 'mcp-calls' },
      ...(list.length ? list : [h('div', { class: 'set-row set-hint' }, '还没有调用')])),
      this.total > 0 && h('div', { class: 'set-row' }, h('span', { class: 'set-label set-hint' }, `共 ${this.total} 条，不记录笔记正文`),
        this.calls.length < this.total && button('更多', () => void this.loadCalls(this.calls.length + PAGE), '', 'calls-more'),
        button('清空记录', () => void attempt('清空记录', async () => { await agent.clearCalls(); await this.loadCalls(PAGE); }), '', 'calls-clear')));
  }

  private async loadCalls(n: number): Promise<void> {
    await attempt('读取调用记录', async () => {
      const r = await agent.calls(0, n);
      this.calls = r.items;
      this.total = r.total;
    });
    this.redraw();
  }
}
