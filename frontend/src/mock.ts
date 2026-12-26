// 浏览器开发用的假后端，内容全部虚构，生产构建不包含。
// 地址参数：?mock=todos（大量待办）| login | relogin | offline | firstsync | empty
// 控制台：mock.state({...})、mock.remoteEdit(guid?)、mock.failSave(true)、mock.failOn('笔记 guid', …)
import type { TodoGroup, TodoQuery, Backend, Draft, EventMap, NoteDetail, NoteItem, NoteQuery, Notebook, Settings, State, AgentCall, AgentConfig, AgentConfirm, AgentStatus } from './api';
import { findAll } from './search';

const DAY = 86_400_000;
const p = (...lines: string[]) => lines.map((s) => `<p>${s}</p>`).join('');
const todo = (...items: [string, boolean][]) =>
  `<vnote-todo>${items.map(([s, done]) => `<todo-item done="${done}">${s}</todo-item>`).join('')}</vnote-todo>`;
const image = (guid: string) => `<vnote-image guid="${guid}" filename="${guid}.png"></vnote-image>`;

const books: Omit<Notebook, 'count'>[] = [
  { guid: 'nb-life', name: '生活', parentGuid: '-1', color: 'yellow', sort: 1 },
  { guid: 'nb-food', name: '菜谱', parentGuid: 'nb-life', color: 'orange', sort: 1 },
  { guid: 'nb-trip', name: '旅行计划', parentGuid: 'nb-life', color: 'blue', sort: 2 },
  { guid: 'nb-work', name: '工作', parentGuid: '-1', color: 'green', sort: 2 },
  { guid: 'nb-long', name: '一个名字特别特别长用来测试截断效果的笔记本', parentGuid: '-1', color: '', sort: 3 },
];

type Seed = Partial<NoteDetail> & { days: number };
const seeds: Seed[] = [
  { days: 0.1, title: '周末采购清单', notebookGuid: 'nb-life', stickTop: true, bgColor: '103', content: p('记得带购物袋') + todo(['牛奶两盒', true], ['全麦面包', false], ['番茄和鸡蛋', false], ['洗衣液', true]) },
  { days: 3, title: '常用格式示例', stickTop: true, content: '<p htype="h1"><strong><span style="font-size: 24px;">一级标题</span></strong></p><p htype="h2"><strong><span style="font-size: 20px;">二级标题</span></strong></p><p>普通文字，<strong>加粗</strong>、<em>斜体</em>、<span style="text-decoration: underline;">下划线</span>、<span vcolor="red">红色</span>、<vnote-mark vcolor="yellow" type="1">高亮</vnote-mark>。</p><ul><li>无序一</li><li>无序二</li></ul><ol style="list-style-type: decimal;"><li>有序一</li><li>有序二</li></ol><vnote-divider vcolor="black" type="line" size="1"></vnote-divider><p style="text-align: center;">居中的一行</p><p indent="1">缩进的一行</p>' },
  { days: 0.5, title: '湖边散步', notebookGuid: 'nb-trip', thumb: 'img-lake', content: p('傍晚风很舒服，水面有光。') + image('img-lake') + p('下次早点来。') },
  { days: 1, title: '', content: p('没有标题的笔记，第一行会作为标题显示', '第二行显示为摘要', '第三行') },
  { days: 2, title: '番茄炖牛腩', notebookGuid: 'nb-food', bgColor: '104', thumb: 'img-stew', content: p('牛腩 500 克，番茄四个，洋葱半个。', '牛腩冷水下锅焯水，番茄炒出汁后一起炖一个半小时。') + image('img-stew') },
  { days: 4, title: '读书摘记：虚构的群岛', bgColor: '105', content: p('岛与岛之间靠潮汐通信。', '每一次退潮都是一封信。') },
  { days: 5, title: '项目周会要点', notebookGuid: 'nb-work', content: p('一、确认下周排期', '二、测试环境搬迁', '三、文档补齐') + todo(['发会议纪要', false], ['更新排期表', false]) },
  { days: 6, title: '私密记录', encrypted: true, content: '' },
  { days: 7, title: '长文：假想城市漫步指南', notebookGuid: 'nb-trip', content: Array.from({ length: 120 }, (_, i) => p(`第 ${i + 1} 站。沿着旧电车轨道向前走，会看到一排低矮的砖房，门口种着薄荷。店主会问你从哪里来，你可以随便编一个地名，他总会点头说去过。`)).join('') },
  { days: 8, title: '画板草图', type: 100, content: p('（手写笔记）') },
  { days: 9, title: '正文还在下载', contentReady: false, content: '' },
  { days: 10, title: '含未知内容', content: p('下面是暂不支持的内容') + '<vnote-table guid="t1" filename="表格"><table-tr><table-td>甲</table-td><table-td>乙</table-td></table-tr></vnote-table>' },
  { days: 11, title: '这是一个非常非常长的标题，用来检查列表里的单行截断和编辑区标题输入框的表现是否正常', bgColor: '102', content: p('标题很长。') },
  { days: 12, title: '<b>尖括号</b> & 引号 "测试"', content: p('&lt;script&gt; 应原样显示为文字，链接 <a href="https://example.com/">示例网站</a>') },
  { days: 13, title: '', content: '' },
  { days: 14, title: '阳台植物', bgColor: '13', content: p('薄荷两天一浇，绿萝一周一次。') },
  ...Array.from({ length: 13 }, (_, i): Seed => ({
    days: 20 + i * 45, title: i % 3 ? `旧笔记 ${i + 1}` : '', notebookGuid: ['0', 'nb-work', 'nb-life', 'nb-long'][i % 4],
    content: p(`虚构的旧内容第 ${i + 1} 条，记录一些无关紧要的小事。`, '后面还有一行。'),
  })),
  { days: 30, title: '不要的草稿', trashed: true, content: p('放在最近删除里的笔记。') },
  { days: 33, title: '', trashed: true, content: p('另一条被删除的笔记') },
];

