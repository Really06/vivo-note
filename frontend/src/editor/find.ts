// 笔记内查找：只加装饰，不改文档，因此不会触发保存。
import type { Node } from 'prosemirror-model';
import { Plugin, PluginKey, TextSelection, type EditorState } from 'prosemirror-state';
import { Decoration, DecorationSet, type EditorView } from 'prosemirror-view';
import { findAll } from '../search';
import { schema } from './schema';

interface Hit { from: number; to: number }
interface Found { hits: Hit[]; index: number; deco: DecorationSet }
/** index 从 0 起，没有命中时为 -1。 */
export interface FindState { query: string; total: number; index: number }
type Meta = { type: 'query'; query: string; first: boolean; matchCase: boolean } | { type: 'step'; delta: number } | { type: 'refresh' };

const key = new PluginKey<Found>('find');
const NONE: Found = { hits: [], index: -1, deco: DecorationSet.empty };

/** 一个文字块内的命中，位置相对块内容开头。文字被加粗等拆开、夹有不可见节点时仍算连续。 */
function hitsInBlock(block: Node, query: string, matchCase: boolean): Hit[] {
  let text = '';
  const parts: { at: number; pos: number }[] = []; // 文字下标 → 块内位置
  block.forEach((n, pos) => {
    if (n.type === schema.nodes.empty_run) return;
    parts.push({ at: text.length, pos });
    text += n.isText ? n.text! : '\ufffc'; // 换行、图标等不能与文字相连
  });
  const found = findAll(text, query, matchCase);
  if (!found.length) return [];
  const toPos = (i: number) => {
    let p = parts.length - 1;
    while (parts[p].at > i) p--;
    return parts[p].pos + i - parts[p].at;
  };
  return found.map((i) => ({ from: toPos(i), to: toPos(i + query.length - 1) + 1 }));
}

export function createFind() {
  let query = '';
  let matchCase = false;
  let lastIndex = 0; // 重新载入同一笔记时停在原来的第几处
  let cache = new WeakMap<Node, Hit[]>(); // 节点不可变，没改过的段落不必重找

  const search = (doc: Node): Hit[] => {
    const hits: Hit[] = [];
    if (!query) return hits;
    doc.descendants((n, pos) => {
      if (!n.isTextblock) return true;
      let inner = cache.get(n);
      if (!inner) cache.set(n, inner = hitsInBlock(n, query, matchCase));
      for (const x of inner) hits.push({ from: pos + 1 + x.from, to: pos + 1 + x.to });
      return false;
    });
    return hits;
  };
  const deco = (h: Hit, current: boolean) => Decoration.inline(h.from, h.to, { class: current ? 'vn-find vn-find-cur' : 'vn-find' });
  const make = (doc: Node, hits: Hit[], index: number): Found => {
    lastIndex = Math.max(0, index);
    return hits.length ? { hits, index, deco: DecorationSet.create(doc, hits.map((h, i) => deco(h, i === index))) } : NONE;
  };
  /** pos 处或其后的第一处，后面没有则回到开头。 */
  const at = (hits: Hit[], pos: number) => (hits.length ? Math.max(0, hits.findIndex((h) => h.from >= pos)) : -1);

  const plugin = new Plugin<Found>({
    key,
    state: {
      init: (_c, state) => {
        const hits = search(state.doc);
        return make(state.doc, hits, Math.min(lastIndex, hits.length - 1));
      },
      apply(tr, old, _before, state) {
        const meta = tr.getMeta(key) as Meta | undefined;
        if (meta?.type === 'query') {
          const start = meta.first ? 0 : old.hits[old.index]?.from ?? state.selection.from;
          if (meta.query !== query || meta.matchCase !== matchCase) { ({ query, matchCase } = meta); cache = new WeakMap(); }
          const hits = search(state.doc);
          return make(state.doc, hits, at(hits, start));
        }
        if (meta?.type === 'step' && old.hits.length) {
          const { hits } = old, index = (old.index + meta.delta + hits.length) % hits.length;
          if (index === old.index) return old;
          lastIndex = index;
          const pair = [old.index, index];
          const gone = pair.flatMap((i) => old.deco.find(hits[i].from, hits[i].to).filter((d) => d.from === hits[i].from));
          return { hits, index, deco: old.deco.remove(gone).add(state.doc, pair.map((i) => deco(hits[i], i === index))) };
        }
        if (!query || (!tr.docChanged && meta?.type !== 'refresh')) return old;
        if (tr.getMeta('composition') !== undefined) { // 输入法组字期间不重画文字，结束后再找
          const map = (h: Hit) => ({ from: tr.mapping.map(h.from), to: tr.mapping.map(h.to) });
          return { ...old, hits: old.hits.map(map), deco: old.deco.map(tr.mapping, tr.doc) };
        }
        const cur = old.hits[old.index];
        const hits = search(state.doc);
        return make(state.doc, hits, at(hits, cur ? tr.mapping.map(cur.from) : state.selection.from));
      },
    },
    props: {
      decorations: (state) => key.getState(state)?.deco,
      handleDOMEvents: {
        compositionend: (view) => {
          if (query) setTimeout(() => { if (!view.isDestroyed && !view.composing) send(view, { type: 'refresh' }); }, 60);
          return false;
        },
      },
    },
  });

  const send = (view: EditorView, meta: Meta) => view.dispatch(view.state.tr.setMeta(key, meta));
  return {
    plugin,
    state: (s: EditorState): FindState => {
      const f = key.getState(s) ?? NONE;
      return { query, total: f.hits.length, index: f.index };
    },
    /** first：从头开始；否则从当前一处或光标处往后找。 */
    query: (view: EditorView, q: string, first: boolean, exact = matchCase) => send(view, { type: 'query', query: q, first, matchCase: exact }),
    /** 替换当前一处（all 为全部），新文字沿用原处开头的格式。返回替换了几处；之后停在下一处。 */
    replace: (view: EditorView, text: string, all: boolean): number => {
      const f = key.getState(view.state);
      if (!f?.hits.length || !view.editable) return 0;
      const picked = all ? f.hits : [f.hits[f.index]];
      const tr = view.state.tr;
      for (const { from, to } of [...picked].reverse()) { // 从后往前，前面的位置不受影响
        const marks = view.state.doc.nodeAt(from)?.marks ?? [];
        if (text) tr.replaceWith(from, to, schema.text(text, marks));
        else tr.delete(from, to);
      }
      if (!all) tr.setSelection(TextSelection.near(tr.doc.resolve(picked[0].from + text.length)));
      const before = view.state.doc;
      view.dispatch(tr.scrollIntoView());
      return view.state.doc === before ? 0 : picked.length; // 单元格字数超限时整次替换不生效
    },
    step: (view: EditorView, delta: number) => send(view, { type: 'step', delta }),
    /** 把光标放到当前一处之后，便于关闭查找后接着编辑。 */
    moveCursor: (view: EditorView) => {
      const f = key.getState(view.state), hit = f?.hits[f.index];
      if (hit) view.dispatch(view.state.tr.setSelection(TextSelection.create(view.state.doc, hit.to)));
    },
  };
}
