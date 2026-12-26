// 笔记本与回收站联调：只操作自己新建的测试笔记本和测试笔记。用法同 e2e_write.mjs。
import { VivoNoteClient } from '../lib/client.mjs';
const phone = new VivoNoteClient({ token: process.env.VIVO_TOKEN, openId: process.env.VIVO_OPENID });
const S = ms => new Promise(r => setTimeout(r, ms));
const t = (await (await fetch('http://127.0.0.1:9334/json')).json()).find(x => x.type === 'page');
const ws = new WebSocket(t.webSocketDebuggerUrl); await new Promise(r => ws.onopen = r);
let id = 0; const wait = {}; ws.onmessage = m => { const d = JSON.parse(m.data); wait[d.id]?.(d); };
const cdp = (method, params = {}) => new Promise(r => { wait[++id] = r; ws.send(JSON.stringify({ id, method, params })); });
const dom = async e => { const r = await cdp('Runtime.evaluate', { expression: `(async()=>{const S=ms=>new Promise(r=>setTimeout(r,ms));${e}})()`, awaitPromise: true, returnByValue: true, userGesture: true }); if (r.result.exceptionDetails) throw new Error(r.result.exceptionDetails.exception.description); return r.result.result.value; };
const ok = (n, c, x = '') => console.log(c ? '通过' : '失败', n, c ? '' : x);
const fill = v => dom(`const i=document.querySelector('.dialog input');i.value=${JSON.stringify(v)};document.querySelector('.dialog form').requestSubmit();for(let k=0;k<80;k++){await S(250);if(!document.querySelector('.dialog'))return '';const e=document.querySelector('.dialog-error').textContent;if(e)return e}return '超时'`);
const menu = (name, item) => dom(`const r=[...document.querySelectorAll('.place-row')].find(r=>r.querySelector('.place-name').textContent===${JSON.stringify(name)});r.dispatchEvent(new MouseEvent('contextmenu',{button:2,bubbles:true,clientX:90,clientY:200}));[...document.querySelectorAll('.menu-item')].find(b=>b.textContent===${JSON.stringify(item)}).click()`);
const cloud = async () => (await phone.listNoteBooks()).filter(b => b.deleted === 1);
const before = await cloud(), A = '桌面版测试本' + Date.now() % 10000, B = '子本', C = A + '改';
await dom(`if(!document.querySelector('.shell').classList.contains('sidebar-open'))document.querySelector('[title="显示或隐藏笔记本栏"]').click()`);

await dom(`document.querySelector('[title="新建笔记本"]').click()`); ok('新建', !(await fill(A)));
let a = (await cloud()).find(b => b.nameNew === A); ok('云端有新笔记本', a?.name === A && a.parentGuid === '-1', JSON.stringify(a));
await dom(`document.querySelector('[title="新建笔记本"]').click()`); console.log('同名提示：', await fill(A)); await dom(`[...document.querySelectorAll('.dialog button')].find(b=>b.textContent==='取消').click()`);
await menu(A, '新建子笔记本'); ok('新建子笔记本', !(await fill(B)));
let b = (await cloud()).find(x => x.nameNew === B && x.parentGuid === a.guid); ok('子笔记本完整名', b?.name === `${B}(${A}/${B})`, b?.name);
// 子笔记本里新建一条笔记
await dom(`document.querySelector('[title^="新建笔记 "]').click();await S(1200);const t=document.querySelector('.title');t.value='桌面版测试-笔记本';t.dispatchEvent(new Event('input'))`); await S(9000);
let n = (await phone.listNotes({ noteBookGuid: b.guid })).notes; ok('笔记建在子笔记本里', n.length === 1, n.length);
await menu(A, '重命名'); ok('重命名', !(await fill(C))); await S(500);
let now = await cloud(); ok('父名已改', now.find(x => x.guid === a.guid)?.name === C); ok('子笔记本完整名跟随', now.find(x => x.guid === b.guid)?.name === `${B}(${C}/${B})`, now.find(x => x.guid === b.guid)?.name);
await menu(C, '删除笔记本'); console.log('确认文字：', await dom(`return document.querySelector('.dialog p').textContent`));
ok('删除', !(await dom(`document.querySelector('.dialog form').requestSubmit();for(let k=0;k<80;k++){await S(250);if(!document.querySelector('.dialog'))return '';const e=document.querySelector('.dialog-error').textContent;if(e)return e}return '超时'`)));
now = await cloud(); ok('云端两个测试笔记本已删除', !now.some(x => [a.guid, b.guid].includes(x.guid)));
const moved = await phone.getNote(n[0].guid); ok('笔记保留并移到未分类', moved.deleted === 1 && moved.noteBookGuid === '0', JSON.stringify([moved.deleted, moved.noteBookGuid]));
ok('其它笔记本未变', JSON.stringify(before.map(x => [x.guid, x.name, x.sort]).sort()) === JSON.stringify(now.map(x => [x.guid, x.name, x.sort]).sort()));
await dom(`const it=[...document.querySelectorAll('.note-item')].find(x=>x.innerText.includes('桌面版测试-笔记本'))`);
await phone.trashNotes([n[0].guid]); await S(1000);
const bin = []; for (let u = Number.MAX_SAFE_INTEGER; ;) { const r = (await phone.listRecycleBin({ beforeUsn: u })).notes ?? []; bin.push(...r); if (r.length < 50) break; u = Math.min(...r.map(x => x.updateSequenceNum)); }
await dom(`document.querySelector('[title="立即同步"]').click()`); await S(5000);
const local = await dom(`return document.querySelector('[data-id="trash"] .place-count').textContent`); ok('回收站数量与云端一致', Number(local) === bin.length, `本地 ${local} 云端 ${bin.length}`);
ws.close();
