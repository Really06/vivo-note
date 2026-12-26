// @vitest-environment jsdom
// @ts-ignore 未安装 @types/node
import { existsSync, readdirSync, readFileSync } from 'node:fs';
import { AllSelection, NodeSelection, TextSelection, type Selection } from 'prosemirror-state';
import { CellSelection } from 'prosemirror-tables';
import { EditorView } from 'prosemirror-view';
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { isLossless } from './compare';
import { createEditor, type Command, type EditorHandle } from './index';
import { parseHTML } from './parse';
import { schema } from './schema';
import { serialize } from './serialize';

beforeAll(() => { // jsdom 没有布局
  const rect = () => ({ left: 0, right: 0, top: 0, bottom: 0, width: 0, height: 0 });
  Object.assign(Range.prototype, { getClientRects: () => [rect()], getBoundingClientRect: rect });
  Object.assign(Element.prototype, { scrollIntoView: () => {} });
});

const NAME = 'TABLE_20261225_202212400_guid(abc)';
const table = (rows: string[][], name = NAME) =>
  `<vnote-table filename="${name}">${rows.map(r => `<table-tr>${r.map(c => `<table-td>${c}</table-td>`).join('')}</table-tr>`).join('')}</vnote-table>`;
const P = '<p style="text-align: left;"></p>';
const p = (s: string) => `<p style="text-align: left;"><span style="font-size: 16px;">${s}</span></p>`;

let ed: EditorHandle | undefined;
let view: EditorView;
function setup(html: string, opts: { readOnly?: boolean; newTable?: () => Promise<string> } = {}) {
  const el = document.body.appendChild(document.createElement('div'));
  const cb = { onChange: vi.fn(), onState: vi.fn(), resUrl: () => '', onPasteImage: vi.fn(), onOpenLink: vi.fn(), onLimit: vi.fn(), newTable: opts.newTable };
  const update = vi.spyOn(EditorView.prototype, 'updateState');
  const h = (ed = createEditor(el, cb));
  const res = h.load(html, { readOnly: !!opts.readOnly });
  view = update.mock.contexts[0] as unknown as EditorView;
  update.mockRestore();
  return { el, cb, h, res };
}
afterEach(() => { ed?.destroy(); document.body.innerHTML = ''; });

const posOf = (s: string) => {
  let at = -1;
  view.state.doc.descendants((n, pos) => { if (at < 0 && n.isText && n.text!.includes(s)) at = pos + n.text!.indexOf(s); });
  if (at < 0) throw new Error('找不到 ' + s);
  return at;
};
const select = (s: Selection) => view.dispatch(view.state.tr.setSelection(s));
const at = (s: string, end = false) => select(TextSelection.create(view.state.doc, posOf(s) + (end ? s.length : 0)));
const cells = (a: string, b: string) => select(CellSelection.create(view.state.doc, posOf(a) - 2, posOf(b) - 2));
const key = (k: string, mod: object = {}) => {
  const e = new KeyboardEvent('keydown', { key: k, ...mod });
  return !!view.someProp('handleKeyDown', f => f(view, e));
};
const type = (s: string) => view.dispatch(view.state.tr.insertText(s));
const cellNow = () => { const { $from } = view.state.selection; return $from.node(-1).textContent; };
const run = (t: Command['type']) => ed!.run({ type: t } as Command);
function fire(kind: string, clipboard: Record<string, string>, files: File[] = []) {
  const store = { ...clipboard };
  const e = new Event(kind, { bubbles: true, cancelable: true });
  Object.assign(e, { clipboardData: { files, getData: (k: string) => store[k] ?? '', setData: (k: string, v: string) => { store[k] = v; }, clearData: () => {} } });
  view.dom.dispatchEvent(e);
  return store;
}
const settle = () => new Promise(r => setTimeout(r, 5));

