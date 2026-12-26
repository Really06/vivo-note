// 从 webpack runtime 解析全部懒加载分包并下载（跳过 locales-*）
import fs from 'node:fs'; import path from 'node:path';
const base='https://pc.vivo.com.cn/suite/'; const root=path.resolve(import.meta.dirname,'../assets/suite/suite');
const rt=fs.readFileSync(path.join(root,'static/js',fs.readdirSync(path.join(root,'static/js')).find(f=>f.startsWith('runtime'))),'utf8');
const css=eval('('+rt.match(/"static\/css\/"\+e\+"\."\+(\{.*?\})\[e\]/)[1]+')');
const [,n,h]=rt.match(/static\/js\/"\+\((\{.*?\})\[e\]\|\|e\)\+"_"\+(\{.*?\})\[e\]/); const names=eval(`(${n})`),hash=eval(`(${h})`);
const list=[]; for(const k in hash){const nm=names[k]||k; if(nm.startsWith('locales-'))continue; list.push(`static/js/${nm}_${hash[k]}.js`); if(css[k]&&css[k]!=='31d6cfe0')list.push(`static/css/${k}.${css[k]}.css`);}
let i=0,ok=0,bad=[]; await Promise.all(Array.from({length:8},async()=>{while(i<list.length){const f=list[i++];const out=path.join(root,f);if(fs.existsSync(out)){ok++;continue}
 const r=await fetch(base+f).catch(e=>({ok:false,status:e.message})); if(!r.ok){bad.push(f+' '+r.status);continue} fs.mkdirSync(path.dirname(out),{recursive:true});fs.writeFileSync(out,Buffer.from(await r.arrayBuffer()));ok++;}}));
console.log({total:list.length,ok,bad});
