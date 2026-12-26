// 只读：把普通笔记正文导出到 %LOCALAPPDATA%/VivoNote/corpus，供编辑器往返测试。含私人内容，勿放进项目目录。
import fs from 'node:fs'; import path from 'node:path';
import { VivoNoteClient } from '../lib/client.mjs';
const c = new VivoNoteClient({ token: process.env.VIVO_TOKEN, openId: process.env.VIVO_OPENID });
const dir = path.join(process.env.LOCALAPPDATA, 'VivoNote', 'corpus'); fs.mkdirSync(dir, { recursive: true });
const all = []; for (let p = 1; ; p++) { const { notes } = await c.listNotes({ pageNum: p }); all.push(...notes); if (notes.length < 50) break; }
const q = all.filter(n => !n.encryptType); let n = 0; const total = q.length;
await Promise.all(Array.from({ length: 4 }, async () => { for (let x; x = q.shift();) { fs.writeFileSync(path.join(dir, `${x.guid}.t${x.type}.html`), await c.getContent(x.guid) ?? ''); n++; } }));
console.log(`导出 ${n}/${total}`);