describe('表格往返', () => {
  const good: Record<string, string> = {
    官方写法: table([['a', 'b'], ['', '&lt;c&gt;']]),
    多行单元格: table([['<p>a</p><p>b</p>', '<p>c</p>'], ['<p></p>', '']]),
    无文件名: '<vnote-table><table-tr><table-td><p>1</p></table-td></table-tr></vnote-table>',
    空文件名: table([['a']], ''),
    裸文字夹段落: table([['a<p>b</p>', '<p>a</p>b<p>c</p>']]),
    未知属性: '<vnote-table filename="x" copy="1" style="width: 1px;"><table-tr h="2"><table-td w="3" style="color: red;"><p style="text-align: center;" k="1">a</p></table-td></table-tr></vnote-table>',
    行内格式: table([['<strong>a</strong><span vcolor="red">b</span>', '<p><span style="font-size: 16px;"></span></p>', 'a<br>b', '<br>']]),
    空白: table([[' ', '&nbsp;', 'a b ']]),
  };
  for (const [name, html] of Object.entries(good)) it(name, () => {
    const doc = parseHTML(html), out = serialize(doc);
    doc.check();
    expect(doc.firstChild!.type.name).toBe('table');
    expect(isLossless(html, out)).toBe(true);
    expect(serialize(parseHTML(out))).toBe(out);
  });
  it('官方写法逐字相同', () => {
    for (const k of ['官方写法', '多行单元格', '无文件名', '空文件名', '裸文字夹段落']) expect(serialize(parseHTML(good[k]))).toBe(good[k]);
  });
  it.each([
    ['行列不齐', '<vnote-table><table-tr><table-td>a</table-td></table-tr><table-tr></table-tr></vnote-table>'],
    ['合并单元格', '<vnote-table><table-tr><table-td colspan="2">a</table-td></table-tr></vnote-table>'],
    ['单元格里有图片', table([['<vnote-image filename="a"></vnote-image>']])],
    ['单元格里有列表', table([['<ul><li>a</li></ul>']])],
    ['单元格里有未知标签', table([['<p>a<vnote-new></vnote-new></p>']])],
    ['行以外的内容', '<vnote-table><table-head></table-head><table-tr><table-td>a</table-td></table-tr></vnote-table>'],
    ['标签间有空白', '<vnote-table> <table-tr><table-td>a</table-td></table-tr></vnote-table>'],
    ['空表格', '<vnote-table filename="x"></vnote-table>'],
  ])('%s：保持只读原样', (_n, html) => {
    const doc = parseHTML(html);
    expect(doc.firstChild!.type.name).toBe('raw');
    expect(isLossless(html, serialize(doc))).toBe(true);
  });

  const env = (globalThis as any).process.env, dir = (env.LOCALAPPDATA ?? '') + '/VivoNote/corpus';
  const files: string[] = existsSync(dir) ? readdirSync(dir) : [];
  it.skipIf(!files.length)('真实语料里的表格都可编辑，改动后其余内容不变', () => {
    let total = 0, editable = 0, notes = 0, kept = 0;
    for (const f of files) {
      const html = readFileSync(dir + '/' + f, 'utf8');
      if (!html.includes('<vnote-table')) continue;
      const doc = parseHTML(html);
      notes++;
      total += html.split('<vnote-table').length - 1;
      let first = -1;
      doc.forEach((n, pos) => { if (n.type.name === 'table') { editable++; if (first < 0) first = pos; } });
      setup(html);
      const before = view.state.doc;
      select(TextSelection.near(before.resolve(first + 1)));
      type('测'); run('undo');
      if (!ed!.isDirty() && ed!.getHTML() === html) kept++;
      ed!.destroy();
    }
    console.log(`语料表格 ${total} 张，可编辑 ${editable}，改动后撤销一致的笔记 ${kept}`);
    expect(editable).toBe(total);
    expect(kept).toBe(notes);
  });
});