function picture(guid: string): string {
  const hue = [...guid].reduce((n, c) => n + c.charCodeAt(0) * 7, 0) % 360;
  return `data:image/svg+xml,${encodeURIComponent(`<svg xmlns="http://www.w3.org/2000/svg" width="640" height="400"><rect width="640" height="400" fill="hsl(${hue} 55% 75%)"/><circle cx="470" cy="120" r="50" fill="#fff8"/><path d="M0 400V290L180 150l150 130 90-70 220 190z" fill="hsl(${hue} 40% 50%)"/></svg>`)}`;
}

const plain = (html: string) =>
  (new DOMParser().parseFromString(html.replace(/<\/(p|li|todo-item)>/g, '\n$&'), 'text/html').body.textContent ?? '').trim();
const todosOf = (html: string) => [...new DOMParser().parseFromString(html, 'text/html').querySelectorAll('todo-item')]
  .map((el, index) => ({ index, text: (el.textContent ?? '').trim(), done: el.getAttribute('done') === 'true' }));
const digest = (html: string) => plain(html).slice(0, 120);
/** 与 internal/store 的 Snippet 相同。 */
const snippet = (html: string, query: string) => {
  const s = plain(html), at = findAll(s, query)[0] ?? -1;
  return at + query.length <= 40 ? '' : s.slice(Math.max(0, at - 10)).slice(0, 60).replace(/\s+/g, ' ').trim();
};

