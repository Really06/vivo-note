// 快捷键：动作清单、模板、按键识别。默认模板与官方网页版一致（来自其 vnoteshortscut、pagezoom 插件）。
import type { Command } from './editor';

export interface Keymap { template: string; overrides: Record<string, string[]> }

type Group = '笔记' | '文字' | '段落' | '清单与插入' | '界面';
interface Action { id: string; name: string; group: Group; cmd?: Command }

const editor = (group: Group, id: string, name: string, cmd: Command): Action => ({ id, name, group, cmd });
const app = (group: Group, id: string, name: string): Action => ({ id, name, group });

/** 带 cmd 的只在正文中有效。 */
export const ACTIONS: Action[] = [
  app('笔记', 'new', '新建笔记'), app('笔记', 'save', '立即保存'), app('笔记', 'find', '在笔记内查找'), app('笔记', 'replace', '查找并替换'), app('笔记', 'search', '搜索全部笔记'),
  editor('笔记', 'undo', '撤销', { type: 'undo' }), editor('笔记', 'redo', '重做', { type: 'redo' }),
  editor('文字', 'bold', '加粗', { type: 'bold' }), editor('文字', 'italic', '斜体', { type: 'italic' }),
  editor('文字', 'underline', '下划线', { type: 'underline' }), editor('文字', 'strike', '删除线', { type: 'strike' }),
  editor('文字', 'highlight', '高亮', { type: 'toggleHighlight' }), editor('文字', 'clear', '清除格式', { type: 'clearFormat' }),
  editor('文字', 'copyFormat', '复制格式', { type: 'copyFormat' }), editor('文字', 'pasteFormat', '粘贴格式', { type: 'pasteFormat' }),
  editor('段落', 'h1', '标题 1', { type: 'heading', level: 1 }), editor('段落', 'h2', '标题 2', { type: 'heading', level: 2 }),
  editor('段落', 'h3', '标题 3', { type: 'heading', level: 3 }), editor('段落', 'body', '正文', { type: 'heading', level: 0 }),
  editor('段落', 'left', '左对齐', { type: 'align', value: 'left' }), editor('段落', 'center', '居中', { type: 'align', value: 'center' }),
  editor('段落', 'right', '右对齐', { type: 'align', value: 'right' }),
  editor('段落', 'indent', '增加缩进', { type: 'indent', delta: 1 }), editor('段落', 'outdent', '减少缩进', { type: 'indent', delta: -1 }),
  editor('清单与插入', 'todo', '待办', { type: 'todo' }), editor('清单与插入', 'done', '勾选或取消当前待办', { type: 'toggleDone' }),
  editor('清单与插入', 'bullet', '无序列表', { type: 'bullet' }), editor('清单与插入', 'ordered', '数字编号', { type: 'ordered' }), editor('清单与插入', 'letter', '字母编号', { type: 'letter' }),
  editor('清单与插入', 'divider', '分割线', { type: 'divider' }), app('清单与插入', 'image', '插入图片'), app('清单与插入', 'table', '插入表格'),
  app('界面', 'focus', '专注模式'), app('界面', 'outline', '目录'),
  app('界面', 'zoomIn', '放大界面'), app('界面', 'zoomOut', '缩小界面'), app('界面', 'zoomReset', '恢复 100%'),
  app('界面', 'sidebar', '显示或隐藏笔记本栏'), app('界面', 'sync', '立即同步'), app('界面', 'settings', '打开设置'),
  app('界面', 'todos', '待办视图'),
];

type Keys = Record<string, string[]>;
const common: Keys = {
  new: ['Ctrl+N'], save: ['Ctrl+S'], find: ['Ctrl+F'], search: ['Ctrl+Shift+F'], undo: ['Ctrl+Z'], redo: ['Ctrl+Y', 'Ctrl+Shift+Z'],
  bold: ['Ctrl+B'], italic: ['Ctrl+I'], underline: ['Ctrl+U'], done: ['Ctrl+Enter'], todo: ['Ctrl+D'],
  zoomIn: ['Ctrl+='], zoomOut: ['Ctrl+-'], zoomReset: ['Ctrl+0'], settings: ['Ctrl+,'], focus: ['F11'], replace: ['Ctrl+H'], todos: ['Ctrl+Shift+D'],
};

