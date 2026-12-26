// MCP 真机联调：以真实 stdio 子进程调用。只在自己新建的测试笔记本里写入。程序需以调试端口 9334 运行。
import { spawn } from 'node:child_process';
import { VivoNoteClient } from '../lib/client.mjs';
const S = ms => new Promise(r => setTimeout(r, ms)), ok = (n, c, x = '') => console.log(c ? '通过' : '失败', n, c ? '' : typeof x === 'string' ? x : JSON.stringify(x).slice(0, 400));
const EXE = process.argv[2] ?? 'build/VivoNote.exe';
const phone = new VivoNoteClient({ token: process.env.VIVO_TOKEN, openId: process.env.VIVO_OPENID });
class Page {
  static async open() { for (let i = 0; i < 40; i++) { try { const t = (await (await fetch('http://127.0.0.1:9334/json')).json()).find(x => x.type === 'page' && !/passport/.test(x.url)); if (t) { const p = new Page(); p.ws = new WebSocket(t.webSocketDebuggerUrl); await new Promise((r, j) => { p.ws.onopen = r; p.ws.onerror = j; }); p.id = 0; p.w = {}; p.ws.onmessage = m => { const d = JSON.parse(m.data); p.w[d.id]?.(d); }; return p; } } catch {} await S(500); } throw new Error('窗口没有打开'); }
  cdp(method, params = {}) { return new Promise(r => { this.w[++this.id] = r; this.ws.send(JSON.stringify({ id: this.id, method, params })); }); }
  async dom(e) { const r = await this.cdp('Runtime.evaluate', { expression: `(async()=>{const S=ms=>new Promise(r=>setTimeout(r,ms)),q=s=>document.querySelector(s),qa=s=>[...document.querySelectorAll(s)];${e}})()`, awaitPromise: true, returnByValue: true, userGesture: true }); if (r.result.exceptionDetails) throw new Error(r.result.exceptionDetails.exception.description); return r.result.result.value; }
}
class Mcp {
  constructor() { this.p = spawn(EXE, ['mcp'], { stdio: ['pipe', 'pipe', 'inherit'] }); this.id = 0; this.w = {}; this.bad = 0; let buf = ''; this.p.stdout.on('data', d => { buf += d; for (let i; (i = buf.indexOf('\n')) >= 0;) { const l = buf.slice(0, i); buf = buf.slice(i + 1); try { const m = JSON.parse(l); this.w[m.id]?.(m); } catch { this.bad++; } } }); }
  rpc(method, params) { return new Promise(r => { this.w[++this.id] = r; this.p.stdin.write(JSON.stringify({ jsonrpc: '2.0', id: this.id, method, params }) + '\n'); }); }
  async init() { const r = await this.rpc('initialize', { protocolVersion: '2025-06-18', capabilities: {}, clientInfo: { name: '联调脚本', version: '1' } }); this.p.stdin.write('{"jsonrpc":"2.0","method":"notifications/initialized"}\n'); return r.result; }
  async call(name, args = {}) { const r = await this.rpc('tools/call', { name: 'vnote_' + name, arguments: args }); return r.result?.isError ? { error: r.result.structuredContent ?? r.result.content?.[0]?.text } : r.result?.structuredContent ?? r; }
}
const code = r => r.error?.code ?? r.error?.error?.code ?? (typeof r.error === 'string' ? r.error : '');
let page = await Page.open(); const m = new Mcp(); const info = await m.init();
ok('初始化', !!info.instructions, info); const tools = (await m.rpc('tools/list', {})).result.tools; ok('10 个工具', tools.length === 10, tools.map(t => t.name));
const openMcp = () => page.dom(`if(q('.settings').hidden){q('[data-action=settings]').click();await S(400)}qa('.set-tab').find(b=>b.textContent==='MCP').click();await S(700)`);
const set = async key => { await page.dom(`q('[data-key=${JSON.stringify(key)}]').click();await S(600)`); };
await openMcp(); if (await page.dom(`return q('[data-key="mcp-enabled"]').getAttribute('aria-checked')`) === 'true') await set('mcp-enabled');
let r = await m.call('search_notes', { query: '' }); ok('关闭时拒绝', code(r) === 'DISABLED', r);