describe('表格编辑', () => {
  const two = table([['a1', 'b1'], ['a2', 'b2']]);
  it('插入：光标进入第一格，后面留有空行', () => {
    const { h } = setup('');
    h.run({ type: 'insertTable', rows: 2, cols: 2, filename: NAME });
    expect(h.getHTML()).toBe(table([['', ''], ['', '']]) + P);
    expect(h.state().inTable).toBe(true);
    type('x');
    expect(h.getHTML()).toBe(table([['x', ''], ['', '']]) + P);
    h.run({ type: 'insertTable', rows: 1, cols: 1, filename: 'n' }); // 表格里不能再插表格
    expect(h.getHTML()).not.toContain('"n"');
  });
  it('在文字中间插入；尺寸越界时提示', () => {
    const { h, cb } = setup('<p>ab</p><vnote-image filename="i"></vnote-image>');
    at('b');
    h.run({ type: 'insertTable', rows: 41, cols: 1, filename: NAME });
    expect(cb.onLimit).toHaveBeenCalledTimes(1);
    expect(h.isDirty()).toBe(false);
    h.run({ type: 'insertTable', rows: 1, cols: 1, filename: NAME });
    expect(h.getHTML()).toBe(`<p>a</p>${table([['']])}<p>b</p><vnote-image filename="i"></vnote-image>`);
  });
  it('增删行列', () => {
    const { h } = setup(two + '<p></p>');
    at('b1');
    run('addRowBefore'); run('addColAfter');
    expect(h.getHTML()).toBe(table([['', '', ''], ['a1', 'b1', ''], ['a2', 'b2', '']]) + '<p></p>');
    run('deleteCol'); run('addRowAfter');
    at('a1'); run('addColBefore');
    run('deleteRow');
    expect(h.getHTML()).toBe(table([['', '', ''], ['', '', ''], ['', 'a2', '']]) + '<p></p>');
    run('undo');
    expect(h.getHTML()).toContain('a1');
  });
  it('删到最后一行、一列时整张删除；只有表格的笔记剩一个空行', () => {
    const { h } = setup(table([['x', 'y']]));
    at('x'); run('deleteRow');
    expect(h.getHTML()).toBe(P);
    h.load(table([['x'], ['y']]) + '<p>z</p>', { readOnly: false });
    at('x'); run('deleteCol');
    expect(h.getHTML()).toBe('<p>z</p>');
    h.load(two + '<p>z</p>', { readOnly: false });
    at('a2'); run('deleteTable');
    expect(h.getHTML()).toBe('<p>z</p>');
  });
  it('Tab 移动，最后一格新增一行，40 行为止', () => {
    const { h, cb } = setup(two + '<p></p>');
    at('b1');
    key('Tab'); expect(cellNow()).toBe('a2');
    key('Tab', { shiftKey: true }); expect(cellNow()).toBe('b1');
    at('b2'); key('Tab'); type('n');
    expect(h.getHTML()).toBe(table([['a1', 'b1'], ['a2', 'b2'], ['n', '']]) + '<p></p>');
    h.load(table(Array.from({ length: 40 }, (_, i) => ['r' + i])) + '<p></p>', { readOnly: false });
    at('r39');
    expect(key('Tab')).toBe(true);
    expect(cellNow()).toBe('r39');
    expect(h.isDirty()).toBe(false);
    expect(cb.onLimit).toHaveBeenCalledWith('表格最多 40 行');
  });
  it('最多 12 列', () => {
    const { h, cb } = setup(table([Array.from({ length: 12 }, (_, i) => 'c' + i)]));
    at('c0'); run('addColAfter');
    expect(h.isDirty()).toBe(false);
    expect(cb.onLimit).toHaveBeenCalledWith('表格最多 12 列');
  });
  it('单元格 200 字，空白不算；超出的旧内容可以改小', () => {
    const { h, cb } = setup(table([['字'.repeat(199), 'x'.repeat(205)]]));
    at('字'); type(' 一');
    expect(cb.onLimit).not.toHaveBeenCalled();
    type('二');
    expect(cb.onLimit).toHaveBeenCalledWith('每个单元格最多 200 字');
    expect(h.getHTML()).not.toContain('二');
    at('x'); const from = view.state.selection.from;
    view.dispatch(view.state.tr.delete(from, from + 1));
    expect(h.getHTML()).toContain(`>${'x'.repeat(204)}<`);
    run('undo');
    expect(h.getHTML()).toContain('x'.repeat(205));
  });
  it('回车换行：多行各包一个 p，合回一行后恢复裸文字', () => {
    const { h } = setup(table([['ab', '']]));
    at('b'); key('Enter');
    expect(h.getHTML()).toBe(table([['<p>a</p><p>b</p>', '']]));
    expect(isLossless(h.getHTML(), serialize(parseHTML(h.getHTML())))).toBe(true);
    at('b', true); key('Enter');
    expect(h.getHTML()).toBe(table([['<p>a</p><p>b</p><p></p>', '']]));
    key('Backspace'); at('b'); key('Backspace');
    expect(h.getHTML()).toBe(table([['ab', '']]));
  });
  it('单元格边缘的退格、删除不越界', () => {
    const { h } = setup('<p>x</p>' + two + '<p>y</p>');
    at('a1'); expect(key('Backspace')).toBe(true);
    at('b1'); expect(key('Backspace')).toBe(true);
    at('b2', true); expect(key('Delete')).toBe(true);
    expect(h.isDirty()).toBe(false);
  });
  it('从表格后面退格：先选中再删除', () => {
    const { h } = setup(two + '<p>y</p>');
    at('y'); key('Backspace');
    expect(view.state.selection).toBeInstanceOf(NodeSelection);
    expect(h.getHTML()).toContain('a1');
    key('Backspace');
    expect(h.getHTML()).toBe('<p>y</p>');
  });
  it('选中全部格子：有字时清空，已空时删除整张', () => {
    const { h } = setup(two + '<p>y</p>');
    cells('a1', 'b2');
    key('Backspace');
    expect(h.getHTML()).toBe(table([['', ''], ['', '']]) + '<p>y</p>');
    select(CellSelection.create(view.state.doc, 2, view.state.doc.child(0).nodeSize - 6));
    key('Delete');
    expect(h.getHTML()).toBe('<p>y</p>');
  });
  it('全选删除、跨表格边界删除后结构仍有效', () => {
    const { h } = setup('<p>x1</p>' + two + '<p>y1</p>');
    select(TextSelection.create(view.state.doc, posOf('x1') + 1, posOf('b1') + 1));
    key('Backspace');
    view.state.doc.check();
    const doc = parseHTML(h.getHTML());
    expect(isLossless(h.getHTML(), serialize(doc))).toBe(true);
    expect(h.getHTML()).toContain('b2');
    expect(h.getHTML()).not.toContain('a1');
    select(new AllSelection(view.state.doc)); key('Backspace');
    expect(view.state.doc.textContent).toBe('');
  });
  it('方向键走出首尾的表格时补空行', () => {
    const { h } = setup(two);
    view.endOfTextblock = () => true;
    at('b2'); key('ArrowDown'); type('下');
    expect(h.getHTML()).toBe(two + '<p style="text-align: left;"><span style="font-size: 16px;">下</span></p>');
    at('a1'); key('ArrowUp'); type('上');
    expect(h.getHTML()).toMatch(/^<p.*上.*<\/p><vnote-table/);
    at('a1'); key('ArrowDown'); expect(cellNow()).toBe('a2');
  });
  it('不允许的命令在表格内不生效', () => {
    const { h } = setup(two + '<p>y</p>');
    for (const go of [() => at('a1'), () => cells('a1', 'b1')]) {
      go();
      for (const t of ['bold', 'italic', 'underline', 'strike', 'bullet', 'ordered', 'todo', 'divider', 'clearFormat', 'toggleHighlight', 'toggleDone'] as const) run(t);
      h.run({ type: 'heading', level: 1 }); h.run({ type: 'align', value: 'center' }); h.run({ type: 'indent', delta: 1 });
      h.run({ type: 'fontSize', px: 20 }); h.run({ type: 'color', value: 'red' }); h.run({ type: 'copyFormat' }); h.run({ type: 'pasteFormat' });
    }
    type('- ');
    expect(h.getHTML()).not.toMatch(/<(ul|strong|span|vnote-mark|vnote-divider)/);
  });
  it('选区跨过表格时格式只作用于表格以外', () => {
    const { h } = setup('<p>x</p>' + two + '<p>y</p>');
    select(new AllSelection(view.state.doc));
    run('bold');
    expect(h.getHTML()).toBe(`<p><strong>x</strong></p>${two}<p><strong>y</strong></p>`);
    select(TextSelection.create(view.state.doc, posOf('x'), posOf('b2') + 1));
    h.run({ type: 'color', value: 'red' });
    h.run({ type: 'align', value: 'center' });
    expect(h.getHTML()).toContain(two);
    h.run({ type: 'todo' });
    expect(h.getHTML()).toContain(two);
  });
  it('插入图片时放到表格后面', () => {
    const { h } = setup(two + '<p>y</p>');
    at('a1'); h.insertImage('i.png');
    expect(h.getHTML()).toBe(two + '<vnote-image filename="i.png"></vnote-image><p>y</p>');
  });
  it('操作按钮只在可编辑且光标在表格内时出现', () => {
    const { h, el } = setup(two + '<p>y</p>');
    at('y'); expect(el.querySelector('.vn-table-tools')).toBeNull();
    at('b1');
    el.querySelector<HTMLElement>('[data-cmd="deleteCol"]')!.click();
    expect(h.getHTML()).toBe(table([['a1'], ['a2']]) + '<p>y</p>');
    expect(el.querySelectorAll('.vn-table-tools button').length).toBe(7);
    h.setReadOnly(true);
    expect(el.querySelector('.vn-table-tools')).toBeNull();
    const html = h.getHTML();
    run('deleteTable');
    expect(h.getHTML()).toBe(html);
  });
  it('查找覆盖单元格；替换超过字数上限时不生效', () => {
    const { h, el, cb } = setup(table([['苹果', '<p>大</p><p>苹果</p>']]) + '<p>苹果</p>');
    h.find('苹果', true);
    expect(el.querySelectorAll('.vn-find').length).toBe(3);
    expect(el.querySelectorAll('.vn-table .vn-find').length).toBe(2);
    expect(h.replace('梨', false)).toBe(1);
    expect(h.getHTML()).toContain('<table-td>梨</table-td>');
    expect(h.replace('x'.repeat(201), true)).toBe(0);
    expect(cb.onLimit).toHaveBeenCalled();
    expect(h.textLength()).toBe(6);
  });
});

