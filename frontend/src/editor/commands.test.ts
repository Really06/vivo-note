// @vitest-environment jsdom
import { EditorState, NodeSelection, TextSelection } from 'prosemirror-state';
import { history } from 'prosemirror-history';
import { describe, expect, it } from 'vitest';
import { editingPlugins, fillStoredMarks, insertBlock, toCommand } from './commands';
import { parseHTML } from './parse';
import { schema } from './schema';
import { serialize } from './serialize';
import type { Command } from './index';

/** 不依赖真实布局的最小编辑环境：直接驱动状态与按键插件。 */
class Bench {
  state: EditorState;
  composing = false;
  endOfTextblock = () => { const { $from } = this.state.selection; return $from.parentOffset === 0; };
  constructor(html: string) {
    const s = EditorState.create({ doc: parseHTML(html), plugins: [...editingPlugins(), history()] });
    this.state = s;
  }
  dispatch = (tr: any) => { this.state = this.state.apply(tr); this.state.doc.check(); };
  /** 光标放到文字 at 之前（end 为真则之后）；to 给出时选中到 to 之后。 */
  at(at: string, end = false, to?: string) {
    const find = (s: string) => {
      let hit = -1;
      this.state.doc.descendants((n, p) => { if (hit < 0 && n.isText && n.text!.includes(s)) hit = p + n.text!.indexOf(s); });
      if (hit < 0) throw new Error('找不到 ' + s);
      return hit;
    };
    const a = find(at) + (end ? at.length : 0);
    this.dispatch(this.state.tr.setSelection(TextSelection.create(this.state.doc, a, to ? find(to) + to.length : a)));
    return this;
  }
  start() {
    this.dispatch(this.state.tr.setSelection(TextSelection.atStart(this.state.doc)));
    return this;
  }
  run(cmd: Command) { toCommand(cmd)(this.state, this.dispatch); return this; }
  key(key: string, mod: object = {}) {
    const e = new KeyboardEvent('keydown', { key, ...mod });
    this.state.plugins.some(p => p.props.handleKeyDown?.call(p, this as any, e));
    return this;
  }
  type(text: string) {
    for (const ch of text) {
      const { from, to } = this.state.selection;
      if (!this.state.plugins.some(p => (p.props.handleTextInput as any)?.call(p, this, from, to, ch))) this.dispatch(this.state.tr.insertText(ch));
    }
    return this;
  }
  get html() { return serialize(this.state.doc); }
}
const b = (html: string) => new Bench(html);
const S16 = (t: string) => `<span style="font-size: 16px;">${t}</span>`;
const todo = (...items: [string, boolean?][]) => `<vnote-todo>${items.map(([t, d]) => `<todo-item done="${!!d}">${t}</todo-item>`).join('')}</vnote-todo>`;

describe('回车与退格', () => {
  it('段落拆分，新行沿用字号', () => {
    expect(b(`<p style="text-align: center;">${S16('ab')}</p>`).at('ab', true).key('Enter').type('c').html)
      .toBe(`<p style="text-align: center;">${S16('ab')}</p><p style="text-align: center;">${S16('c')}</p>`);
    expect(b('<p><span style="font-size: 20px;">ab</span></p>').at('b').key('Enter').html)
      .toBe('<p><span style="font-size: 20px;">a</span></p><p><span style="font-size: 20px;">b</span></p>');
  });
  it('空新行保留空字号标记', () => {
    expect(b(`<p>${S16('a')}</p>`).at('a', true).key('Enter').html).toBe(`<p>${S16('a')}</p><p>${S16('')}</p>`);
  });
  it('空笔记输入默认 16px', () => {
    expect(b('').start().type('hi').html).toBe(`<p style="text-align: left;">${S16('hi')}</p>`);
  });
  it('待办回车：新项未勾选，同组', () => {
    expect(b(todo(['a', true], ['z'])).at('a', true).key('Enter').type('b').html).toBe(todo(['a', true], ['b'], ['z']));
  });
  it('待办行首回车：上方多出未勾选空项，原项不变', () => {
    const x = b(todo([S16('a'), true])).at('a').key('Enter');
    expect(x.html).toBe(todo([S16('')], [S16('a'), true]));
  });
  it('空待办回车退出并拆开两组', () => {
    expect(b(todo(['a'], ['b'])).at('a', true).key('Enter').key('Enter').type('x').html).toBe(`${todo(['a'])}<p>${S16('x')}</p>${todo(['b'])}`);
  });
  it('空列表项回车退出列表', () => {
    expect(b('<ul><li>a</li></ul>').at('a', true).key('Enter').key('Enter').type('x').html).toBe(`<ul><li>a</li></ul><p>${S16('x')}</p>`);
  });
  it('行首退格取消待办、列表', () => {
    expect(b(todo(['a'], ['b', true], ['c'])).at('b').key('Backspace').html).toBe(`${todo(['a'])}<p>b</p>${todo(['c'])}`);
    expect(b('<ul><li>a</li></ul>').at('a').key('Backspace').html).toBe('<p>a</p>');
  });
  it('段首退格与上一条待办合并', () => {
    expect(b(`${todo(['a'])}<p>b</p>`).at('b').key('Backspace').html).toBe(todo(['ab']));
  });
  it('标题后回车回到正文', () => {
    expect(b('<p>t</p>').at('t').run({ type: 'heading', level: 1 }).at('t', true).key('Enter').type('x').html)
      .toBe(`<p htype="h1"><strong><span style="font-size: 24px;">t</span></strong></p><p>${S16('x')}</p>`);
  });
});

