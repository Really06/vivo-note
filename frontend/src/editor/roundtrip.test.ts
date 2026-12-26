// @vitest-environment jsdom
// @ts-ignore 未安装 @types/node
import { existsSync, readdirSync, readFileSync } from 'node:fs';
import { describe, expect, it } from 'vitest';
import { equivalent, isLossless } from './compare';
import { parseHTML } from './parse';
import { serialize } from './serialize';

const trip = (html: string) => serialize(parseHTML(html));

// 语料是用户的私人笔记：失败信息只含 guid 前 8 位，绝不输出内容
const env = (globalThis as any).process.env;
const dir = (env.LOCALAPPDATA ?? '') + '/VivoNote/corpus';
const files: string[] = existsSync(dir) ? readdirSync(dir).filter((f: string) => f.endsWith('.html')) : [];

describe.skipIf(!files.length)('真实语料', () => {
  it('往返无损且幂等', { timeout: 120_000 }, () => {
    const lossy: string[] = [], unstable: string[] = [], invalid: string[] = [];
    for (const f of files) {
      const html = readFileSync(dir + '/' + f, 'utf8');
      const doc = parseHTML(html), out = serialize(doc);
      try { doc.check(); } catch { invalid.push(f.slice(0, 8)); }
      if (html && !isLossless(html, out)) lossy.push(f.slice(0, 8));
      if (trip(out) !== out) unstable.push(f.slice(0, 8));
    }
    console.log(`语料 ${files.length} 条，无损 ${files.length - lossy.length}，幂等 ${files.length - unstable.length}`);
    expect({ lossy, unstable, invalid }).toEqual({ lossy: [], unstable: [], invalid: [] });
  });
});

describe('格式保留', () => {
  const samples: Record<string, string> = {
    官方写法: '<p style="text-align: left;"><span style="font-size: 16px;">a  b\tc&nbsp;&lt;&amp;</span></p>',
    空格式标签: '<p><span style="font-size: 16px;"></span></p><p>a<span vcolor="red"></span>b</p>',
    标题: '<p htype="h1"><strong><span style="font-size: 24px;">x</span></strong></p>',
    嵌套待办: '<vnote-todo><todo-item done="true">a<vnote-todo><todo-item done="false">b</todo-item></vnote-todo></todo-item></vnote-todo>',
    空列表: '<ol></ol><ul></ul><vnote-todo></vnote-todo>',
    混合列表: '<ul><li style="font-size: 16px; text-align: left;">a<ol style="list-style-type: lower-alpha;"><li></li></ol></li></ul>',
    未知属性: '<p data-x="1" style="margin: 0; text-align: left;"><span foo="&quot;" style="caret-color: red; font-size: 1px;">a</span><strong class="q">b</strong></p>',
    未知标签: '<vnote-new a="1"><b>x</b></vnote-new><p>a<vnote-symbol type="slash"></vnote-symbol><u>c</u></p><table><tbody><tr><td>1</td></tr></tbody></table>',
    录音文字: '<p><vnote-rt rinfo="a,1">x</vnote-rt><vnote-rt rinfo="a,1"><span style="font-size: 16px;">y</span></vnote-rt></p>',
    媒体: '<vnote-image filename="a_guid(1).png" rinfo="" type=""></vnote-image><vnote-divider vcolor="black" type="line" size="1"></vnote-divider><vnote-audio name="x"></vnote-audio>',
    非常规列表: '<ul><p>x</p></ul><ul><li><ul><li>a</li></ul>尾部</li></ul>',
    双装饰线: '<p><span style="text-decoration: underline line-through;">x</span></p>',
    换行标签: '<p>a<br>b</p>',
  };
  for (const [name, html] of Object.entries(samples)) {
    it(name, () => {
      const out = trip(html);
      expect(isLossless(html, out)).toBe(true);
      expect(trip(out)).toBe(out);
    });
  }
  it('常见结构逐字相同', () => {
    for (const k of ['官方写法', '空格式标签', '标题', '嵌套待办', '空列表', '混合列表', '媒体']) expect(trip(samples[k])).toBe(samples[k]);
  });
});