export const TEMPLATES: { id: string; name: string; hint: string; keys: Keys }[] = [
  {
    id: 'vivo', name: 'vivo 官方（默认）', hint: '与官方网页版一致，官方没有的功能另行补充。',
    keys: {
      ...common, strike: ['Ctrl+Shift+E'], highlight: ['Ctrl+Shift+H'], left: ['Ctrl+L'], center: ['Ctrl+E'], right: ['Ctrl+R'],
      copyFormat: ['Ctrl+Shift+C', 'Ctrl+Alt+C'], pasteFormat: ['Ctrl+Shift+V', 'Ctrl+Alt+V'],
      h1: ['Ctrl+Alt+1'], h2: ['Ctrl+Alt+2'], h3: ['Ctrl+Alt+3'], body: ['Ctrl+Alt+0'],
      ordered: ['Ctrl+Shift+7'], bullet: ['Ctrl+Shift+8'], sidebar: ['Ctrl+\\'],
    },
  },
  {
    id: 'word', name: 'Word', hint: '标题、对齐、缩进、格式刷沿用 Word 的习惯。',
    keys: {
      ...common, strike: ['Ctrl+Shift+X'], highlight: ['Ctrl+Alt+H'], clear: ['Ctrl+Space'], left: ['Ctrl+L'], center: ['Ctrl+E'], right: ['Ctrl+R'],
      indent: ['Ctrl+M'], outdent: ['Ctrl+Shift+M'], copyFormat: ['Ctrl+Shift+C', 'Ctrl+Alt+C'], pasteFormat: ['Ctrl+Shift+V', 'Ctrl+Alt+V'],
      h1: ['Ctrl+Alt+1'], h2: ['Ctrl+Alt+2'], h3: ['Ctrl+Alt+3'], body: ['Ctrl+Shift+N'], bullet: ['Ctrl+Shift+L'],
    },
  },
  {
    id: 'notion', name: 'Notion', hint: '用 Ctrl+Shift+数字 切换标题、待办和列表。',
    keys: {
      ...common, strike: ['Ctrl+Shift+S'], highlight: ['Ctrl+Shift+H'], body: ['Ctrl+Shift+0'], h1: ['Ctrl+Shift+1'], h2: ['Ctrl+Shift+2'], h3: ['Ctrl+Shift+3'],
      todo: ['Ctrl+Shift+4'], bullet: ['Ctrl+Shift+5'], ordered: ['Ctrl+Shift+6'], search: ['Ctrl+P'], sidebar: ['Ctrl+\\'],
    },
  },
  {
    id: 'typora', name: 'Typora', hint: '用 Ctrl+数字 切换标题，方括号控制列表和缩进。',
    keys: {
      ...common, strike: ['Alt+Shift+5'], clear: ['Ctrl+\\'], body: ['Ctrl+0'], h1: ['Ctrl+1'], h2: ['Ctrl+2'], h3: ['Ctrl+3'], zoomReset: ['Ctrl+Shift+9'],
      zoomIn: ['Ctrl+Shift+='], zoomOut: ['Ctrl+Shift+-'], indent: ['Ctrl+]'], outdent: ['Ctrl+['], ordered: ['Ctrl+Shift+['], bullet: ['Ctrl+Shift+]'], sidebar: ['Ctrl+Shift+L'],
    },
  },
];

export const DEFAULT_KEYMAP: Keymap = { template: 'vivo', overrides: {} };

const template = (m: Keymap) => TEMPLATES.find((t) => t.id === m.template) ?? TEMPLATES[0];

/** 某个动作当前的快捷键。 */
export const keysOf = (m: Keymap, id: string): string[] => m.overrides[id] ?? template(m).keys[id] ?? [];
export const isCustom = (m: Keymap, id: string): boolean => id in m.overrides;

/** 组合键 → 动作。 */
export function lookup(m: Keymap): Map<string, Action> {
  const out = new Map<string, Action>();
  for (const a of ACTIONS) for (const k of keysOf(m, a.id)) if (!out.has(k)) out.set(k, a);
  return out;
}

const same = (a: string[], b: string[]) => a.length === b.length && a.every((x, i) => x === b[i]);