// 准备测试笔记本
const book = '桌面版测试MCP' + Date.now() % 10000;
await page.dom(`q('[title^="关闭设置"]').click();q('[title="新建笔记本"]').click();q('.dialog input').value=${JSON.stringify(book)};q('.dialog form').requestSubmit();for(let i=0;i<60&&q('.dialog');i++)await S(250)`);
const guid = (await phone.listNoteBooks()).find(b => b.nameNew === book)?.guid; ok('测试笔记本', !!guid);
await openMcp(); await set('mcp-enabled'); ok('默认只读、全部开放', await page.dom(`return q('[data-key="权限等级-read"]').getAttribute('aria-checked')+q('[data-key="开放范围-all"]').getAttribute('aria-checked')`) === 'truetrue');
r = await m.call('list_notebooks'); const totalAll = r.notebooks?.length; ok('全部开放可见所有笔记本', totalAll > 20, r.error ?? totalAll);
r = await m.call('search_notes', { query: '', limit: 1 }); ok('搜索总数', r.total > 200, r.error ?? r.total); const outside = r.notes?.[0]?.guid;
r = await m.call('list_todos', { limit: 1 }); ok('待办汇总', r.total > 100, r.error ?? r.total); console.log('  未完成待办', r.total);
r = await m.call('create_note', { title: 'x', content: 'y' }); ok('只读时不能写', code(r) === 'READ_ONLY', r);
await set('开放范围-only'); r = await m.call('search_notes', { query: '' }); ok('指定开放但未勾选：什么都看不到', r.total === 0, r);
await set(`book-${guid}`); r = await m.call('get_note', { guid: outside }); ok('范围外读不到', code(r) === 'NOT_FOUND', r);
await set('权限等级-basic'); r = await m.call('create_note', { title: 'MCP 测试', content: '出界', notebook_guid: '0' }); ok('不能建到范围外', !!r.error, r);
r = await m.call('create_note', { title: 'MCP 测试', content: '# 计划\n\n正文 **重点** 内容\n\n- [ ] 第一项\n- [x] 第二项\n', notebook_guid: guid }); ok('新建', !!r.guid, r); const note = r.guid; let rev = r.revision;
r = await m.call('append_to_note', { guid: note, content: '追加一行', revision: rev }); ok('追加', !!r.revision, r);
let stale = await m.call('append_to_note', { guid: note, content: '旧版本号', revision: rev }); ok('旧版本号冲突', code(stale) === 'CONFLICT', stale); rev = r.revision;
r = await m.call('add_todos', { guid: note, items: ['第三项'], revision: rev }); ok('加待办', !!r.revision, r); rev = r.revision;
r = await m.call('list_todos', { only_open: true }); const t = r.todos?.find(x => x.text === '第一项'); ok('只汇总范围内', r.total === 2 && !!t, r);
r = await m.call('set_todo_done', { todo_id: t.todo_id, text: '第一项', done: true, revision: rev }); ok('勾选', !!r.revision, r);
r = await m.call('get_note', { guid: note }); console.log(r.content ?? r.markdown ?? r); rev = r.revision;
await S(6000); const cloud = await phone.getContent(note); ok('已同步到云端', cloud.includes('第三项') && cloud.includes('追加一行'), cloud);

