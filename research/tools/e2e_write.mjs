// 写入联调：只操作自己新建的测试笔记。需程序以调试端口 9334 运行，并用 devexport 提供凭证（扮演“手机端”）。
import { VivoNoteClient } from '../lib/client.mjs';
const phone = new VivoNoteClient({ token: process.env.VIVO_TOKEN, openId: process.env.VIVO_OPENID });
const S = ms => new Promise(r => setTimeout(r, ms));
const t = (await (await fetch('http://127.0.0.1:9334/json')).json()).find(x => x.type === 'page');
const ws = new WebSocket(t.webSocketDebuggerUrl); await new Promise(r => ws.onopen = r);
let id = 0; const wait = {}; ws.onmessage = m => { const d = JSON.parse(m.data); wait[d.id]?.(d); };
const cdp = (method, params = {}) => new Promise(r => { wait[++id] = r; ws.send(JSON.stringify({ id, method, params })); });
const js = async e => { const r = await cdp('Runtime.evaluate', { expression: `(async()=>{const call=(m,...a)=>import('/wails/runtime.js').then(r=>r.Call.ByName('vivonote/internal/service.Service.'+m,...a));${e}})()`, awaitPromise: true, returnByValue: true, userGesture: true }); if (r.result.exceptionDetails) throw new Error(r.result.exceptionDetails.exception.description); return r.result.result.value; };
const type = text => cdp('Input.insertText', { text });
const key = async (k, code, mod = 0) => { const p = { key: k, code: k, windowsVirtualKeyCode: code, modifiers: mod, ...(k === 'Enter' && { text: '\r' }) }; await cdp('Input.dispatchKeyEvent', { type: 'keyDown', ...p }); await cdp('Input.dispatchKeyEvent', { type: 'keyUp', ...p }); };
const ok = (name, cond, extra = '') => console.log(cond ? '通过' : '失败', name, cond ? '' : extra);
const until = async (f, ms = 25000) => { for (const e = Date.now() + ms; Date.now() < e; await S(500)) { try { if (await f()) return true; } catch {} } return false; };
const pushed = () => until(async () => (await js(`return (await call('GetState')).pending`)) === 0);
const curGuid = g => js(`const l=await call('ListNotes',{scope:'all',sort:'create',query:${JSON.stringify(g)}});return l.map(x=>[x.guid,x.title])`);
const before = await phone.usn(), n0 = (await js(`return (await call('ListNotebooks')).all`));

// 1 界面新建并输入
const TAG = '桌面版测试' + Date.now() % 100000;
await js(`document.querySelector('[title^="新建笔记"]').click()`); await S(800);
await type(TAG); await key('Enter', 13); await S(100);
await type('第一行正文'); await key('Enter', 13); await type('[] '); await S(100);
await type('待办一'); await key('Enter', 13); await type('待办二'); await S(300);
await js(`document.querySelectorAll('.vn-check')[1].dispatchEvent(new MouseEvent('mousedown',{bubbles:true,button:0}))`); await S(1500);
ok('推送完成', await pushed());
const [[guid]] = await curGuid(TAG);
let r = await phone.getNote(guid), c = await phone.getContent(guid);
ok('云端标题', r.title === TAG, r.title); console.log('云端正文', c); ok('待办状态', /done="false".*done="true"/.test(c));

// 2 手机改 → 电脑自动更新。js() 里会另外加载一份 Wails 运行时并抢走事件，先重载页面，等待期间只读 DOM
const dom = async e => (await cdp('Runtime.evaluate', { expression: e, returnByValue: true })).result.result.value;
await cdp('Page.reload'); await S(2500); await dom(`[...document.querySelectorAll('.note-item')].find(x=>x.innerText.includes(${JSON.stringify(TAG)})).click()`); await S(800);
await phone.updateNote(guid, { content: c + '<p style="text-align: left;"><span style="font-size: 16px;">手机追加</span></p>' });
ok('手机改动自动出现', await until(() => dom(`document.querySelector('.vn-editor').innerText.includes('手机追加')`), 40000));
ok('没有回写循环', await js(`return (await call('GetState')).pending`) === 0);

