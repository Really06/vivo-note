// 把当前笔记排成独立的打印文档，「导出为 PDF」和「打印」共用。
import editorCSS from './editor/editor.css?inline';
import printCSS from './print.css?inline';

/** 取编辑器里已渲染好的正文，去掉只在屏幕上有用的东西。 */
function cleanBody(editor: HTMLElement): HTMLElement {
  const el = editor.cloneNode(true) as HTMLElement;
  el.className = 'vn-editor';
  for (const a of [...el.attributes]) if (a.name !== 'class') el.removeAttribute(a.name);
  el.querySelectorAll('.ProseMirror-trailingBreak, .ProseMirror-separator, .vn-hidden, .vn-table-tools').forEach((x) => x.remove());
  el.querySelectorAll('.vn-find, .ProseMirror-selectednode, .selectedCell').forEach((x) => x.classList.remove('vn-find', 'vn-find-cur', 'ProseMirror-selectednode', 'selectedCell'));
  el.querySelectorAll('[contenteditable], [draggable], [loading], [title]').forEach((x) => ['contenteditable', 'draggable', 'loading', 'title'].forEach((n) => x.removeAttribute(n)));
  // 末尾的空行只会多占纸
  while (el.lastElementChild?.tagName === 'P' && !el.lastElementChild.textContent?.trim() && !el.lastElementChild.querySelector('img')) el.lastElementChild.remove();
  return el;
}

/** 完整的 HTML 文档。paged：给系统打印对话框用，自带页边距。 */
export function printDocument(title: string, editor: HTMLElement, paged = false): string {
  const doc = document.implementation.createHTMLDocument(title || '笔记');
  const meta = doc.createElement('meta');
  meta.setAttribute('charset', 'utf-8');
  doc.head.prepend(meta);
  const style = doc.createElement('style');
  style.textContent = `${editorCSS}\n${printCSS}${paged ? '\n@page { margin: 0; }' : ''}`;
  doc.head.append(style);
  const parts: Node[] = [];
  if (title) {
    const h1 = doc.createElement('h1');
    h1.className = 'print-title';
    h1.textContent = title;
    parts.push(h1);
  }
  parts.push(cleanBody(editor));
  if (paged) {
    const table = doc.createElement('table');
    table.className = 'paged';
    table.innerHTML = '<thead><tr><td></td></tr></thead><tbody><tr><td></td></tr></tbody><tfoot><tr><td></td></tr></tfoot>';
    table.querySelector('tbody td')!.append(...parts);
    doc.body.append(table);
  } else doc.body.append(...parts);
  return `<!doctype html>\n${doc.documentElement.outerHTML}`;
}

/** 用系统打印对话框打印。 */
export async function printNote(title: string, editor: HTMLElement): Promise<void> {
  const frame = document.createElement('iframe');
  frame.style.cssText = 'position:fixed;right:0;bottom:0;width:0;height:0;border:0;visibility:hidden';
  frame.srcdoc = printDocument(title, editor, true);
  await new Promise((r) => { frame.onload = r; document.body.append(frame); });
  const win = frame.contentWindow!;
  await Promise.all([...win.document.images].map((i) => i.decode().catch(() => {})));
  await win.document.fonts.ready;
  // 默认文件名取自最外层页面的标题
  const old = document.title;
  document.title = title || '笔记';
  const done = () => { document.title = old; frame.remove(); };
  win.addEventListener('afterprint', () => setTimeout(done, 500));
  win.focus();
  win.print();
}
