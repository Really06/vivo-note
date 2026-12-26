// vivo 笔记 /v2 接口的 jvq_param / jvq_response 信封（Node >= 18，无第三方依赖）
// 对应前端模块 1056 -> 5091（MaodunCipher，密钥 token: com.android.notes）
//
// 请求信封（整体 base64url，无 padding）：
//   u16be  headerLen      = 2 + 8 + header.length
//   u64be  crc32(header)
//   header:
//     u16be protocolType | u16be magic=203 | u16be keyVersion | u8 encType
//     u8 tokenLen | token | iv[16] | u16be rsaLen | RSA_PKCS1v1.5(aesKey)
//   AES-128-CBC/PKCS7(json)
// 响应信封布局相同，用本次会话自己的 aesKey / iv 解密。
import crypto from 'node:crypto';

const PUBKEY_BLOB = 'AMwAG0ERY29tLmFuZHJvaWQubm90ZXMAIAABLS0tLS1CRUdJTiBQVUJMSUMgS0VZLS0tLS0KTUlJQklqQU5CZ2txaGtpRzl3MEJBUUVGQUFPQ0FROEFNSUlCQ2dLQ0FRRUF2RElydkxweCsrTUVPNXhlVnk2eVVKcllpNXpLTGRxOU1OTnZiTEd2TGdGN1lMOVZJOWdQV1BKUjJ0NXZJS1ZHaEw4M3MvOE1wNy9aUTgwVG5OekRoYVhmQWtTT202bnBsbWFyMUhGdVpyeUo1Q3JZK2FXNDVzTEpQNzY0aDdpL0NFTU9qMkNweEtnbkdBeFM4SU11cjkwRjJmZmhrUkxyU0NKeG9sclNTMmpGWWkzQjdOZlgvRGlPc2g1cmVmcjZVRmlPMmVtb2d6bXVHMmV5Q2FsMFA1Z21nTFpDWExteGVnOVNJVCtWRzJyMnd3RkhRaml0dEpaRlZsREI0NTA1U2x0Qkd6TnYzYVlJNFY2SktBTHZWcnl4SWdXUzdLV0FpQnd4RU9KVmJFWmdzZXlUNDRrQ1NvcDl3dURXUHF4RWpSRkVOUk9INXpFcHAyeDhpMHNFcVFJREFRQUIKLS0tLS1FTkQgUFVCTElDIEtFWS0tLS0t';

function parsePublicKeyBlob(b64) {
  const b = Buffer.from(b64, 'base64');
  if (b.readUInt16BE(0) !== 204) throw new Error('公钥头 magic 不匹配');
  const n = b[5];
  return { encType: b[4], token: b.subarray(6, 6 + n), protocolType: b.subarray(6 + n, 8 + n),
    keyVersion: b.subarray(8 + n, 10 + n), pem: b.subarray(10 + n).toString('latin1') };
}

const CRC = Array.from({ length: 256 }, (_, n) => { for (let i = 0; i < 8; i++) n = n & 1 ? 0xedb88320 ^ (n >>> 1) : n >>> 1; return n >>> 0; });
const crc32 = b => { let c = 0xffffffff; for (const x of b) c = (c >>> 8) ^ CRC[(c ^ x) & 255]; return (c ^ 0xffffffff) >>> 0; };
const u16 = n => { const b = Buffer.alloc(2); b.writeUInt16BE(n); return b; };
const rand = n => { const A = '0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ'; let s = ''; while (s.length < n) s += A[crypto.randomInt(36)]; return Buffer.from(s, 'latin1'); };

export class Jvq {
  constructor(blob = PUBKEY_BLOB) {
    this.pub = parsePublicKeyBlob(blob);
    this.key = rand(16); this.iv = rand(16);
    this.rsa = crypto.publicEncrypt({ key: this.pub.pem, padding: crypto.constants.RSA_PKCS1_PADDING }, this.key);
  }
  /** 任意 JSON 值 -> jvq_param 字符串 */
  encrypt(value) {
    const p = this.pub;
    const header = Buffer.concat([p.protocolType, u16(203), p.keyVersion, Buffer.from([p.encType, p.token.length]), p.token, this.iv, u16(this.rsa.length), this.rsa]);
    const crc = Buffer.alloc(8); crc.writeUInt32BE(crc32(header), 4);
    const c = crypto.createCipheriv('aes-128-cbc', this.key, this.iv);
    const body = Buffer.concat([c.update(JSON.stringify(value), 'utf8'), c.final()]);
    return Buffer.concat([u16(2 + 8 + header.length), crc, header, body]).toString('base64url');
  }
  /** jvq_response 字符串 -> JSON 值（必须用发起该请求的同一个实例） */
  decrypt(str) {
    const b = Buffer.from(str, 'base64url');
    if (b.readUInt16BE(12) !== 203) throw new Error('信封 magic 不匹配');
    const o = 34 + b[17], body = b.subarray(o + 2 + b.readUInt16BE(o));
    const d = crypto.createDecipheriv('aes-128-cbc', this.key, this.iv);
    return JSON.parse(Buffer.concat([d.update(body), d.final()]).toString('utf8'));
  }
}
