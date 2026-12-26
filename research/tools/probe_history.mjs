// 历史版本上报接口的行为测试：go run ./cmd/devexport node research/tools/probe_history.mjs
// 只写自己新建的测试笔记，结束后移入回收站；对真实笔记只读取版本条数。不输出笔记内容。
import crypto from 'node:crypto';
import { VivoNoteClient, guid } from '../lib/client.mjs';
const c = new VivoNoteClient({ token: process.env.VIVO_TOKEN, openId: process.env.VIVO_OPENID });
const S = ms => new Promise(r => setTimeout(r, ms)), md5 = s => crypto.createHash('md5').update(s).digest('hex');
const p = s => `<p style="text-align: left;"><span style="font-size: 16px;">${s}</span></p>`;
const version = (g, title, content, x = {}) => ({ guid: guid(), noteGuid: g, deleted: 1, auid: '', title, content, contentDigest: content.replace(/<[^>]+>/g, '').slice(0, 150),
  contentMd5: md5(title + content), versionTime: Date.now(), resourceGuids: [], resources: [], restoreTime: 0, ...x });
const report = async (g, list, usn, deviceInfo = '桌面版') => { try { return JSON.stringify(await c.call('/history/note/report/v2', { lastUpdateCount: usn ?? await c.usn(), deviceInfo, noteGuid: g, createList: list })); } catch (e) { return '错误 ' + e.message; } };
const list = async g => (await c.history(g)).historyRecordList ?? [];
const show = l => l.map(v => `${v.title}|${v.deviceInfo}|源${v.deviceSource}|${v.versionTime}|md5 ${v.contentMd5?.slice(0, 6)}`).join('\n    ');

// 已有笔记的版本条数与来源种类（只读）
const { notes } = await c.listNotes({ maxEntries: 60 }); const counts = [], src = {};
for (const n of notes) { if (n.encryptType) continue; const l = await list(n.guid); counts.push(l.length); for (const v of l) { const k = 'deviceSource ' + v.deviceSource; src[k] = (src[k] ?? 0) + 1; } }
console.log('真实笔记版本条数', counts.sort((a, b) => b - a).join(' '), JSON.stringify(src));

const T = '桌面版测试-历史版本接口', g = await c.createNote({ title: T, content: p('内容一') });
console.log('新笔记版本数', (await list(g)).length);
const u0 = await c.usn(), t0 = Date.now(), a = version(g, T, p('内容一'), { versionTime: t0 - 60000 }), b = version(g, T, p('内容二'));
console.log('上报一条', await report(g, [a]), '序号变化', (await c.usn()) - u0);
console.log('相同 guid 重报', await report(g, [a]), '条数', (await list(g)).length);
console.log('过期序号上报', await report(g, [b], 1), '条数', (await list(g)).length);
console.log('一次两条', await report(g, [version(g, T, p('三'), { versionTime: t0 + 1000 }), version(g, T, p('四'), { versionTime: t0 + 2000 })]));
console.log('时间较早的后报', await report(g, [version(g, T, p('更早'), { versionTime: t0 - 3600000 })]));
const l = await list(g); console.log('列表', l.length, '\n    ' + show(l));
const d = await c.historyDetail(a.guid); console.log('详情一致', d.content === a.content && d.title === T, Object.keys(d).join(','));
console.log('笔记正文未变', await c.getContent(g) === p('内容一'));
for (let i = 0; i < 30; i++) await report(g, [version(g, T, p('批量' + i), { versionTime: t0 + 10000 + i })]);
const m = await list(g); console.log('再报 30 条后', m.length, '最早一条还在', m.some(v => v.guid === a.guid));
await c.trashNotes([g]); console.log('回收站中上报', await report(g, [version(g, T, p('回收站'))])); await S(500);
console.log('回收站中读取', (await list(g).catch(e => e.message)).length);
