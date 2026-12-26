// 编辑命令、按键与输入规则。
import { baseKeymap, chainCommands, createParagraphNear, toggleMark } from 'prosemirror-commands';
import { redo, undo } from 'prosemirror-history';
import { InputRule, inputRules, undoInputRule } from 'prosemirror-inputrules';
import { keymap } from 'prosemirror-keymap';
import type { Attrs, Mark, MarkType, Node, ResolvedPos } from 'prosemirror-model';
import { NodeSelection, Plugin, TextSelection, type Command as PMCommand, type EditorState, type Transaction } from 'prosemirror-state';
import { editLines, indentLines, setHeading, toParagraph, toggleList, type ListKind } from './lines';
import { DEFAULT_SIZE, emptyMarks, marksJSON, schema, sizeMark } from './schema';
import { outsideTable } from './table';
import type { Command } from './index';

const { nodes: N, marks: M } = schema;

/** 把「改 tr、返回是否适用」的函数包装成 ProseMirror 命令。 */
const command = (fn: (tr: Transaction, state: EditorState) => boolean): PMCommand => (state, dispatch) => {
  const tr = state.tr;
  if (!fn(tr, state)) return false;
  dispatch?.(tr.scrollIntoView());
  return true;
};

const itemDepth = ($p: ResolvedPos) => ($p.parent.type === N.item_text ? $p.depth - 1 : 0);

/** 当前输入会带上的标记。 */
export function activeMarks(state: EditorState): readonly Mark[] {
  const { $from, empty } = state.selection;
  if (!empty) return $from.nodeAfter?.marks ?? $from.marks();
  if (state.storedMarks) return state.storedMarks;
  return $from.parent.isTextblock && !$from.parent.content.size ? emptyMarks($from.parent) : $from.marks();
}

function setMark(type: MarkType, attrs: Attrs | null): PMCommand {
  return command((tr, state) => {
    const { from, to, empty } = state.selection;
    if (empty) {
      const marks = activeMarks(state);
      tr.setStoredMarks(attrs ? type.create(attrs).addToSet(marks) : type.removeFromSet(marks));
    } else if (attrs) tr.addMark(from, to, type.create(attrs));
    else tr.removeMark(from, to, type);
    return true;
  });
}

/** 清除文字格式，恢复 16px 正文；链接和录音关联不是格式，保留。没有选区时作用于当前行。 */
const clearFormat = command((tr, state) => {
  let { from, to } = state.selection;
  const { $from, empty } = state.selection;
  if (empty && $from.parent.isTextblock) { from = $from.start(); to = $from.end(); }
  tr.doc.nodesBetween(from, to, (n, pos) => { if (n.type === N.paragraph && n.attrs.htype) tr.setNodeAttribute(pos, 'htype', null); });
  for (const m of [M.strong, M.em, M.underline, M.strike, M.color, M.highlight, M.span_extra]) tr.removeMark(from, to, m);
  tr.addMark(from, to, sizeMark(DEFAULT_SIZE));
  if (empty) tr.setStoredMarks([sizeMark(DEFAULT_SIZE)]);
  return true;
});

const heading = (level: 0 | 1 | 2 | 3) => command(tr => editLines(tr, lines => {
  for (const l of lines) if (l.selected) setHeading(l, level);
  return true;
}));

const align = (value: string) => command((tr, state) => {
  const { from, to } = state.selection;
  state.doc.nodesBetween(from, to, (n, pos) => {
    // 列表项只看它自己那一行是否被选中，不波及父级
    const own = n.type === N.paragraph || (n.type === N.list_item || n.type === N.todo_item) && from <= pos + 1 + n.child(0).nodeSize;
    if (own && n.attrs.align !== value) tr.setNodeAttribute(pos, 'align', value);
  });
  return tr.docChanged;
});

/** 在光标处插入独立的块（图片、分割线），并保证后面有可以继续输入的行。 */
export const insertBlock = (block: Node) => command(tr => {
  if (!tr.selection.empty && !(tr.selection instanceof NodeSelection)) tr.deleteSelection();
  const { $from, to } = tr.selection;
  let pos: number;
  if ($from.depth === 1 && $from.parent.type === N.paragraph) {
    if (!$from.parent.content.size) {
      pos = $from.before();
      const hasNext = $from.index(0) + 1 < tr.doc.childCount;
      if (hasNext) tr.replaceWith(pos, $from.after(), block);
      else tr.insert(pos, block);
    } else {
      if ($from.parentOffset === 0) pos = $from.before();
      else if ($from.parentOffset === $from.parent.content.size) pos = $from.after();
      else { tr.split($from.pos); pos = $from.pos + 1; }
      tr.insert(pos, block);
    }
  } else {
    pos = $from.depth ? $from.after(1) : to;
    tr.insert(pos, block);
  }
  const after = pos + block.nodeSize;
  if (!tr.doc.resolve(after).nodeAfter) tr.insert(after, N.paragraph.create({ align: 'left' }));
  const next = tr.doc.resolve(after).nodeAfter!;
  tr.setSelection(next.isAtom ? NodeSelection.create(tr.doc, pos) : TextSelection.near(tr.doc.resolve(after), 1));
  return true;
});

