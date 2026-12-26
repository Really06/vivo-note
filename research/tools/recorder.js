// 注入到 /suite 页面的脱敏记录器：记录每个 *-api 请求的 URL、头名、明文请求/响应结构。
// 不记录 token / openId / Cookie；字符串只保留长度（枚举类短字段与测试笔记除外）。
(() => {
  if (window.__rec) return 'already';
  const SAFE = new Set(['code','msg','key','type','action','operType','source','mime','sortField','orderBy','version','appId','deviceType','terminal','syncProtocolVersion']);
  const shape = (v, k = '', d = 0) => {
    if (v === null) return null;
    if (Array.isArray(v)) return v.length ? [`#len=${v.length}`, ...(v.slice(0, d > 1 ? 1 : 2).map(x => shape(x, k, d + 1)))] : [];
    if (typeof v === 'object') return Object.fromEntries(Object.entries(v).map(([a, b]) => [a, shape(b, a, d + 1)]));
    if (typeof v === 'string') {
      if (SAFE.has(k) && v.length < 40) return v;
      if (v.includes('API测试-可删除')) return v.slice(0, 3000);
      if (/^[[{]/.test(v)) { try { return { '$jsonString': shape(JSON.parse(v), k, d) }; } catch {} }
      if (/^\d{10,13}$/.test(v)) return `<str digits${v.length}>`;
      if (/^[0-9a-f-]{32,36}$/i.test(v)) return '<guid>';
      return `<str ${v.length}>`;
    }
    if (typeof v === 'number' && /openid|userid|phone|mobile/i.test(k)) return '<num>';
    return v;
  };
  window.__shape = shape;
  window.__rec = [];
  // 注意：window.VNoteServerMaodun 会被待办模块(1057)的密钥实例覆盖，必须取笔记模块 1056
  webpackJsonp.push([['__probe'], { __probe(e, t, r) { window.__wreq = r; } }, [['__probe']]]);
  const c = window.__wreq(1056).default, pend = { enc: null, dec: null };
  const e0 = c.encrypt, d0 = c.decrypt;
  c.encrypt = function (s) { const r = e0.apply(this, arguments); try { (pend.enc ||= new Map()).set(r.data, JSON.parse(s)); } catch {} return r; };
  c.decrypt = function (s) { const r = d0.apply(this, arguments); return r; };
  const O = XMLHttpRequest.prototype.open, S = XMLHttpRequest.prototype.send, H = XMLHttpRequest.prototype.setRequestHeader;
  XMLHttpRequest.prototype.open = function (m, u) { this.__m = { method: m, url: String(u), headers: [] }; return O.apply(this, arguments); };
  XMLHttpRequest.prototype.setRequestHeader = function (k, v) { this.__m?.headers.push(/token|openid|cookie|deviceid|authorization|sign/i.test(k) ? `${k}: <redacted>` : `${k}: ${v}`); return H.apply(this, arguments); };
  XMLHttpRequest.prototype.send = function (b) {
    const m = this.__m;
    if (m && /-api\/|\.do|vivo/.test(m.url) && !/getSyncState|sentinel|vcode/.test(m.url)) {
      const rec = { t: Date.now(), ...m, url: m.url.replace(/([?&](?:token|openid|sign|signature|security-token|x-[\w-]+)=)[^&]*/gi, '$1<redacted>') };
      try {
        if (typeof b === 'string') { const j = JSON.parse(b); rec.req = j.jvq_param ? { $encrypted: true, plain: shape(pend.enc?.get(j.jvq_param)) } : shape(j); }
        else if (b instanceof FormData) rec.req = { $form: [...b.entries()].map(([k, v]) => [k, v instanceof Blob ? `<blob ${v.type} ${v.size}>` : `<str ${String(v).length}>`]) };
        else if (b) rec.req = `<${b.constructor.name} ${b.size ?? b.byteLength}>`;
      } catch (e) { rec.req = '<unparsed>'; }
      this.addEventListener('loadend', () => {
        rec.status = this.status; rec.ms = Date.now() - rec.t;
        try { let j = this.responseType === '' || this.responseType === 'text' ? JSON.parse(this.responseText) : this.responseType === 'json' ? this.response : `<${this.responseType}>`;
          rec.res = j?.jvq_response ? { $encrypted: true, plain: shape(JSON.parse(d0(j.jvq_response).data)) } : shape(j); } catch (e) { rec.res = '<unparsed>'; }
      });
      window.__rec.push(rec);
    }
    return S.apply(this, arguments);
  };
  return 'installed ' + typeof window.__wreq;
})()
