type Child = Node | string | null | undefined | false;
interface Props {
  class?: string;
  attrs?: Record<string, string>;
  on?: { [K in keyof HTMLElementEventMap]?: (e: HTMLElementEventMap[K]) => void };
}

/** 创建元素。字符串一律作为文本节点，不解析 HTML。 */
export function h<K extends keyof HTMLElementTagNameMap>(tag: K, props: Props = {}, ...children: Child[]): HTMLElementTagNameMap[K] {
  const el = document.createElement(tag);
  if (props.class) el.className = props.class;
  for (const [k, v] of Object.entries(props.attrs ?? {})) el.setAttribute(k, v);
  for (const [k, fn] of Object.entries(props.on ?? {})) el.addEventListener(k, fn as EventListener);
  el.append(...children.filter((c): c is Node | string => !!c));
  return el;
}

/** 24×24 线条图标的路径。 */
const ICONS = {
  sidebar: 'M4 5h16v14H4zM9.5 5v14',
  plus: 'M12 5v14M5 12h14',
  sort: 'M7 5v14M4 16l3 3 3-3M13 7h7M13 12h5M13 17h3',
  search: 'M11 5a6 6 0 1 0 0 12 6 6 0 0 0 0-12zM15.5 15.5 20 20',
  close: 'M6 6l12 12M18 6 6 18',
  notes: 'M6 4h12v16H6zM9 9h6M9 13h6',
  inbox: 'M4 13l2.5-8h11L20 13v6H4zM4 13h5l1 2h4l1-2h5',
  book: 'M6 4h12v16H6zM9 4v16',
  trash: 'M5 7h14M10 7V4h4v3M7 7l1 13h8l1-13M10 11v5M14 11v5',
  sync: 'M19 9a7.5 7.5 0 0 0-13-2L4 9M4 5v4h4M5 15a7.5 7.5 0 0 0 13 2l2-2M20 19v-4h-4',
  user: 'M12 4a4 4 0 1 0 0 8 4 4 0 0 0 0-8zM5 20c.5-4 3.5-5.5 7-5.500s6.5 1.5 7 5.5',
  pin: 'M9 4h6l-.8 6 2.8 3H7l2.8-3zM12 13v7',
  lock: 'M6 11h12v9H6zM8.5 11V8a3.5 3.5 0 0 1 7 0v3',
  restore: 'M5 9h9a5 5 0 0 1 0 10H8M9 5 5 9l4 4',
  move: 'M4 6h6l2 2h8v11H4zM10 13.500h6M13.5 11l2.5 2.5-2.5 2.5',
  check: 'M5 12.500l4.5 4.500L19 7.5',
  plug: 'M9 4v5M15 4v5M6 9h12v3a6 6 0 0 1-12 0zM12 18v3',
  painter: 'M5 5h12v5H5zM17 7h3v5h-8v3M10.5 15h3v5h-3z',
  outline: 'M9 6h11M9 12h11M9 18h11M4.500 6h.01M4.500 12h.01M4.500 18h.01',
  replace: 'M5 4h10v6M5 4v16h6M8 8h4M8 12h2M16.500 13a3.500 3.500 0 1 0 0 7 3.500 3.500 0 0 0 0-7zM19 19l2 2',
  fill: 'M4 7h16M4 17h16M9 4.500a2.500 2.500 0 1 0 0 5 2.500 2.500 0 0 0 0-5zM15 14.500a2.500 2.500 0 1 0 0 5 2.500 2.500 0 0 0 0-5z',
  focus: 'M4 9V4h5M20 9V4h-5M4 15v5h5M20 15v5h-5',
  letter: 'M10 6h10M10 12h10M10 18h10M4 10l1.500-5L7 10M4.500 8.500h2M4 14h2a1 1 0 0 1 0 2.500 1.200 1.200 0 0 1 0 2.500H4z',
  history: 'M5 12a7.500 7.500 0 1 0 2.500-5.500L5 9M5 4.500V9h4.500M12 8v4.500l3 2',
  export: 'M12 4v11M8 8l4-4 4 4M5 14v6h14v-6',
  print: 'M7 9V4h10v5M7 17H4V9h16v8h-3M7 14h10v6H7z',
  table: 'M4 5h16v14H4zM4 10h16M4 14.500h16M10 5v14M15 5v14',
  gear: 'M12 9a3 3 0 1 0 0 6 3 3 0 0 0 0-6zM10.3 4h3.4l.5 2.300 1.700 1 2.300-.8 1.700 3-1.800 1.500v2l1.800 1.500-1.700 3-2.300-.8-1.700 1-.5 2.300h-3.400l-.5-2.300-1.700-1-2.300.8-1.700-3L5.900 13v-2L4.100 9.500l1.700-3 2.300.8 1.700-1z',
  palette: 'M12 4a8 8 0 1 0 0 16c1.500 0 1.500-1.200 1-2-.6-1.200.2-2.500 1.500-2.500H17a3 3 0 0 0 3-3C20 7.500 16.500 4 12 4zM8 11h.01M11 8h.01M15 8.500h.01',
  keyboard: 'M4 7h16v11H4zM7 10h.01M10 10h.01M13 10h.01M16 10h.01M8 14.500h8',
  database: 'M5 6c0-3 14-3 14 0s-14 3-14 0v12c0 3 14 3 14 0V6M5 12c0 3 14 3 14 0',
  info: 'M12 4a8 8 0 1 0 0 16 8 8 0 0 0 0-16zM12 11v5M12 8h.01',
  more: 'M5 12h.01M12 12h.01M19 12h.01',
  edit: 'M5 19h4L19 9l-4-4L5 15zM13 7l4 4',
  down: 'M8 10l4 4 4-4',
  up: 'M8 14l4-4 4 4',
  copy: 'M9 9h10v11H9zM15 9V4H5v11h4',
  save: 'M12 4v11M7.5 10.500l4.500 4.500 4.500-4.500M5 19h14',
  undo: 'M5 9h9a5 5 0 0 1 0 10H9M9 5 5 9l4 4',
  redo: 'M19 9h-9a5 5 0 0 0 0 10h5M15 5l4 4-4 4',
  todo: 'M5 5h14v14H5zM8.5 12l2.5 2.5 4.5-5',
  bold: 'M7 5h6a3.5 3.5 0 0 1 0 7H7zM7 12h7a3.5 3.5 0 0 1 0 7H7z',
  italic: 'M10 5h7M7 19h7M14 5l-4 14',
  underline: 'M7 4v7a5 5 0 0 0 10 0V4M6 20h12',
  strike: 'M4 12h16M16.5 8c-.5-2-2.2-3-4.5-3-2.5 0-4.3 1.2-4.3 3.300M7.5 16c.5 2 2.2 3 4.5 3 2.6 0 4.5-1.2 4.5-3.5 0-.8-.2-1.4-.6-2',
  color: 'M7 15l5-11 5 11M8.8 11h6.4',
  highlight: 'M14 4l6 6-8 7H8v-4zM4 20h16',
  bullet: 'M10 6h10M10 12h10M10 18h10M5 6h.01M5 12h.01M5 18h.01',
  ordered: 'M10 6h10M10 12h10M10 18h10M4 5l1.5-1v4M4 16.500c0-2 3-2 3 0 0 1-3 2.5-3 3.500h3',
  left: 'M4 6h16M4 10h10M4 14h16M4 18h10',
  center: 'M4 6h16M7 10h10M4 14h16M7 18h10',
  right: 'M4 6h16M10 10h10M4 14h16M10 18h10',
  indent: 'M4 5h16M11 10h9M11 14h9M4 19h16M4 9.500l3 2.5-3 2.5',
  outdent: 'M4 5h16M11 10h9M11 14h9M4 19h16M7 9.5 4 12l3 2.5',
  image: 'M4 5h16v14H4zM4 16l4.5-4.5 4 4L15 13l5 5M15.5 9h.01',
  divider: 'M4 12h16M7 6h10M7 18h10',
  clear: 'M6 5h12M12 5l-2.5 14M15 14l5 5M20 14l-5 5',
};
export type IconName = keyof typeof ICONS;

export function icon(name: IconName): SVGSVGElement {
  const ns = 'http://www.w3.org/2000/svg';
  const svg = document.createElementNS(ns, 'svg');
  svg.setAttribute('viewBox', '0 0 24 24');
  svg.setAttribute('class', `icon icon-${name}`);
  svg.setAttribute('aria-hidden', 'true');
  const path = document.createElementNS(ns, 'path');
  path.setAttribute('d', ICONS[name]);
  svg.append(path);
  return svg;
}

export function iconButton(name: IconName, label: string, onClick: (e: MouseEvent) => void): HTMLButtonElement {
  return h('button', { class: 'icon-btn', attrs: { type: 'button', title: label, 'aria-label': label }, on: { click: onClick } }, icon(name));
}