// 3 两边同时改 → 冲突副本
c = await phone.getContent(guid);
await js(`document.querySelector('.vn-editor').focus();const s=getSelection();s.selectAllChildren(document.querySelector('.vn-editor p'));s.collapseToEnd()`);
await phone.updateNote(guid, { content: c.replace('手机追加', '手机追加-手机版') });
await type('【电脑版】'); await S(1200); await js(`await call('SyncNow')`);
ok('产生冲突副本', await until(async () => (await curGuid('电脑冲突副本')).some(x => x[1].startsWith(TAG)), 40000)); await pushed();
c = await phone.getContent(guid); ok('原笔记保留手机版', c.includes('手机版') && !c.includes('电脑版'), c);
const copy = (await curGuid('电脑冲突副本')).find(x => x[1].startsWith(TAG))[0];
const cc = await phone.getContent(copy); ok('副本已上传且含电脑版', cc.includes('电脑版') && !cc.includes('手机版'), cc);
await S(1500); console.log('当前打开', await js(`return document.querySelector('.title').value`));

// 4 图片
const png = await js(`const k=document.createElement('canvas');k.width=320;k.height=200;const g=k.getContext('2d');g.fillStyle='#F7C800';g.fillRect(0,0,320,200);g.fillStyle='#333';g.font='40px sans-serif';g.fillText('桌面版图片',50,115);
 const b=await new Promise(r=>k.toBlob(r,'image/png'));const list=await call('ListNotes',{scope:'all',sort:'update',query:${JSON.stringify(TAG)}});
 const it=[...document.querySelectorAll('.note-item')].find(x=>x.innerText.includes(${JSON.stringify(TAG)})&&!x.innerText.includes('副本'));it.click();await new Promise(r=>setTimeout(r,800));
 const dt=new DataTransfer();dt.items.add(new File([b],'x.png',{type:'image/png'}));document.querySelector('.vn-editor').focus();document.querySelector('.vn-editor').dispatchEvent(new ClipboardEvent('paste',{clipboardData:dt,bubbles:true,cancelable:true}));return b.size`);
await S(2500); ok('图片推送完成', await pushed());
c = await phone.getContent(guid); const name = /<vnote-image filename="([^"]+)"/.exec(c)?.[1]; ok('正文含图片', !!name, c); console.log(name);
const chunkRes = []; for await (const k of phone.syncFrom(before)) chunkRes.push(...(k.resources ?? [])); const res = chunkRes.find(x => x.name === name);
ok('云端资源与正文对应', res && res.noteGuid === guid && res.deleted === 1, JSON.stringify(chunkRes.map(x => x.name)));

// 5 删除/恢复副本、最后只留一条供手机检查
await js(`await call('TrashNote','${copy}')`); ok('删除已推送', await until(async () => (await phone.getNote(copy).catch(() => ({ deleted: 0 })))?.deleted !== 1)); 
await js(`await call('RestoreNote','${copy}')`); ok('恢复已推送', await until(async () => (await phone.getNote(copy))?.deleted === 1));
await js(`await call('SetStickTop','${copy}',true)`); ok('置顶已推送', await until(async () => (await phone.getNote(copy))?.stickTop === 1));
await js(`await call('TrashNote','${copy}')`); await S(500); await pushed();
ok('笔记总数只多一条', (await js(`return (await call('ListNotebooks')).all`)) === n0 + 1);
// 6 其它笔记未被触碰
const touched = new Set(); for await (const k of phone.syncFrom(before)) for (const x of k.notes ?? []) touched.add(x.guid);
ok('没有改动其它笔记', [...touched].every(g => g === guid || g === copy), [...touched].length);
console.log('测试笔记', TAG, guid); ws.close();
