// 编辑器对外接口，约定见 docs/ARCHITECTURE.md「编辑器接口」。
import { history, redoDepth, undoDepth } from 'prosemirror-history';
import type { Node } from 'prosemirror-model';
import { EditorState, type Plugin } from 'prosemirror-state';
import { EditorView } from 'prosemirror-view';
import { clipboardPlugin } from './clipboard';
import { activeMarks, editingPlugins, fillStoredMarks, insertBlock, toCommand } from './commands';
import { isLossless } from './compare';
import './editor.css';
import { createFind, type FindState } from './find';
import { parseHTML } from './parse';
import { HEADING_SIZE, schema } from './schema';
import { differs, serialize } from './serialize';
import { mousePlugin, nodeViews } from './views';

export type { FindState };

export interface EditorHandle {
  /** 载入正文，重置撤销历史，不触发 onChange。lossless 为 false 时强制只读。 */
  load(html: string, opts: { readOnly: boolean }): { lossless: boolean };
  /** 没有改动时返回 load 时的原文。 */
  getHTML(): string;
  isDirty(): boolean;
  setReadOnly(b: boolean): void;
  focus(): void;
  destroy(): void;
  textLength(): number;
  state(): ToolbarState;
  run(cmd: Command): void;
  /** filename 即资源 name，正文靠它对应资源。 */
  insertImage(filename: string): void;
  /** 查找并高亮，空串为结束；重新载入正文后仍有效。first 为 true 时从头开始，否则从当前位置往后。 */
  find(query: string, first?: boolean): void;
  findStep(delta: 1 | -1): void;
  /** 光标移到当前查找结果之后。 */
  findToCursor(): void;
  selectedText(): string;
}

export type Command =
  | { type: 'undo' | 'redo' | 'bold' | 'italic' | 'underline' | 'strike' | 'bullet' | 'ordered' | 'todo' | 'divider' | 'clearFormat' }
  | { type: 'heading'; level: 0 | 1 | 2 | 3 }
  | { type: 'align'; value: 'left' | 'center' | 'right' }
  | { type: 'indent'; delta: 1 | -1 }
  | { type: 'fontSize'; px: number }
  | { type: 'color'; value: string | null }
  | { type: 'highlight'; value: string | null };

export interface ToolbarState {
  bold: boolean; italic: boolean; underline: boolean; strike: boolean;
  heading: 0 | 1 | 2 | 3; align: 'left' | 'center' | 'right'; fontSize: number;
  color: string | null; highlight: string | null; list: 'bullet' | 'ordered' | 'todo' | null;
  canUndo: boolean; canRedo: boolean;
}

export interface EditorOptions {
  onChange(): void;
  onState(s: ToolbarState): void;
  /** guid 取自属性或文件名，可能为空；以 filename 与资源 name 相等为准。 */
  resUrl(guid: string, filename: string): string;
  onPasteImage(file: File): void;
  onOpenLink(url: string): void;
  /** 查找结果的数量或当前项变化。 */
  onFind?(s: FindState): void;
}

export function createEditor(el: HTMLElement, opts: EditorOptions): EditorHandle {
  const finder = createFind();
  const plugins: Plugin[] = [
    clipboardPlugin(opts.onPasteImage), mousePlugin(opts.onOpenLink), ...editingPlugins(), history(), finder.plugin,
  ];
  let original = '', loaded: Node, lossless = true, readOnly = false;

  const createState = (doc: Node) => {
    const state = EditorState.create({ doc, plugins });
    const tr = fillStoredMarks(state);
    return tr ? state.apply(tr) : state;
  };
  const setDoc = (html: string) => {
    original = html;
    loaded = parseHTML(html);
    lossless = html === '' || isLossless(html, serialize(loaded));
    return createState(loaded);
  };

  const view: EditorView = new EditorView(el, {
    state: setDoc(''),
    editable: () => lossless && !readOnly,
    attributes: { class: 'vn-editor', spellcheck: 'false' },
    nodeViews: nodeViews(opts.resUrl),
    dispatchTransaction(tr) {
      if (tr.docChanged && !view.editable) return; // 只读时任何途径都不许改正文
      const before = view.state;
      view.updateState(before.apply(tr));
      if (view.state.doc !== before.doc) opts.onChange();
      opts.onState(toolbarState(view.state));
      reportFind();
    },
  });

  let found = '';
  const reportFind = () => {
    const s = finder.state(view.state), now = JSON.stringify(s);
    if (now === found) return;
    found = now;
    opts.onFind?.(s);
  };

  const isDirty = () => differs(loaded, view.state.doc);
  return {
    load(html, o) {
      readOnly = o.readOnly;
      view.updateState(setDoc(html));
      // 焦点不在编辑器时浏览器会把旧选区留在新正文上，看着像选中了文字
      const sel = getSelection();
      if (!view.hasFocus() && view.dom.contains(sel?.anchorNode ?? null)) sel!.removeAllRanges();
      opts.onState(toolbarState(view.state));
      reportFind();
      return { lossless };
    },
    getHTML: () => (isDirty() ? serialize(view.state.doc) : original),
    isDirty,
    setReadOnly(b) { readOnly = b; view.setProps({}); },
    focus: () => view.focus(),
    destroy: () => view.destroy(),
    textLength: () => view.state.doc.textContent.length,
    state: () => toolbarState(view.state),
    run(cmd) {
      if (!view.editable) return;
      toCommand(cmd)(view.state, view.dispatch, view);
      view.focus();
    },
    insertImage(filename) {
      insertBlock(schema.nodes.image.create({ filename }))(view.state, view.dispatch);
    },
    find: (query, first = false) => finder.query(view, query, first),
    findStep: (delta) => finder.step(view, delta),
    findToCursor: () => finder.moveCursor(view),
    selectedText: () => view.state.doc.textBetween(view.state.selection.from, view.state.selection.to, '\n'),
  };
}

const LIST_KIND: Record<string, ToolbarState['list']> = { bullet_list: 'bullet', ordered_list: 'ordered', todo_list: 'todo' };

function toolbarState(state: EditorState): ToolbarState {
  const { $from, from, to, empty } = state.selection;
  const { marks: M } = schema, marks = activeMarks(state);
  const attr = (name: string, key: string) => marks.find(m => m.type.name === name)?.attrs[key] ?? null;
  // 与切换命令的判断保持一致：选区内只要有该格式就算已启用
  const has = (name: string) => (empty ? marks.some(m => m.type.name === name) : state.doc.rangeHasMark(from, to, M[name]));

  let list: ToolbarState['list'] = null, block: Node = $from.parent;
  for (let d = $from.depth; d > 0 && !list; d--) list = LIST_KIND[$from.node(d).type.name] ?? null;
  if (list) block = $from.node(-1);
  const htype = block.attrs.htype ?? '', align = block.attrs.align;
  const size = attr('font_size', 'size') ?? HEADING_SIZE[htype] ?? block.attrs.extra?.style['font-size'];
  return {
    bold: has('strong'), italic: has('em'), underline: has('underline'), strike: has('strike'),
    heading: htype in HEADING_SIZE ? (Number(htype[1]) as 1 | 2 | 3) : 0,
    align: align === 'center' || align === 'right' ? align : 'left',
    fontSize: parseFloat(size) || 16,
    color: attr('color', 'vcolor'), highlight: attr('highlight', 'vcolor'),
    list, canUndo: undoDepth(state) > 0, canRedo: redoDepth(state) > 0,
  };
}