export function createMock(): Backend {
  const mode = new URLSearchParams(location.search).get('mock');
  const now = Date.now();
  const notes = new Map<string, NoteDetail>();
  (mode === 'empty' ? [] : seeds).forEach(({ days, ...s }, i) => {
    const guid = `note-${i + 1}`;
    const content = s.content ?? '';
    notes.set(guid, {
      guid, title: '', notebookGuid: '0', createTime: now - (days + 5) * DAY, updateTime: now - days * DAY, stickTop: false, bgColor: '101',
      type: 1, encrypted: false, trashed: false, pending: false, thumb: '', snippet: '', contentReady: true, resources: [], ...s, remoteRev: 0, content, digest: digest(content),
    });
  });

  if (mode === 'todos') {
    for (let i = 0; i < 22; i++) {
      const guid = `todo-${i}`, updateTime = now - (i + 1) * DAY;
      const content = todo(...Array.from({ length: i ? 75 : 1000 }, (_, k): [string, boolean] => [`第 ${k + 1} 项，虚构的待办事项${k % 9 ? '' : '，这一条特别长，用来检查换行：先整理材料，再核对清单，最后把结果发给大家确认一遍并归档保存'}`, k % 4 !== 0]));
      notes.set(guid, { guid, title: `清单 ${i + 1}`, notebookGuid: i % 2 ? 'nb-work' : '0', createTime: updateTime, updateTime, stickTop: false, bgColor: '101', type: 1, encrypted: false, trashed: false, pending: false, thumb: '', snippet: '', contentReady: true, resources: [], remoteRev: 0, content, digest: digest(content) });
    }
  }

  let state: State = {
    loggedIn: mode !== 'login', needLogin: mode === 'relogin', syncing: mode === 'firstsync', online: mode !== 'offline',
    pending: mode === 'offline' ? 2 : 0, lastSync: mode === 'login' || mode === 'firstsync' ? 0 : now - 60_000, error: '',
    ...(mode === 'firstsync' ? { firstSync: { done: 37, total: 264 } } : {}),
  };
  let settings: Settings = { autostart: false, startHidden: true, closeAction: 'tray', lightAfterMinutes: 5, hotkey: 'Ctrl+Alt+N', theme: 'system', zoom: 100, rememberWindow: true, keymap: { template: 'vivo', overrides: {} } };
  let agentStatus: AgentStatus = { config: { enabled: mode === 'mcp', level: 'basic', scope: 'only', notebooks: ['0'] }, running: true, clients: [{ name: 'claude-code', since: now }], grants: 2, error: '' };
  const agentCalls: AgentCall[] = ([['search_notes', '', '搜索笔记，找到 3 条', 'ok'], ['edit_note', '周末采购清单', '修改文字', 'ok'], ['organize_note', '湖边散步', '移入最近删除', 'denied'], ['append_to_note', '项目周会要点', '末尾追加', 'error']] as const)
    .map(([tool, title, summary, result], i) => ({ id: String(i), time: now - i * 600_000, client: 'claude-code', tool, title, summary, result, message: result === 'error' ? '笔记已变化，未执行' : '', undoable: result === 'ok' && !!title, undone: false }));
  let confirms: AgentConfirm[] = [];
  const pictures = new Map<string, string>();
  const listeners: { [K in keyof EventMap]: ((d: EventMap[K]) => void)[] } = { state: [], 'prepare-close': [], 'open-settings': [], 'login-info': [], 'agent-status': [], 'agent-confirm': [], 'agent-call': [], 'agent-flush': [], export: [], 'notes-changed': [] };
  const changed = (...guids: string[]) => setTimeout(() => listeners['notes-changed'].forEach((f) => f({ guids })), 20);
  const setState = (patch: Partial<State>) => { state = { ...state, ...patch }; listeners.state.forEach((f) => f(state)); };
  let failSave = false;
  let failOn: string[] = []; // 对这些笔记的移动、置顶、删除、恢复会失败

  const item = (n: NoteDetail): NoteItem => {
    const { content: _c, contentReady: _r, resources: _s, ...rest } = n;
    return rest;
  };
  const must = (guid: string) => {
    const n = notes.get(guid);
    if (!n) throw new Error('笔记不存在');
    return n;
  };
  const patch = (guid: string, v: Partial<NoteDetail>) => { if (failOn.includes(guid)) throw new Error('模拟操作失败'); Object.assign(must(guid), v, { pending: true }); changed(guid); };
  /** 编辑器之外的修改：版本号加一，编辑器里的旧内容再保存时会成为冲突副本。 */
  const edited = (guid: string, content: string) =>
    patch(guid, { content, digest: digest(content), remoteRev: must(guid).remoteRev + 1, updateTime: Date.now() });
  const live = () => [...notes.values()].filter((n) => !n.trashed);

  const methods: Record<string, (...args: never[]) => unknown> = {
    GetState: () => state,
    Login: () => { setTimeout(() => setState({ loggedIn: true, needLogin: false, lastSync: Date.now() }), 500); },
    Logout: () => setState({ loggedIn: false }),
    SyncNow: () => {
      setState({ syncing: true });
      setTimeout(() => {
        notes.forEach((n) => { n.pending = false; });
        setState({ syncing: false, online: true, pending: 0, lastSync: Date.now() });
        changed();
      }, 1200);
    },
    ListNotebooks: () => ({
      all: live().length, unfiled: live().filter((n) => n.notebookGuid === '0').length, trash: notes.size - live().length,
      todos: live().reduce((sum, n) => sum + todosOf(n.content).filter((t) => t.text && !t.done).length, 0),
      books: books.map((b) => ({ ...b, count: live().filter((n) => n.notebookGuid === b.guid).length })),
    }),
    ListTodos: ({ filter, notebookGuid, query }: TodoQuery): TodoGroup[] => {
      const q = query.toLowerCase();
      return live().filter((n) => !n.encrypted && n.contentReady && (!notebookGuid || n.notebookGuid === notebookGuid))
        .sort((a, b) => Number(b.stickTop) - Number(a.stickTop) || b.updateTime - a.updateTime)
        .map((n) => {
          const all = todosOf(n.content).filter((t) => t.text), done = all.filter((t) => t.done).length;
          return {
            note: item(n), notebook: books.find((b) => b.guid === n.notebookGuid)?.name ?? '未分类', open: all.length - done, done, editable: n.type === 1,
            items: all.filter((t) => (filter === 'all' || t.done === (filter === 'done')) && (n.title.toLowerCase().includes(q) || t.text.toLowerCase().includes(q))),
          };
        }).filter((g) => g.items.length);
    },
    SetTodoDone: (guid: string, index: number, text: string, done: boolean) => {
      const t = todosOf(must(guid).content)[index];
      if (t?.text !== text) throw new Error('笔记已变化，请刷新后再试');
      let i = 0;
      edited(guid, must(guid).content.replace(/<todo-item done="\w+">/g, (tag) => (i++ === index ? `<todo-item done="${done}">` : tag)));
    },
    AddTodo: (guid: string, text: string) => {
      const { content } = must(guid), at = content.lastIndexOf('</vnote-todo>');
      const html = `<todo-item done="false">${text.replace(/&/g, '&amp;').replace(/</g, '&lt;')}</todo-item>`;
      edited(guid, content.slice(0, at) + html + content.slice(at));
    },
    ListNotes: (q: NoteQuery) => {
      const key = q.sort === 'create' ? 'createTime' : 'updateTime';
      const text = q.query?.toLowerCase();
      return [...notes.values()]
        .filter((n) => (q.scope === 'trash') === n.trashed
          && (q.scope !== 'unfiled' || n.notebookGuid === '0') && (q.scope !== 'book' || n.notebookGuid === q.notebookGuid)
          && (!text || `${n.title}\n${plain(n.content)}`.toLowerCase().includes(text)))
        .sort((a, b) => Number(b.stickTop) - Number(a.stickTop) || b[key] - a[key])
        .map((n) => ({ ...item(n), snippet: n.encrypted ? '' : snippet(n.content, text ?? '') }));
    },
    GetNote: (guid: string) => structuredClone(must(guid)),
    SaveNote: (d: Draft) => {
      if (failSave) throw new Error('模拟保存失败');
      const n = must(d.guid);
      if (d.remoteRev !== n.remoteRev) {
        const guid = crypto.randomUUID();
        notes.set(guid, { ...n, guid, remoteRev: 0, title: `${d.title ?? n.title}（电脑冲突副本）`, content: d.content ?? n.content, updateTime: Date.now() });
        changed(guid);
        return { note: item(n), conflictGuid: guid };
      }
      const title = d.title ?? n.title;
      const content = d.content ?? n.content;
      if (title !== n.title || content !== n.content) patch(d.guid, { title, content, digest: digest(content), updateTime: Date.now() });
      return { note: item(n), conflictGuid: '' };
    },
    CreateNote: (notebookGuid: string) => {
      const t = Date.now();
      const n: NoteDetail = {
        guid: crypto.randomUUID(), title: '', digest: '', notebookGuid, createTime: t, updateTime: t, stickTop: false, bgColor: '101', type: 1,
        encrypted: false, trashed: false, pending: true, thumb: '', snippet: '', remoteRev: 0, content: '', contentReady: true, resources: [],
      };
      notes.set(n.guid, n);
      changed(n.guid);
      return structuredClone(n);
    },
    TrashNote: (guid: string) => patch(guid, { trashed: true }),
    RestoreNote: (guid: string) => patch(guid, { trashed: false }),
    MoveNote: (guid: string, notebookGuid: string) => patch(guid, { notebookGuid }),
    SetStickTop: (guid: string, on: boolean) => patch(guid, { stickTop: on }),
    CreateNotebook: (name: string, parentGuid: string) => {
      if (books.some((b) => b.name === name && b.parentGuid === (parentGuid || '-1'))) throw new Error('已有同名笔记本');
      const b = { guid: crypto.randomUUID(), name, parentGuid: parentGuid || '-1', color: 'yellow', sort: books.length + 1 };
      books.push(b);
      changed();
      return { ...b, count: 0 };
    },
    RenameNotebook: (guid: string, name: string) => { books.find((b) => b.guid === guid)!.name = name; changed(); },
    DeleteNotebook: (guid: string) => {
      const book = books.find((b) => b.guid === guid)!;
      const gone = new Set([guid]);
      for (let n = 0; n !== gone.size;) { n = gone.size; books.forEach((b) => { if (gone.has(b.parentGuid)) gone.add(b.guid); }); }
      notes.forEach((n) => { if (gone.has(n.notebookGuid)) n.notebookGuid = book.parentGuid === '-1' ? '0' : book.parentGuid; });
      books.splice(0, books.length, ...books.filter((b) => !gone.has(b.guid)));
      changed();
    },
    'Shell.GetViewState': () => ({ guid: '', scroll: 0 }),
    'Shell.UIReady': () => {},
    'Shell.GetSettings': () => settings,
    'Shell.SaveSettings': (v: Settings) => {
      if (v.hotkey === 'Ctrl+Alt+X') throw new Error('快捷键 Ctrl+Alt+X 无法使用，可能已被其他程序占用');
      return settings = v;
    },
    'Shell.GetAppInfo': () => ({ version: '0.0.0-dev', dataDir: 'C:\\示例\\VivoNote', dbBytes: 3_100_000, cacheBytes: 82_000_000, lastCrash: mode === 'expiring' ? { time: now - 7_200_000, crashed: false, version: '0.0.0' } : null }),
    'Shell.GetLogin': () => (mode === 'expiring' ? { loggedAt: now - 12 * DAY, expires: now + 2 * DAY, soon: true } : { loggedAt: now - DAY, expires: now + 13 * DAY, soon: false }),
    'Shell.Relogin': () => {},
    'Shell.OpenLog': () => {},
    'Shell.OpenDataDir': () => {},
    'Shell.CreateShortcut': () => {},
    'Shell.ClearImageCache': () => 80_000_000,
    'Shell.ExportNotes': () => 'C:\\示例',
    'Shell.SaveImage': () => true,
    'Panel.GetStatus': () => agentStatus,
    'Panel.SaveConfig': (config: AgentConfig) => agentStatus = { ...agentStatus, config, running: config.enabled },
    'Panel.ClearGrants': () => { agentStatus = { ...agentStatus, grants: 0 }; },
    'Panel.ListCalls': (offset: number, limit: number) => ({ items: agentCalls.slice(offset, offset + limit), total: agentCalls.length }),
    'Panel.UndoCall': (id: string) => { agentCalls.find((c) => c.id === id)!.undone = true; },
    'Panel.ClearCalls': () => { agentCalls.length = 0; },
    'Panel.PendingConfirms': () => confirms,
    'Panel.AnswerConfirm': (id: string) => { confirms = confirms.filter((c) => c.id !== id); },
    'Panel.ClientConfigs': () => ['Claude Code', 'Codex', 'Antigravity', 'T3 Code'].map((name) => ({ name, hint: `${name} 的接入说明`, text: 'claude mcp add --scope user vivonote -- "C:\\示例\\VivoNote.exe" mcp' })),
    'Panel.FlushDone': () => {},
    AddTable: () => { const guid = crypto.randomUUID(); return { guid, name: `TABLE_20261225_12000000_guid(${guid})` }; },
    SetBgColor: (guid: string, bgColor: string) => patch(guid, { bgColor }),
    ListHistory: () => [1, 26, 80].map((h, i) => ({ guid: `h${i}`, time: now - h * 3_600_000, source: i ? '手机' : '电脑' })),
    GetHistory: (guid: string, v: string) => ({ title: must(guid).title, content: `<p><span style="font-size: 16px;">版本 ${v} 的内容</span></p>` }),
    'Shell.ExportNote': () => true,
    'Shell.ExportPDF': () => true,
    AddImage: (noteGuid: string, name: string, mime: string, data: string) => {
      const guid = crypto.randomUUID();
      pictures.set(guid, `data:${mime};base64,${data}`);
      patch(noteGuid, { thumb: guid });
      return { guid, name };
    },
  };

  Object.assign(window, {
    mock: {
      state: setState,
      confirm: () => {
        confirms = [{ id: 'c1', client: 'claude-code', action: 'edit', noteGuid: 'note-1', title: '周末采购清单', deadline: Date.now() + 120_000, detail: [{ label: '标题', before: '周末采购清单', after: '周末采购清单（已核对）' }, { label: '文字', before: '记得带购物袋', after: '记得带购物袋和保温袋' }] }];
        listeners['agent-confirm'].forEach((f) => f(null));
      },
      failSave: (on: boolean) => { failSave = on; },
      failOn: (...guids: string[]) => { failOn = guids; },
      remoteEdit: (guid = 'note-1') => {
        const n = must(guid);
        patch(guid, { remoteRev: n.remoteRev + 1, content: `${n.content}<p>手机端追加的一行</p>`, updateTime: Date.now() });
      },
    },
  });

  return {
    call: async (method, args) => {
      await new Promise((r) => setTimeout(r, 25));
      const fn = methods[method];
      if (!fn) throw new Error(`mock 未实现 ${method}`);
      return fn(...args as never[]);
    },
    on: (event, fn) => { listeners[event].push(fn); },
    resUrl: (guid) => pictures.get(guid) ?? picture(guid),
    openURL: (url) => { window.open(url, '_blank', 'noopener'); },
  };
}