describe('比较函数', () => {
  const base = '<p style="text-align: left;" indent="1"><strong><span style="font-size: 16px;" vcolor="red">ab cd</span></strong></p>';
  it('忽略写法差异', () => {
    for (const same of [
      '<p indent="1" style="text-align:left"><strong><span vcolor="red" style="font-size:16px">ab cd</span></strong></p>',
      '<p style="text-align: left;" indent="1"><span vcolor="red"><span style="font-size: 16px;"><strong>ab cd</strong></span></span></p>',
      '<p style="text-align: left;" indent="1"><strong><span style="font-size: 16px;" vcolor="red">ab</span><span style="font-size: 16px;" vcolor="red"> cd</span></strong></p>',
    ]) expect(equivalent(base, same)).toBe(true);
  });
  it.each([
    ['丢文字', 'ab cd', 'ab c'], ['换字序', 'ab cd', 'ba cd'], ['空格变多', 'ab cd', 'ab  cd'], ['空格变换行', 'ab cd', 'ab\ncd'],
    ['空格变 nbsp', 'ab cd', 'ab&nbsp;cd'], ['尾部空格', 'ab cd', 'ab cd '], ['丢属性', ' indent="1"', ''], ['改属性', 'indent="1"', 'indent="2"'],
    ['丢颜色', ' vcolor="red"', ''], ['丢样式', ' style="font-size: 16px;"', ''], ['改样式', '16px', '15px'], ['丢对齐', 'text-align: left;', ''],
    ['拆段落', 'ab cd', 'ab</span></strong></p><p><strong><span>cd'], ['块间换行', '</p>', '</p>\n'], ['多空段', '</p>', '</p><p></p>'],
    ['多空标签', '</strong>', '</strong><em></em>'], ['多未知标签', 'ab cd', 'ab<b></b> cd'], ['注释', 'ab cd', 'ab<!--x--> cd'],
  ])('能发现：%s', (_n, from, to) => {
    const changed = base.replace(from, to);
    expect(changed).not.toBe(base);
    expect(equivalent(base, changed)).toBe(false);
    expect(equivalent(changed, base)).toBe(false);
  });
  it('能发现丢标签、部分去格式', () => {
    expect(equivalent('<p><strong>a</strong>b</p>', '<p>ab</p>')).toBe(false);
    expect(equivalent('<p><strong>ab</strong></p>', '<p><strong>a</strong>b</p>')).toBe(false);
    expect(equivalent('<p>a</p><vnote-x></vnote-x>', '<p>a</p>')).toBe(false);
    expect(equivalent('<p><span></span></p>', '<p></p>')).toBe(false);
    expect(equivalent('<vnote-todo><todo-item done="true">a</todo-item></vnote-todo>', '<vnote-todo><todo-item done="false">a</todo-item></vnote-todo>')).toBe(false);
    expect(equivalent('<vnote-todo><todo-item>a</todo-item></vnote-todo><vnote-todo><todo-item>b</todo-item></vnote-todo>', '<vnote-todo><todo-item>a</todo-item><todo-item>b</todo-item></vnote-todo>')).toBe(false);
    expect(equivalent('<p><vnote-rt r="1">a</vnote-rt><vnote-rt r="1">b</vnote-rt></p>', '<p><vnote-rt r="1">ab</vnote-rt></p>')).toBe(false);
  });
  it('解析阶段丢弃的标签也算有损', () => {
    expect(isLossless('<td>a</td>', 'a')).toBe(false);
  });
  it('无法表示的内容判为有损', () => {
    for (const html of ['裸文字', '<p>a</p>\n<p>b</p>', '<p>a<!--c--></p>', '<p><span style="font-size: 1px;"><span style="font-size: 2px;">a</span></span></p>'])
      expect(isLossless(html, trip(html))).toBe(false);
  });
});
