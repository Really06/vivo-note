// 离线互操作测试：用官方前端模块 5091 与本地实现交叉加解密
import fs from 'node:fs'; import path from 'node:path'; import vm from 'node:vm'; import crypto from 'node:crypto'; import assert from 'node:assert';
import { Jvq } from '../lib/jvq.mjs';
const dir = path.resolve(import.meta.dirname, '../assets/suite/suite/static/js');
const src = fs.readFileSync(path.join(dir, fs.readdirSync(dir).find(f => f.startsWith('app-modules-note_'))), 'utf8');
const g = { console, setTimeout, Math, Date, JSON, parseInt, atob, btoa, navigator: { userAgent: '', appName: '' }, crypto: crypto.webcrypto, Array, Uint8Array, Int8Array, Int16Array, Uint16Array, Int32Array, ArrayBuffer, DataView, String, RegExp, Object, encodeURIComponent, decodeURIComponent, unescape, escape };
g.window = g; g.self = g; g.webpackJsonp = []; vm.createContext(g); vm.runInContext(src, g);
const mods = g.webpackJsonp[0][1]; const m = { exports: {} };
mods[5091].call(m.exports, m, m.exports, id => { if (id === 34) return g; throw new Error('需要模块 ' + id); });
const official = m.exports, sample = { a: 1, 文: '中文😀', long: 'x'.repeat(5000) };
// 1) 官方 encrypt/decrypt 自洽；2) 信封头布局与本地实现逐字段一致
const o = Buffer.from(official.encrypt(JSON.stringify(sample)).data, 'base64url'), j = new Jvq(), l = Buffer.from(j.encrypt(sample), 'base64url');
assert.deepEqual(JSON.parse(official.decrypt(o.toString('base64url')).data), sample);
const hl = o.readUInt16BE(0); assert.equal(hl, l.readUInt16BE(0)); assert.equal(o.length, l.length);
const ivOff = 18 + o[17]; assert.deepEqual(o.subarray(10, ivOff), l.subarray(10, ivOff)); assert.equal(o.readUInt16BE(ivOff + 16), l.readUInt16BE(ivOff + 16));
// 3) CRC 算法一致：用官方信封的 header 重新计算
const T = Array.from({ length: 256 }, (_, n) => { for (let i = 0; i < 8; i++) n = n & 1 ? 0xedb88320 ^ (n >>> 1) : n >>> 1; return n >>> 0; });
const crc = b => { let c = ~0 >>> 0; for (const x of b) c = (c >>> 8) ^ T[(c ^ x) & 255]; return ~c >>> 0; };
for (const e of [o, l]) assert.equal(e.readUInt32BE(6), crc(e.subarray(10, e.readUInt16BE(0))));
assert.deepEqual(j.decrypt(l.toString('base64url')), sample);
console.log('OK 信封布局/CRC/AES 与官方前端一致；token =', j.pub.token.toString(), 'protocol', j.pub.protocolType.readUInt16BE(), 'keyVersion', j.pub.keyVersion.readUInt16BE(), 'encType', j.pub.encType);
