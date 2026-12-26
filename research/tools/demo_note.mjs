// 把测试笔记的正文补充成覆盖各种格式的虚构内容，用于界面对比截图。用法：devexport node demo_note.mjs <测试笔记guid>
import { VivoNoteClient } from '../lib/client.mjs';
const c = new VivoNoteClient({ token: process.env.VIVO_TOKEN, openId: process.env.VIVO_OPENID }), g = process.argv[2];
if (!(await c.getNote(g)).title.startsWith('桌面版测试')) throw new Error('只允许改测试笔记');
const old = await c.getContent(g), img = /<vnote-image[^>]*><\/vnote-image>/.exec(old)[0];
const s = (t, a = '') => `<span style="font-size: 16px;"${a}>${t}</span>`, p = (t, a = '') => `<p style="text-align: left;"${a}>${t}</p>`;
const todo = (t, d) => `<todo-item style="text-align: left;" done="${d}">${s(t)}</todo-item>`;
await c.updateNote(g, { content:
  `<p htype="h1" style="text-align: left;"><strong><span style="font-size: 24px;">周末露营清单</span></strong></p>` + p(s('周六早上八点出发，预计两小时车程。天气晴，夜间降温，记得多带一件外套。')) +
  `<vnote-todo>${todo('帐篷和防潮垫', false)}${todo('折叠桌椅', false)}${todo('卡式炉与气罐', true)}${todo('把上次借的头灯还给小李，并确认他这次是否一起参加，如果参加就让他带烤架和木炭', false)}</vnote-todo>` +
  `<p htype="h2" style="text-align: left;"><strong><span style="font-size: 20px;">行程安排</span></strong></p><ol style="list-style-type: decimal;"><li>${s('上午搭营，午饭简单吃')}</li><li>${s('下午沿湖步道散步')}</li></ol><ul><li>${s('晚上观星')}</li><li>${s('第二天十点前收营')}</li></ul>` +
  `<vnote-divider vcolor="black" type="line" size="1"></vnote-divider>` + p(s('营地电话在预订短信里，', '') + `<span vcolor="red">${s('务必提前确认')}</span>` + s('。') + `<strong>${s('不要忘记带走垃圾。')}</strong>`) + img + p(s('第一行正文')) });
console.log('已更新');