describe('列表与待办', () => {
  it('多段转为一个待办组，再切回', () => {
    const x = b('<p>a</p><p>b</p><p>c</p>').at('a', false, 'b').run({ type: 'todo' });
    expect(x.html).toBe(`${todo(['a'], ['b'])}<p>c</p>`);
    expect(x.run({ type: 'todo' }).html).toBe('<p>a</p><p>b</p><p>c</p>');
  });
  it('与前后同类合并', () => {
    expect(b(`${todo(['a', true])}<p>b</p>${todo(['c'])}`).at('b').run({ type: 'todo' }).html).toBe(todo(['a', true], ['b'], ['c']));
  });
  it('列表互转只影响选中项', () => {
    expect(b('<ul><li>a</li><li>b</li></ul>').at('b').run({ type: 'ordered' }).html)
      .toBe('<ul><li>a</li></ul><ol style="list-style-type: decimal;"><li>b</li></ol>');
  });
  it('Tab 暂不新建嵌套，Shift+Tab 可还原已有嵌套', () => {
    const src = todo(['a'], ['b'], ['c']);
    expect(b(src).at('b').key('Tab').html).toBe(src);
    expect(b(todo([`a${todo(['b'])}`], ['c'])).at('b').key('Tab', { shiftKey: true }).html).toBe(src);
  });
  it('父项改为段落后子项升级', () => {
    expect(b(todo([`a${todo(['b'])}`])).at('a').run({ type: 'todo' }).html).toBe(`<p>a</p>${todo(['b'])}`);
  });
  it('段落缩进限制在 0–5', () => {
    const x = b('<p>a</p>').at('a');
    for (let i = 0; i < 7; i++) x.key('Tab');
    expect(x.html).toBe('<p indent="5">a</p>');
    for (let i = 0; i < 7; i++) x.key('Tab', { shiftKey: true });
    expect(x.html).toBe('<p>a</p>');
  });
  it.each([
    ['- ', '<ul><li style="text-align: left;">X</li></ul>'], ['1. ', '<ol style="list-style-type: decimal;"><li style="text-align: left;">X</li></ol>'],
    ['[] ', '<vnote-todo><todo-item style="text-align: left;" done="false">X</todo-item></vnote-todo>'],
  ])('输入「%s」自动转换', (text, want) => {
    expect(b('').start().type(text + 'x').html).toBe(want.replace('X', S16('x')));
  });
  it('对齐只改选中的行', () => {
    expect(b('<p>a</p><p>b</p>').at('b').run({ type: 'align', value: 'center' }).html).toBe('<p>a</p><p style="text-align: center;">b</p>');
    expect(b(todo([`a${todo(['b'])}`])).at('b').run({ type: 'align', value: 'right' }).html)
      .toBe('<vnote-todo><todo-item done="false">a<vnote-todo><todo-item style="text-align: right;" done="false">b</todo-item></vnote-todo></todo-item></vnote-todo>');
  });
});

