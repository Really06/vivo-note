// 光标在表格里时，表格上方出现的一排操作按钮。用装饰实现，不属于正文。
import { Plugin } from 'prosemirror-state';
import { findTable } from 'prosemirror-tables';
import { Decoration, DecorationSet, type EditorView } from 'prosemirror-view';
import type { Command } from './index';
import { inTable, tableCommand, type Notify } from './table';

type Action = Command['type'];
const BUTTONS: [Action, string, string][] = [
  ['addRowBefore', '上插行', '在上方插入一行'], ['addRowAfter', '下插行', '在下方插入一行'], ['deleteRow', '删行', '删除所在行'],
  ['addColBefore', '左插列', '在左侧插入一列'], ['addColAfter', '右插列', '在右侧插入一列'], ['deleteCol', '删列', '删除所在列'],
  ['deleteTable', '删除表格', '删除整张表格'],
];

function render(view: EditorView, notify: Notify): HTMLElement {
  const anchor = document.createElement('div'), bar = anchor.appendChild(document.createElement('div'));
  anchor.className = 'vn-table-tools';
  anchor.contentEditable = 'false';
  bar.setAttribute('role', 'toolbar');
  bar.setAttribute('aria-label', '表格操作');
  for (const [type, text, title] of BUTTONS) {
    const b = bar.appendChild(document.createElement('button'));
    b.type = 'button';
    b.textContent = text;
    b.title = title;
    b.tabIndex = -1;
    b.dataset.cmd = type;
    b.onclick = () => {
      tableCommand({ type } as Command, notify)!(view.state, view.dispatch, view);
      view.focus();
    };
  }
  anchor.onmousedown = e => e.preventDefault(); // 不抢走正文里的光标
  return anchor;
}

export function tableTools(editable: () => boolean, notify: Notify): Plugin {
  return new Plugin({
    props: {
      decorations(state) {
        if (!editable() || !inTable(state)) return null;
        const { pos } = findTable(state.selection.$from)!;
        return DecorationSet.create(state.doc, [
          Decoration.widget(pos, view => render(view, notify), { side: -1, key: 'table-tools', stopEvent: () => true, ignoreSelection: true }),
        ]);
      },
    },
  });
}
