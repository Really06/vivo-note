// 通过 CDP 截图/执行脚本，供本机调试。
// 先设 VIVONOTE_WEBVIEW_ARGS="--remote-debugging-port=9334" 启动程序，再：node shot.mjs <端口> <宽|0> <高|0> <输出png|-> [js]
import { writeFileSync } from 'node:fs';
const [,, port, w, h, out, js] = process.argv;
const ts = await (await fetch(`http://127.0.0.1:${port}/json`)).json();
const t = ts.find(x => x.type === 'page' && !/passport|devtools/.test(x.url));
const ws = new WebSocket(t.webSocketDebuggerUrl); await new Promise((r, j) => { ws.onopen = r; ws.onerror = j; });
let id = 0; const wait = {}; ws.onmessage = m => { const d = JSON.parse(m.data); wait[d.id]?.(d); };
const cdp = (method, params = {}) => new Promise(r => { wait[++id] = r; ws.send(JSON.stringify({ id, method, params })); });
if (+w) await cdp('Emulation.setDeviceMetricsOverride', { width: +w, height: +h, deviceScaleFactor: 1, mobile: false });
if (process.env.DARK) await cdp('Emulation.setEmulatedMedia', { features: [{ name: 'prefers-color-scheme', value: 'dark' }] });
if (js) { const r = await cdp('Runtime.evaluate', { expression: js, awaitPromise: true, returnByValue: true, userGesture: true }); console.log(JSON.stringify(r.result?.exceptionDetails?.exception?.description ?? r.result?.result?.value ?? null)); await new Promise(r => setTimeout(r, 700)); }
if (out !== '-') { const r = await cdp('Page.captureScreenshot', { format: 'png' }); writeFileSync(out, Buffer.from(r.result.data, 'base64')); }
ws.close();