describe('文字格式', () => {
  const sel = (cmd: Command) => b(`<p>${S16('abc')}</p>`).at('b', false, 'b').run(cmd).html;
  it('颜色、高亮、字号、加粗等', () => {
    const wrap = (mid: string) => `<p>${S16('a' + mid + 'c')}</p>`;
    expect(sel({ type: 'color', value: 'red' })).toBe(wrap('<span vcolor="red">b</span>'));
    expect(sel({ type: 'highlight', value: 'yellow' })).toBe(wrap('<vnote-mark vcolor="yellow" type="1">b</vnote-mark>'));
    expect(sel({ type: 'underline' })).toBe(wrap('<span style="text-decoration: underline;">b</span>'));
    expect(sel({ type: 'strike' })).toBe(wrap('<span style="text-decoration: line-through;">b</span>'));
    expect(sel({ type: 'fontSize', px: 20 })).toBe(`<p>${S16('a')}<span style="font-size: 20px;">b</span>${S16('c')}</p>`);
    expect(sel({ type: 'bold' })).toBe(`<p>${S16('a')}<strong>${S16('b')}</strong>${S16('c')}</p>`);
  });
  it('取消颜色、清除格式', () => {
    const src = '<p htype="h2"><strong><span style="font-size: 20px;"><span vcolor="red">a</span></span></strong></p>';
    expect(b(src).at('a', false, 'a').run({ type: 'color', value: null }).html).toBe(src.replace('<span vcolor="red">a</span>', 'a'));
    expect(b(src).at('a').run({ type: 'clearFormat' }).html).toBe(`<p>${S16('a')}</p>`);
  });
  it('标题切换与取消', () => {
    const x = b(`<p>${S16('a')}</p>`).at('a').run({ type: 'heading', level: 3 });
    expect(x.html).toBe('<p htype="h3"><strong><span style="font-size: 18px;">a</span></strong></p>');
    expect(x.run({ type: 'heading', level: 0 }).html).toBe(`<p>${S16('a')}</p>`);
  });
  it('撤销重做', () => {
    const x = b('<p>a</p>').at('a').run({ type: 'todo' });
    expect(x.run({ type: 'undo' }).html).toBe('<p>a</p>');
    expect(x.run({ type: 'redo' }).html).toBe(todo(['a']));
  });
});

describe('官方快捷键对应的命令', () => {
  it('字母编号：新建、与数字互转、取消', () => {
    const x = b('<p>a</p>').at('a').run({ type: 'letter' });
    expect(x.html).toBe('<ol style="list-style-type: lower-alpha;"><li>a</li></ol>');
    expect(x.run({ type: 'letter' }).html).toBe('<p>a</p>');
    expect(b('<ol style="list-style-type: decimal;"><li>a</li><li>b</li></ol>').at('b').run({ type: 'letter' }).html).toBe('<ol style="list-style-type: lower-alpha;"><li>a</li><li>b</li></ol>');
  });
  it('分割线样式', () => {
    expect(b('<p>a</p>').at('a').run({ type: 'divider', style: 'smile' }).html).toContain('<vnote-divider vcolor="black" type="smile" size="1"></vnote-divider>');
  });
  it('勾选当前待办，选中多项时一起切换', () => {
    const x = b(todo(['a'], ['b'])).at('a').run({ type: 'toggleDone' });
    expect(x.html).toBe(todo(['a', true], ['b']));
    expect(x.run({ type: 'toggleDone' }).html).toBe(todo(['a'], ['b']));
    expect(b('<p>a</p>').at('a').run({ type: 'toggleDone' }).html).toBe('<p>a</p>');
  });
  it('高亮切换', () => {
    const x = b(`<p>${S16('a')}</p>`).at('a', false, 'a').run({ type: 'toggleHighlight' });
    expect(x.html).toContain('<vnote-mark vcolor="yellow" type="1">');
    expect(x.run({ type: 'toggleHighlight' }).html).toBe(`<p>${S16('a')}</p>`);
  });
});

describe('插入块', () => {
  const img = schema.nodes.image.create({ guid: 'g1', filename: 'a.png' });
  const tag = '<vnote-image guid="g1" filename="a.png"></vnote-image>';
  const insert = (x: Bench) => { insertBlock(img)(x.state, x.dispatch); return x; };
  it('图片插在行尾、行中、列表后', () => {
    expect(insert(b('<p>ab</p><p>c</p>').at('ab', true)).html).toBe(`<p>ab</p>${tag}<p>c</p>`);
    expect(insert(b('<p>ab</p>').at('b')).html).toBe(`<p>a</p>${tag}<p>b</p>`);
    expect(insert(b(todo(['a'])).at('a')).type('x').html).toBe(`${todo(['a'])}${tag}<p style="text-align: left;">${S16('x')}</p>`);
    expect(insert(b('')).type('x').html).toBe(`${tag}<p style="text-align: left;">${S16('x')}</p>`);
  });
  it('可选中并删除', () => {
    const x = b(`<p>a</p>${tag}`);
    x.dispatch(x.state.tr.setSelection(NodeSelection.create(x.state.doc, 3)));
    expect(x.key('Delete').html).toBe('<p>a</p>');
  });
  it('分割线', () => {
    expect(b('<p>a</p><p>b</p>').at('a', true).run({ type: 'divider' }).html)
      .toBe('<p>a</p><vnote-divider vcolor="black" type="line" size="1"></vnote-divider><p>b</p>');
  });
});

it('进入空行时带上该行原有格式', () => {
  const x = b('<p><span style="font-size: 20px;"><span vcolor="red"></span></span></p>');
  expect(fillStoredMarks(x.state)!.storedMarks!.length).toBe(2);
  expect(x.start().type('a').html).toBe('<p><span style="font-size: 20px;"><span vcolor="red">a</span></span></p>');
});