describe('表格粘贴与复制', () => {
  const two = table([['a1', 'b1'], ['a2', 'b2']]);
  const web = '<table><tr><th>h1</th><th colspan="2">h2</th></tr><tr><td rowspan="2">x<br>y</td><td><b>1</b></td><td>2</td></tr><tr><td>3</td><td>&nbsp;</td></tr></table>';
  it('外部表格成为可编辑表格，合并的格子拆开', async () => {
    const newTable = vi.fn(async () => NAME);
    const { h } = setup('', { newTable });
    fire('paste', { 'text/html': web, 'text/plain': 'h1\th2' });
    await settle();
    expect(newTable).toHaveBeenCalledTimes(1);
    expect(h.getHTML()).toBe(table([['h1', 'h2', ''], ['<p>x</p><p>y</p>', '1', '2'], ['', '3', '&nbsp;']]) + P);
    expect(isLossless(h.getHTML(), serialize(parseHTML(h.getHTML())))).toBe(true);
  });
  it('与前后文字一起粘贴', async () => {
    let n = 0;
    const { h } = setup('', { newTable: async () => 't' + n++ });
    fire('paste', { 'text/html': '<p>前</p><table><tr><td>1</td><td>2</td></tr></table><table><tr><td>3</td><td>4</td></tr></table>' });
    await settle();
    expect(h.getHTML()).toBe(p('前') + table([['1', '2']], 't0') + table([['3', '4']], 't1') + P);
  });
  it('超出上限、取不到 filename 或没有接口时成为文字行', async () => {
    const newTable = vi.fn(async (): Promise<string> => { throw new Error(); });
    const { h, cb } = setup('', { newTable });
    const wide = `<table><tr>${'<td>1</td>'.repeat(13)}</tr></table>`;
    fire('paste', { 'text/html': wide });
    expect(newTable).not.toHaveBeenCalled();
    expect(h.getHTML()).toBe(p(Array(13).fill('1').join(' | ')));
    h.load('', { readOnly: false });
    fire('paste', { 'text/html': '<table><tr><td>1</td><td>2</td></tr></table>' });
    await settle();
    expect(h.getHTML()).toBe(p('1 | 2'));
    expect(cb.onLimit).toHaveBeenCalledTimes(1);
    ed!.destroy();
    const b = setup('');
    fire('paste', { 'text/html': '<table><tr><td>1</td><td>2</td></tr></table>' });
    expect(b.h.getHTML()).toBe(p('1 | 2'));
  });
  it('等待 filename 时换了笔记则不粘贴', async () => {
    let done!: (s: string) => void;
    const { h } = setup('', { newTable: () => new Promise(r => { done = r; }) });
    fire('paste', { 'text/html': web });
    h.load('<p>另一条</p>', { readOnly: false });
    done(NAME); await settle();
    expect(h.getHTML()).toBe('<p>另一条</p>');
  });
  it('复制整张表格再粘贴，换用新的 filename', async () => {
    const { h } = setup('<p>x</p>' + two + '<p>y</p>', { newTable: async () => 'new' });
    select(new AllSelection(view.state.doc));
    const data = fire('copy', {});
    expect(data['text/plain']).toBe('x\na1\tb1\na2\tb2\ny');
    expect(data['text/html']).toContain('border-collapse: collapse');
    h.load('<p></p>', { readOnly: false });
    fire('paste', data); await settle();
    expect(h.getHTML()).toContain(two.replace(NAME, 'new'));
    expect(h.getHTML()).not.toContain(NAME);
  });
  it('复制几个格子：外部得到表格，粘贴到别的格子逐格填入并扩大表格', async () => {
    const { h, cb } = setup(two + '<p>y</p>', { newTable: async () => 'new' });
    cells('a1', 'b1');
    const data = fire('copy', {});
    expect(data['text/plain']).toBe('a1\tb1');
    expect(data['text/html']).toMatch(/<table[^>]*><tbody><tr><td[^>]*>.*a1.*<\/td><td[^>]*>.*b1/);
    expect(h.selectedText()).toBe('a1\tb1');
    at('b2'); fire('paste', data);
    expect(h.getHTML()).toBe(table([['a1', 'b1', ''], ['a2', 'a1', 'b1']]) + '<p>y</p>');
    expect(cb.onLimit).not.toHaveBeenCalled();
    at('y', true); fire('paste', data); await settle();
    expect(h.getHTML()).toContain(table([['a1', 'b1']], 'new'));
  });
  it('单元格里粘贴外部表格；放不下时不改动', () => {
    const { h, cb } = setup(two);
    at('a2');
    fire('paste', { 'text/html': web });
    expect(h.getHTML()).toBe(table([['a1', 'b1', ''], ['h1', 'h2', ''], ['<p>x</p><p>y</p>', '1', '2'], ['', '3', '&nbsp;']]));
    h.load(two, { readOnly: false });
    at('b1');
    fire('paste', { 'text/html': `<table><tr>${'<td>1</td>'.repeat(12)}</tr></table>` });
    expect(h.isDirty()).toBe(false);
    expect(cb.onLimit).toHaveBeenCalledTimes(1);
  });
  it('单元格里粘贴多行文字，去掉格式，超出 200 字截断', () => {
    const { h, cb } = setup(two);
    at('a1', true);
    fire('paste', { 'text/html': '<h1>x</h1><ul><li><b>y</b></li></ul>', 'text/plain': 'x\r\ny\r\n' });
    expect(h.getHTML()).toBe(table([['<p>a1x</p><p>y</p>', 'b1'], ['a2', 'b2']]));
    cells('b1', 'b2');
    fire('paste', { 'text/plain': '字'.repeat(300) });
    expect(h.getHTML()).toBe(table([['<p>a1x</p><p>y</p>', '字'.repeat(200)], ['a2', 'b2']]));
    expect(cb.onLimit).toHaveBeenCalledTimes(1);
  });
  it('单元格里不接受图片', () => {
    const { cb } = setup(two);
    at('a1');
    fire('paste', {}, [new File(['x'], 'a.png', { type: 'image/png' })]);
    expect(cb.onPasteImage).not.toHaveBeenCalled();
    expect(cb.onLimit).toHaveBeenCalled();
  });
  it('单元格文字复制到正文是普通段落', () => {
    const { h } = setup(table([['<p>k1</p><p>k2</p>']]) + '<p></p>');
    select(TextSelection.create(view.state.doc, posOf('k1'), posOf('k2') + 2));
    const data = fire('copy', {});
    expect(data['text/plain']).toBe('k1\nk2');
    select(TextSelection.atEnd(view.state.doc));
    fire('paste', data);
    expect(h.getHTML()).toMatch(/<\/vnote-table><p.*k1.*<\/p><p.*k2.*<\/p>$/);
    expect(view.state.doc.childCount).toBe(3);
  });
  it('剪切格子只清空文字', () => {
    const { h } = setup(two);
    cells('a1', 'a2'); fire('cut', {});
    expect(h.getHTML()).toBe(table([['', 'b1'], ['', 'b2']]));
  });
});

it('结构定义中表格不能嵌套', () => {
  expect(() => schema.nodes.table_cell.create(null, schema.nodes.table.create()).check()).toThrow();
});