/** 设置某个动作的快捷键；与模板相同则去掉自定义。 */
export function setKeys(m: Keymap, id: string, keys: string[]): Keymap {
  const overrides = { ...m.overrides, [id]: keys };
  if (same(keys, template(m).keys[id] ?? [])) delete overrides[id];
  return { template: m.template, overrides };
}

/** 给动作加一个组合键；已被别的动作占用时从那里移走，返回被影响的动作。 */
export function addKey(m: Keymap, id: string, combo: string): { map: Keymap; from: Action | null } {
  let map = m;
  let from: Action | null = null;
  for (const a of ACTIONS) {
    const keys = keysOf(map, a.id);
    if (a.id === id || !keys.includes(combo)) continue;
    from = a;
    map = setKeys(map, a.id, keys.filter((k) => k !== combo));
  }
  const keys = keysOf(map, id);
  return { map: keys.includes(combo) ? map : setKeys(map, id, [...keys, combo]), from };
}

const CODES: Record<string, string> = {
  Minus: '-', Equal: '=', Comma: ',', Period: '.', Slash: '/', Backslash: '\\', BracketLeft: '[', BracketRight: ']', Semicolon: ';', Quote: "'", Backquote: '`',
  NumpadAdd: '=', NumpadSubtract: '-', NumpadEnter: 'Enter', Enter: 'Enter', Space: 'Space', Home: 'Home', End: 'End', PageUp: 'PageUp', PageDown: 'PageDown',
  ArrowUp: '↑', ArrowDown: '↓', ArrowLeft: '←', ArrowRight: '→',
};

type KeyLike = Pick<KeyboardEvent, 'code' | 'ctrlKey' | 'altKey' | 'shiftKey' | 'metaKey'>;

/** 按键事件 → 「Ctrl+Shift+E」。按物理键位识别，不受输入法和大小写影响；只按了修饰键时返回空串。 */
export function comboOf(e: KeyLike): string {
  const m = /^(?:Key([A-Z])|(?:Digit|Numpad)(\d)|(F\d{1,2}))$/.exec(e.code);
  const key = m ? m[1] ?? m[2] ?? m[3] : CODES[e.code];
  if (!key || e.metaKey) return '';
  return [e.ctrlKey && 'Ctrl', e.altKey && 'Alt', e.shiftKey && 'Shift', key].filter(Boolean).join('+');
}

const FIXED = new Set(['Ctrl+C', 'Ctrl+V', 'Ctrl+X', 'Ctrl+A', 'Alt+F4', 'Ctrl+Home', 'Ctrl+End', 'Ctrl+←', 'Ctrl+→', 'Ctrl+Shift+←', 'Ctrl+Shift+→', 'Ctrl+Shift+Home', 'Ctrl+Shift+End']);

/** 不能用作快捷键的原因；可用时返回空串。 */
export function invalidReason(combo: string): string {
  if (FIXED.has(combo)) return `${combo} 是系统通用按键，不能改作他用`;
  if (!/^(Ctrl|Alt)\+/.test(combo) && !/^(Shift\+)?F\d+$/.test(combo)) return '需要包含 Ctrl 或 Alt，或使用 F1–F12';
  return '';
}

/** 浏览器自带的编辑按键：没有分配动作时也要拦下，否则取消绑定后仍会生效。 */
export const NATIVE_EDIT = new Set(['Ctrl+B', 'Ctrl+I', 'Ctrl+U', 'Ctrl+Z', 'Ctrl+Y', 'Ctrl+Shift+Z']);

/** 给按钮登记提示文字，快捷键变化时统一刷新。 */
export function tip<T extends HTMLElement>(el: T, label: string, id: string): T {
  el.dataset.tip = label;
  el.dataset.action = id;
  return el;
}

let current: Keymap = DEFAULT_KEYMAP;
/** 某个动作当前的第一个快捷键，没有则为空串。 */
export const shortcut = (id: string): string => keysOf(current, id)[0] ?? '';

export function refreshTips(m: Keymap): void {
  current = m;
  for (const el of document.querySelectorAll<HTMLElement>('[data-action]')) {
    const [k] = keysOf(m, el.dataset.action!);
    el.title = k ? `${el.dataset.tip} (${k})` : el.dataset.tip!;
  }
}
