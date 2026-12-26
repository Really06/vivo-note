// 待办视图联调：只操作自己新建的测试笔记，结束后移入回收站。用法同 e2e_write.mjs。
import { VivoNoteClient } from '../lib/client.mjs';
const phone = new VivoNoteClient({ token: process.env.VIVO_TOKEN, openId: process.env.VIVO_OPENID });
const S = ms => new Promise(r => setTimeout(r, ms));
const t = (await (await fetch('http://127.0.0.1:9334/json')).json()).find(x => x.type === 'page' && !/passport/.test(x.url));
const ws = new WebSocket(t.webSocketDebuggerUrl); await new Promise(r => ws.onopen = r);
let id = 0; const wait = {}; ws.onmessage = m => { const d = JSON.parse(m.data); wait[d.id]?.(d); };
const cdp = (method, params = {}) => new Promise(r => { wait[++id] = r; ws.send(JSON.stringify({ id, method, params })); });
const dom = async e => { const r = await cdp('Runtime.evaluate', { expression: `(async()=>{const S=ms=>new Promise(r=>setTimeout(r,ms)),q=s=>document.querySelector(s),qa=s=>[...document.querySelectorAll(s)];${e}})()`, awaitPromise: true, returnByValue: true, userGesture: true }); if (r.result.exceptionDetails) throw new Error(r.result.exceptionDetails.exception.description); return r.result.result.value; };
let bad = 0; const ok = (n, c, x = '') => { if (!c) bad++; console.log(c ? '通过' : '失败', n, c ? '' : x); };
const until = async (f, ms = 40000) => { for (const e = Date.now() + ms; Date.now() < e; await S(500)) { try { if (await f()) return true; } catch {} } return false; };
const sync = () => dom(`q('[title="立即同步"]').click()`);

const TITLE = '桌面版测试-待办', sp = s => `<span style="font-size: 16px;">${s}</span>`, li = (s, d) => `<todo-item style="text-align: left;" done="${d}">${sp(s)}</todo-item>`;
const body = `<p style="text-align: left;">${sp('开头 &amp; 说明')}</p><vnote-todo>${li('甲', false)}${li('重复', false)}${li('重复', false)}${li('已完成项', true)}</vnote-todo><p style="text-align: left;">${sp('结尾')}</p>`;
const g = await phone.createNote({ title: TITLE, content: body });
try {
  if (await dom(`return q('.todos').hidden`)) await dom(`document.dispatchEvent(new KeyboardEvent('keydown',{key:'D',code:'KeyD',ctrlKey:true,shiftKey:true,bubbles:true}))`);
  await S(500); await sync();
  const sec = `q('.todo-group[data-guid="${g}"]')`, rows = () => dom(`return [...${sec}.querySelectorAll('.todo-row')].map(r=>[r.querySelector('.todo-text').textContent,r.querySelector('.todo-check').getAttribute('aria-checked')])`);
  const total = () => dom(`return parseInt(q('.todo-total').textContent)`);
  ok('手机新建的待办自动出现', await until(() => dom(`return !!${sec}`)));
  console.log('  初始', JSON.stringify(await rows())); const n0 = await total();

  // 勾第二个“重复”：重名时必须改对那一项
  await dom(`[...${sec}.querySelectorAll('.todo-row')][2].querySelector('.todo-check').click()`);
  ok('未完成数减一', await total() === n0 - 1, `${n0} → ${await total()}`);
  ok('云端只改了这一项', await until(async () => (await phone.getContent(g)) === body.replace(li('重复', false) + li('重复', false), li('重复', false) + li('重复', true))), await phone.getContent(g));

  // 添加
  await dom(`${sec}.querySelector('.todo-add').click();await S(100);const i=${sec}.querySelector('.todo-form input');i.value='新加 <b>&的一项';i.dispatchEvent(new Event('input',{bubbles:true}));i.dispatchEvent(new KeyboardEvent('keydown',{key:'Enter',bubbles:true,cancelable:true}))`);
  ok('云端有新待办且已转义', await until(async () => /新加 &lt;b(>|&gt;)&amp;的一项/.test(await phone.getContent(g))), await phone.getContent(g));
  const c = await phone.getContent(g); ok('其余内容不变', c.startsWith(body.slice(0, 90)) && c.includes(sp('结尾')) && (c.match(/<todo-item/g) ?? []).length === 5, c);
  const d = (await phone.getNote(g)); ok('标题未变', d.title === TITLE, d.title);

  // 手机上取消勾选 → 视图跟着变
  await phone.updateNote(g, { content: c.replace(li('甲', false), li('甲', true)) }); await sync();
  ok('手机勾选后视图更新', await until(async () => { const r = (await rows()).find(x => x[0] === '甲'); return !r || r[1] === 'true'; }), JSON.stringify(await rows()));
  ok('没有产生冲突副本', (await phone.listNotes({ pageNum: 1 })).notes.filter(n => n.title.includes(TITLE)).length === 1);

  // 打开笔记并定位
  await dom(`[...${sec}.querySelectorAll('.todo-row')].at(-1).querySelector('.todo-go').click()`); await S(1200);
  ok('打开到原笔记', await dom(`return q('.todos').hidden&&q('.title').value===${JSON.stringify(TITLE)}`), await dom(`return [q('.todos').hidden,q('.title').value]`));

  // 编辑器里还有没保存的字时，从视图勾选不能丢字
  await dom(`q('.vn-editor').focus();const r=document.createRange();r.selectNodeContents([...q('.vn-editor').querySelectorAll('p')].find(p=>p.textContent.includes('结尾')));r.collapse(false);const s=getSelection();s.removeAllRanges();s.addRange(r)`);
  await S(100); await cdp('Input.insertText', { text: '刚输入' });
  await dom(`document.dispatchEvent(new KeyboardEvent('keydown',{key:'D',code:'KeyD',ctrlKey:true,shiftKey:true,bubbles:true}));for(let i=0;i<20&&!${sec}?.querySelector('.todo-check');i++)await S(100);[...${sec}.querySelectorAll('.todo-row')].find(r=>r.querySelector('.todo-text').textContent==='重复'&&r.querySelector('.todo-check').getAttribute('aria-checked')==='false').querySelector('.todo-check').click()`);
  ok('未保存的字与勾选都在', await until(async () => { const x = await phone.getContent(g); return x.includes('结尾刚输入') && x.split(li('重复', true)).length === 3; }), await phone.getContent(g));
} finally {
  await phone.trashNotes([g]); await S(500); await sync(); await S(3000);
  console.log('已把测试笔记移入回收站；失败', bad); ws.close();
}