// 用户自己的笔记：需要确认。用手机端身份新建，视为已有笔记
const mine = await phone.createNote({ title: '桌面版测试-已有笔记', content: '<p style="text-align: left;"><span style="font-size: 16px;">原来的<strong>文字</strong>内容</span></p>', noteBookGuid: guid });
for (let i = 0; i < 20; i++) { await S(1500); r = await m.call('get_note', { guid: mine }); if (r.revision) break; } ok('手机新建的笔记可读', !!r.revision, r); rev = r.revision; const orig = await phone.getContent(mine);
const answer = async (allow, wait = 15000) => { for (let i = 0; i < wait / 300; i++) { const has = await page.dom(`return !!q('.confirm')`).catch(() => false); if (has) { const text = await page.dom(`return q('.confirm').innerText`); await S(900); await page.dom(`qa('.confirm .dialog-btn').find(b=>b.textContent===${JSON.stringify(allow ? '允许' : '拒绝')}).click();await S(300)`); return text; } await S(300); } return null; };
let job = m.call('edit_note', { guid: mine, revision: rev, replacements: [{ old: '文字内容', new: '改过的内容' }] }); let shown = await answer(false); r = await job; ok('拒绝则未执行', !!shown && code(r) === 'DENIED', [shown, r]);
job = m.call('edit_note', { guid: mine, revision: rev, replacements: [{ old: '文字内容', new: '改过的内容' }] }); shown = await answer(true); r = await job; ok('允许后修改', !!shown && !!r.revision, r); console.log('  确认框：', shown?.replace(/\n+/g, ' / ').slice(0, 160)); rev = r.revision;
r = await Promise.race([m.call('edit_note', { guid: mine, revision: rev, title: '桌面版测试-已有笔记（改）' }), S(8000).then(() => 'timeout')]); ok('同一笔记第二次改文字不再询问', !!r.revision, r); rev = r.revision;
job = m.call('organize_note', { guid: mine, revision: rev, action: 'pin' }); shown = await answer(true); r = await job; ok('换成移动/置顶仍要询问', !!shown && !r.error, [shown, r]);

// 撤销到最初，逐字节一致
await openMcp(); for (let i = 0; i < 3; i++) await page.dom(`await S(500);const b=qa('.mcp-call').find(x=>x.innerText.includes('已有笔记')&&[...x.querySelectorAll('button')].some(b=>b.textContent==='撤销'));if(b){[...b.querySelectorAll('button')].find(b=>b.textContent==='撤销').click();await S(900)}`);
await S(7000); const back = await phone.getNote(mine); ok('撤销后与原文逐字节一致', (await phone.getContent(mine)) === orig && back.title === '桌面版测试-已有笔记' && !back.stickTop, [await phone.getContent(mine), orig, back.title, back.stickTop]);

// 轻量模式下唤起窗口确认
r = await m.call('get_note', { guid: mine }); rev = r.revision; page.ws.close();
await new Promise(res => spawn('powershell', ['-NoProfile', '-c', '[void](Get-Process VivoNote | ? {$_.MainWindowHandle -ne 0}).CloseMainWindow()']).on('exit', res)); 
console.log('等待进入轻量模式'); let gone = false; for (let i = 0; i < 90 && !gone; i++) { await S(1000); gone = !(await fetch('http://127.0.0.1:9334/json').then(() => true, () => false)); } ok('窗口已销毁', gone);
job = m.call('organize_note', { guid: mine, revision: rev, action: 'trash' }); page = await Page.open(); shown = await answer(true, 30000); r = await job; ok('轻量模式下唤起窗口并确认删除', !!shown && !r.error, [shown, r]);
r = await m.call('get_note', { guid: mine }); ok('删除后不可读', code(r) === 'NOT_FOUND', r);
await openMcp(); await set('mcp-enabled'); r = await m.call('list_notebooks'); ok('关闭总开关立即失效', code(r) === 'DISABLED', r);
ok('stdout 没有杂质', m.bad === 0); console.log('测试笔记本', book, guid, '测试笔记', note); m.p.stdin.end(); await new Promise(res => { m.p.on('exit', c => { ok('子进程随客户端退出', c === 0, String(c)); res(); }); setTimeout(res, 5000); }); page.ws.close();