const list = (kind: ListKind) => command(tr => toggleList(tr, kind));

/** 字母编号：已经是字母编号则取消，数字编号则改成字母。 */
const letterList: PMCommand = (state, dispatch) => command(tr => {
  const lists = () => {
    const out: [number, Node][] = [];
    tr.doc.nodesBetween(tr.selection.from, tr.selection.to, (n, pos) => { if (n.type === N.ordered_list) out.push([pos, n]); });
    return out;
  };
  const isLetter = (n: Node) => n.attrs.extra?.style['list-style-type'] === 'lower-alpha';
  const now = lists();
  if (!now.length || now.every(([, n]) => isLetter(n))) toggleList(tr, 'ordered');
  for (const [pos, n] of lists()) tr.setNodeAttribute(pos, 'extra', { attrs: n.attrs.extra?.attrs ?? {}, style: { ...n.attrs.extra?.style, 'list-style-type': 'lower-alpha' } });
  return tr.docChanged;
})(state, dispatch);

const leaveList = command(tr => {
  const depth = itemDepth(tr.selection.$from);
  if (!depth) return false;
  if (depth > 2) return indentLines(tr, -1);
  return editLines(tr, lines => { lines.filter(l => l.selected).forEach(toParagraph); return true; });
});

/** 回车：空的列表项退出列表；否则拆行，新行沿用字号颜色，标题之后回到正文，新待办未勾选。 */
const enter: PMCommand = (state, dispatch) => {
  const { $from, empty } = state.selection;
  if (state.selection instanceof NodeSelection || !$from.parent.isTextblock) return false;
  if (empty && itemDepth($from) && !$from.parent.content.size) return leaveList(state, dispatch);
  return command((tr, s) => {
    let marks = activeMarks(s).filter(m => ![M.link, M.wrap, M.span_extra].includes(m.type));
    if (!empty) tr.deleteSelection();
    const $pos = tr.selection.$from, line = $pos.parent, item = itemDepth($pos);
    const atStart = $pos.parentOffset === 0, atEnd = $pos.parentOffset === line.content.size;
    const heading = !!line.attrs.htype;
    if (heading && atEnd) marks = [sizeMark(DEFAULT_SIZE)];
    const next = { ...line.attrs, empty: atEnd ? marksJSON(marks) : null };
    if (heading && atEnd) Object.assign(next, { htype: null, extra: null });

    if (item) {
      const node = $pos.node(item), itemPos = $pos.before(item);
      const second = 'done' in node.attrs ? { ...node.attrs, done: atStart && !atEnd ? node.attrs.done : 'false' } : node.attrs;
      tr.split($pos.pos, 2, [{ type: node.type, attrs: second }, { type: line.type, attrs: next }]);
      if (atStart && !atEnd && 'done' in node.attrs) tr.setNodeAttribute(itemPos, 'done', 'false');
    } else tr.split($pos.pos, 1, [{ type: line.type, attrs: next }]);

    if (atStart && !atEnd) { // 在行首回车：上面多出一个空行，原行不变
      const above = $pos.before();
      if (heading) tr.setNodeAttribute(above, 'htype', null);
      tr.setNodeAttribute(above, 'empty', marksJSON(heading ? [sizeMark(DEFAULT_SIZE)] : marks));
    }
    if (atEnd) tr.setStoredMarks(marks);
    return true;
  })(state, dispatch);
};

/** 行首退格：依次取消列表、缩进、空标题；都没有才与上一行合并。 */
const backspace: PMCommand = (state, dispatch) => {
  const { $from, empty } = state.selection;
  if (!empty || !$from.parent.isTextblock || $from.parentOffset) return false;
  if (itemDepth($from)) return leaveList(state, dispatch);
  if ($from.parent.attrs.indent) return command(tr => indentLines(tr, -1))(state, dispatch);
  if ($from.parent.attrs.htype && !$from.parent.content.size) return heading(0)(state, dispatch);
  return false;
};

// —— 格式刷 ——
const FORMAT_MARKS = [M.strong, M.em, M.underline, M.strike, M.color, M.highlight, M.font_size];
export interface Format { marks: Mark[]; block: { htype: string | null; align: string } | null }

/** 取光标处的文字格式；在普通段落中还包括标题级别和对齐。 */
export function readFormat(state: EditorState): Format {
  const p = state.selection.$from.parent;
  return {
    marks: activeMarks(state).filter(m => FORMAT_MARKS.includes(m.type)),
    block: p.type === N.paragraph ? { htype: p.attrs.htype, align: p.attrs.align ?? 'left' } : null,
  };
}

