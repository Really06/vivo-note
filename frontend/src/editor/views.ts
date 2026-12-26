// 需要资源地址或读取原始 HTML 才能显示的节点：图片与结构特殊、只能查看的表格。
import { DOMSerializer, type Node } from 'prosemirror-model';
import { Plugin } from 'prosemirror-state';
import type { EditorView, NodeView } from 'prosemirror-view';
import type { EditorOptions } from './index';
import { toBody } from './html';
import { parseBlocks } from './parse';
import { Player, playSegment } from './audio';
import { imageGuid, safeUrl, schema } from './schema';

type ResUrl = EditorOptions['resUrl'];
type ViewHost = Pick<EditorOptions, 'resUrl' | 'onSaveRes'> & { onError?(message: string): void };

function imageDOM(guid: string, filename: string | null, resUrl: ResUrl): HTMLElement {
  const box = document.createElement('div');
  box.className = 'vn-image';
  const img = document.createElement('img');
  img.alt = filename ?? '图片';
  img.loading = 'lazy';
  img.draggable = false;
  img.onerror = () => {
    const tip = document.createElement('span');
    tip.className = 'vn-image-missing';
    tip.textContent = '图片无法显示';
    tip.title = filename ?? '';
    img.replaceWith(tip);
  };
  const src = resUrl(guid, filename ?? '');
  if (src) img.src = src;
  else queueMicrotask(() => img.onerror?.(new Event('error')));
  box.append(img);
  return box;
}

/** 表格单元格先解析成文档节点再输出，页面上只会出现白名单里的标签。 */
function tableDOM(el: Element, resUrl: ResUrl): HTMLElement {
  const box = document.createElement('div');
  box.className = 'vn-table';
  box.title = '此表格的结构较特殊，只能查看';
  const body = box.appendChild(document.createElement('table')).appendChild(document.createElement('tbody'));
  const out = DOMSerializer.fromSchema(schema);
  for (const row of Array.from(el.children)) {
    if (row.localName !== 'table-tr') continue;
    const tr = body.appendChild(document.createElement('tr'));
    for (const cell of Array.from(row.children)) {
      if (cell.localName !== 'table-td') continue;
      const td = tr.appendChild(document.createElement('td'));
      for (const k of ['colspan', 'rowspan']) {
        const v = cell.getAttribute(k);
        if (v && /^\d{1,2}$/.test(v)) td.setAttribute(k, v);
      }
      for (const b of parseBlocks(cell)) {
        td.append(b.type.name === 'image' ? imageDOM(imageGuid(b.attrs), b.attrs.filename, resUrl) : out.serializeNode(b));
      }
    }
  }
  return box;
}

function rawView(node: Node, host: ViewHost): NodeView {
  const el = toBody(node.attrs.html).firstElementChild;
  const filename = el?.getAttribute('filename') ?? '';
  if (el && /^vnote-audio2?$/.test(el.localName) && filename) {
    const p = new Player(el, filename, host);
    p.dom.contentEditable = 'false';
    return { dom: p.dom, ignoreMutation: () => true, stopEvent: () => true, destroy: () => p.destroy() };
  }
  let dom: HTMLElement;
  if (el?.localName === 'vnote-table') dom = tableDOM(el, host.resUrl);
  else if (el?.localName === 'vnote-image') dom = imageDOM(imageGuid({ guid: el.getAttribute('guid'), filename }), filename, host.resUrl);
  else {
    dom = DOMSerializer.renderSpec(document, node.type.spec.toDOM!(node)).dom as HTMLElement;
    const guid = imageGuid({ guid: el?.getAttribute('guid'), filename });
    if (guid && host.onSaveRes && dom.classList.contains('vn-card')) {
      const b = document.createElement('button');
      b.type = 'button';
      b.className = 'vn-card-save';
      b.textContent = '另存';
      b.addEventListener('click', () => host.onSaveRes!(guid));
      dom.append(b);
    }
  }
  dom.contentEditable = 'false';
  return { dom, ignoreMutation: () => true, stopEvent: (e) => (e.target as Element).tagName === 'BUTTON' };
}

export const nodeViews = (host: ViewHost): Record<string, (node: Node) => NodeView> => ({
  image: node => ({ dom: imageDOM(imageGuid(node.attrs), node.attrs.filename, host.resUrl), ignoreMutation: () => true }),
  raw: node => rawView(node, host),
  raw_inline: node => rawView(node, host),
});

function toggleDone(view: EditorView, box: Element): void {
  const $pos = view.state.doc.resolve(view.posAtDOM(box.parentElement!, 0));
  for (let d = $pos.depth; d > 0; d--) {
    const node = $pos.node(d);
    if (node.type !== schema.nodes.todo_item) continue;
    view.dispatch(view.state.tr.setNodeAttribute($pos.before(d), 'done', node.attrs.done === 'true' ? 'false' : 'true'));
    return;
  }
}

/** 鼠标：勾选待办、Ctrl+点击链接、点击末尾空白处续写。 */
export function mousePlugin(onOpenLink: (url: string) => void): Plugin {
  const link = (e: Event) => (e.target as Element).closest?.('a');
  return new Plugin({
    props: {
      handleDOMEvents: {
        mousedown(view, e) {
          const target = e.target as Element;
          if (target.classList?.contains('vn-check')) {
            e.preventDefault();
            if (view.editable && e.button === 0) toggleDone(view, target);
            return true;
          }
          const { doc, tr } = view.state, last = view.dom.lastElementChild;
          if (target === view.dom && view.editable && (doc.lastChild!.isAtom || doc.lastChild!.type === schema.nodes.table) && last && e.clientY > last.getBoundingClientRect().bottom)
            view.dispatch(tr.insert(doc.content.size, schema.nodes.paragraph.create({ align: 'left' })));
          return false;
        },
        click(_view, e) {
          if (!e.ctrlKey && getSelection()?.isCollapsed !== false && playSegment(e.target as Element)) return false;
          const a = link(e);
          if (!a) return false;
          e.preventDefault(); // 任何情况下都不让页面自己跳转
          const url = safeUrl(a.getAttribute('href'));
          if (url && (e.ctrlKey || e.metaKey)) onOpenLink(url);
          return false;
        },
        auxclick(_view, e) { if (link(e)) e.preventDefault(); return false; },
      },
    },
  });
}
