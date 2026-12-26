// vivo 原子笔记最小客户端（已对真实服务验证）。用法：
//   const c = new VivoNoteClient({ token, openId });   // 来源见 docs/API.md「登录与鉴权」
//   const { notes } = await c.listNotes({ pageNum: 1 });
import crypto from 'node:crypto';
import { Jvq } from './jvq.mjs';

export const guid = () => crypto.randomUUID().replace(/-/g, '');
export class VivoNoteError extends Error {
  constructor(r, path) { super(`${path}: [${r.code}] ${r.msg}`); this.code = r.code; this.data = r.data; }
}
const empty = () => ({ noteBooks: [], notes: [], tags: [], resources: [] });
const plainText = html => html.replace(/<\/(p|todo-item|li|table-tr)>/g, '\n').replace(/<[^>]+>/g, '')
  .replace(/&nbsp;/g, ' ').replace(/&lt;/g, '<').replace(/&gt;/g, '>').replace(/&quot;/g, '"').replace(/&amp;/g, '&').trim();

export class VivoNoteClient {
  constructor({ token, openId, base = 'https://pc.vivo.com.cn/note-api', version = '7.2.1', fetch: f = globalThis.fetch }) {
    this.base = base; this.fetch = f;
    this.headers = { 'content-type': 'application/json', source: '1', version, ...(token && { token }), ...(openId && { openId }) };
    this.jvq = new Jvq(); // 一个实例 = 一组会话 AES 密钥，请求与响应必须同实例
  }
  async call(path, data = {}, encrypted = path.endsWith('/v2')) {
    const res = await this.fetch(this.base + path, { method: 'POST', headers: this.headers,
      body: JSON.stringify(encrypted ? { jvq_param: this.jvq.encrypt(data) } : data) });
    let r = await res.json();
    if (r.jvq_response) r = this.jvq.decrypt(r.jvq_response);
    if (r.code !== 0) throw new VivoNoteError(r, path); // 401 = 重新登录
    return r.data;
  }

  // ---- 读取 ----
  usn = async () => (await this.call('/sync/getSyncState', { type: 0 })).updateCount;
  listNotes = ({ pageNum = 1, maxEntries = 50, sortField = 0, sortOrder = 1, noteBookGuid, ...x } = {}) => {
    const q = { maxEntries, pageNum, sortField, sortOrder, syncProtocolVersion: 200, ...x };
    return noteBookGuid === undefined ? this.call('/note/getAllNote/v2', q)
      : this.call('/note/getNoteForNoteBook', { guid: noteBookGuid, isSeachEncryptNotes: false, ...q });
  };
  getContent = g => this.call('/note/getContent/v2', { guid: g });
  getNote = g => this.call('/note/getIncludeItem/v2', { guid: g, syncProtocolVersion: 200 });
  listNoteBooks = () => this.call('/noteBook/getList', { maxEntries: 100000 });
  search = (keyword, { batchSize = 50, noteSearchAfter } = {}) => this.call('/service/search/v2', { keyword, words: [], syncProtocolVersion: 100, batchSize,
    noteSort: { sortField: 0, sortOrder: 1 }, documentSort: { sortField: 0 }, ...(noteSearchAfter && { noteSearchAfter }) });
  listRecycleBin = ({ beforeUsn = Number.MAX_SAFE_INTEGER, maxEntries = 50 } = {}) => this.call('/service/getRecentlyDeleted/v2', { type: 0, beforeUsn, maxEntries });
  history = noteGuid => this.call('/history/note/list/v2', { noteGuid });
  historyDetail = g => this.call('/history/note/detail/v2', { guid: g });
  /** 增量同步：从 afterUsn 起逐块产出变更，直到追上服务端 updateCount */
  async *syncFrom(afterUsn = 0, maxEntries = 200) {
    for (;;) {
      const c = await this.call('/sync/getSyncChunk/v2', { type: 0, afterUsn, maxEntries, syncProtocolVersion: 200 });
      yield c;
      if (!c.chunkHighUsn || c.chunkHighUsn <= afterUsn || c.chunkHighUsn >= c.updateCount) return;
      afterUsn = c.chunkHighUsn;
    }
  }

  // ---- 写入（默认先取最新 usn；给 combineSync 传本地同步基线作 lastUpdateCount，过期会被拒绝 50000）----
  async combineSync({ create, update, remove, delete: del }, lastUpdateCount) {
    lastUpdateCount ??= await this.usn();
    const wrap = o => ({ type: 0, lastUpdateCount, ...empty(), ...o });
    return this.call('/sync/combineSync/v2', { type: 0, lastUpdateCount,
      ...(create && { createSync: wrap(create) }), ...(update && { updateSync: wrap(update) }),
      ...((remove || del) && { deleteSync: { type: 0, lastUpdateCount, delete: { ...empty(), ...del }, remove: { ...empty(), ...remove } } }) });
  }
  async createNote({ title = '', content = '', noteBookGuid = '0', ...x }) {
    const t = Date.now(), g = guid();
    await this.combineSync({ create: { notes: [{ guid: g, title, content, contentDigest: plainText(content).slice(0, 150), conflictTime: null,
      createTime: t, updateTime: t, contentUpdateTime: t, attrUpdateTime: t, stickTop: 0, importantLevel: 0, noteBookGuid, deleted: 1, type: 1,
      symbolCnf: '', paperTexture: '0', bgColor: 101, pageMargins: '[0,16,0,16]', syncProtocolVersion: 0, isAiNote: 0, encryptType: 0, ...x }] } });
    return g;
  }
  /** 只需传要改的字段；未传字段服务端保持原值 */
  async updateNote(g, { title, content, ...x }) {
    const t = Date.now(), n = { guid: g, updateTime: t, ...x };
    if (title !== undefined) Object.assign(n, { title, attrUpdateTime: t });
    if (content !== undefined) Object.assign(n, { content, contentDigest: plainText(content).slice(0, 150), contentUpdateTime: t });
    return this.combineSync({ update: { notes: [n] } });
  }
  moveNotes = async (guids, noteBookGuid) => this.call('/note/update/v2', { lastUpdateCount: await this.usn(), syncUp: guids.map(g => ({ guid: g, noteBookGuid, attrUpdateTime: Date.now() })) });
  /** 移入回收站（可恢复）。本客户端刻意不封装彻底删除：同接口的 delete 数组即为永久删除 */
  trashNotes = async guids => this.call('/note/expunge', { lastUpdateCount: await this.usn(), delete: [], remove: guids });
  restoreNotes = async guids => this.call('/service/recover', { type: 0, lastUpdateCount: await this.usn(), notes: guids, documents: [] });
}