/** 把格式套到选区；没有选区时套到当前行。 */
export const applyFormat = (f: Format) => outsideTable(command((tr, state) => {
  const { $from, empty } = state.selection;
  if (!$from.parent.isTextblock && empty) return false;
  if (f.block) editLines(tr, lines => {
    for (const l of lines) if (l.selected && !l.path.length) {
      if ((l.attrs.htype ?? null) !== f.block!.htype) setHeading(l, (Number(f.block!.htype?.[1]) || 0) as 0 | 1 | 2 | 3);
      l.attrs = { ...l.attrs, align: f.block!.align };
    }
    return true;
  });
  let { from, to } = tr.selection;
  if (empty) { const $p = tr.doc.resolve(from); from = $p.start(); to = $p.end(); }
  for (const t of FORMAT_MARKS) tr.removeMark(from, to, t);
  for (const m of f.marks) tr.addMark(from, to, m);
  if (empty) tr.setStoredMarks(f.marks);
  return true;
}));

/** 勾选选中的待办；全部已勾选时改为取消。 */
const toggleDone = command((tr, state) => {
  const items: [number, boolean][] = [];
  const { from, to } = state.selection;
  state.doc.nodesBetween(from, to, (n, pos) => {
    if (n.type === N.todo_item && from <= pos + 1 + n.child(0).nodeSize) items.push([pos, n.attrs.done === 'true']);
  });
  const done = items.some(([, d]) => !d);
  for (const [pos] of items) tr.setNodeAttribute(pos, 'done', String(done));
  return items.length > 0;
});

const toggleHighlight: PMCommand = (state, dispatch) =>
  toCommand({ type: 'highlight', value: activeMarks(state).some(m => m.type === M.highlight) ? null : 'yellow' })(state, dispatch);

export function toCommand(cmd: Command): PMCommand {
  return cmd.type === 'undo' || cmd.type === 'redo' ? build(cmd) : outsideTable(build(cmd));
}

function build(cmd: Command): PMCommand {
  switch (cmd.type) {
    case 'undo': return undo;
    case 'redo': return redo;
    case 'bold': return toggleMark(M.strong);
    case 'italic': return toggleMark(M.em);
    case 'underline': return toggleMark(M.underline);
    case 'strike': return toggleMark(M.strike);
    case 'bullet': case 'ordered': case 'todo': return list(cmd.type);
    case 'letter': return letterList;
    case 'divider': return insertBlock(N.divider.create({ extra: { attrs: { vcolor: 'black', type: cmd.style ?? 'line', size: '1' }, style: {} } }));
    case 'clearFormat': return clearFormat;
    case 'toggleDone': return toggleDone;
    case 'toggleHighlight': return toggleHighlight;
    case 'copyFormat': case 'pasteFormat': return () => false; // 需要记住格式，由 index.ts 处理
    case 'heading': return heading(cmd.level);
    case 'align': return align(cmd.value);
    case 'indent': return command(tr => indentLines(tr, cmd.delta));
    case 'fontSize': return setMark(M.font_size, { size: `${cmd.px}px` });
    case 'color': return setMark(M.color, cmd.value ? { vcolor: cmd.value } : null);
    case 'highlight': return setMark(M.highlight, cmd.value ? { vcolor: cmd.value, extra: { attrs: { type: '1' }, style: {} } } : null);
    default: return () => false; // 表格命令见 table.ts
  }
}

const listRule = (re: RegExp, kind: ListKind) => new InputRule(re, (state, _m, start, end) => {
  const { parent } = state.selection.$from;
  if (parent.type !== N.paragraph && !(kind === 'todo' && parent.type === N.item_text) || parent.attrs.htype) return null;
  const marks = activeMarks(state);
  const tr = state.tr.delete(start, end);
  if (!toggleList(tr, kind)) return null;
  return tr.setStoredMarks(marks);
});

/** 光标进入空行时，让接下来的输入带上该行应有的字号等格式。 */
export function fillStoredMarks(state: EditorState): Transaction | null {
  const { $from, empty } = state.selection;
  if (state.storedMarks || !empty || !$from.parent.isTextblock || $from.parent.content.size) return null;
  return state.tr.setStoredMarks(emptyMarks($from.parent)).setMeta('addToHistory', false);
}

const always = (cmd: PMCommand): PMCommand => (state, dispatch) => { cmd(state, dispatch); return true; };

export function editingPlugins(): Plugin[] {
  const run = (c: Command) => toCommand(c);
  const enterKey = chainCommands(enter, createParagraphNear, baseKeymap.Enter);
  return [
    inputRules({ rules: [
      listRule(/^[-*]\s$/, 'bullet'), listRule(/^1[.、]\s$/, 'ordered'), listRule(/^(?:\[ ?\]|【】)\s$/, 'todo'),
    ] }),
    keymap({
      // 带 Ctrl/Alt 的快捷键可由用户修改，统一在 main.ts 按 keys.ts 分派
      Tab: always(run({ type: 'indent', delta: 1 })), 'Shift-Tab': always(run({ type: 'indent', delta: -1 })),
      Enter: enterKey, 'Shift-Enter': enterKey,
      Backspace: chainCommands(undoInputRule, backspace),
    }),
    keymap(baseKeymap),
    new Plugin({ appendTransaction: (_trs, _old, state) => fillStoredMarks(state) }),
  ];
}
