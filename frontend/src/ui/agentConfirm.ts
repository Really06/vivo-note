// 外部工具请求修改笔记时的确认框。队列在后端，这里只显示最早的一条。
import { agent, on, type AgentConfirm } from '../api';
import { h } from './dom';
import { attempt } from './toast';

const ACTIONS: Record<AgentConfirm['action'], { ask: string; kind: string }> = {
  edit: { ask: '想修改这条笔记的文字', kind: '改文字' },
  move: { ask: '想移动或置顶这条笔记', kind: '移动' },
  trash: { ask: '想把这条笔记移入最近删除', kind: '删除' },
};
const GUARD_MS = 700; // 刚弹出时不接受「允许」，避免正在打字时误按

let shown: { id: string; el: HTMLDialogElement; timer: ReturnType<typeof setInterval> } | null = null;

export function watchConfirms(): void {
  on('agent-confirm', () => void refresh());
  void refresh();
}

async function refresh(): Promise<void> {
  let list: AgentConfirm[];
  try { list = await agent.confirms(); } catch { return; }
  const next = list[0];
  if (shown && shown.id === next?.id) return;
  hide();
  if (next) show(next, list.length - 1);
}

function hide(): void {
  if (!shown) return;
  clearInterval(shown.timer);
  shown.el.close();
  shown.el.remove();
  shown = null;
}

function show(c: AgentConfirm, more: number): void {
  const { ask, kind } = ACTIONS[c.action];
  const left = h('span', { class: 'set-hint confirm-left' });
  const answer = (allow: boolean) => {
    yes.disabled = no.disabled = true;
    void attempt('回应请求', () => agent.answer(c.id, allow)).then((ok) => { if (ok) { hide(); void refresh(); } else yes.disabled = no.disabled = false; });
  };
  const no = h('button', { class: 'dialog-btn', attrs: { type: 'button' }, on: { click: () => answer(false) } }, '拒绝');
  const yes = h('button', { class: 'dialog-btn main', attrs: { type: 'button' }, on: { click: () => answer(true) } }, '允许');
  yes.disabled = true;
  setTimeout(() => { yes.disabled = false; }, GUARD_MS);
  const el = h('dialog', { class: 'dialog confirm', attrs: { 'aria-label': '外部工具请求' } },
    h('h2', {}, `${c.client || '外部工具'} ${ask}`),
    h('p', { class: 'confirm-note' }, `「${c.title || '无标题'}」`),
    h('div', { class: 'confirm-detail' }, ...c.detail.map((d) => h('div', { class: 'confirm-item' },
      h('div', { class: 'set-hint' }, d.label),
      d.before && h('div', { class: 'confirm-before' }, d.before),
      d.after && h('div', { class: 'confirm-after' }, d.after)))),
    h('p', { class: 'set-hint' }, `允许后，在程序退出前对这条笔记的「${kind}」不再询问。修改可在 设置 → MCP 的调用记录里撤销。`),
    h('div', { class: 'dialog-foot' }, left, no, yes));
  el.addEventListener('cancel', (e) => { e.preventDefault(); answer(false); });
  el.addEventListener('keydown', (e) => { if (e.ctrlKey) e.stopPropagation(); });
  const tick = () => {
    const s = Math.max(0, Math.ceil((c.deadline - Date.now()) / 1000));
    left.textContent = `${s} 秒后自动拒绝${more ? `，另有 ${more} 项等待` : ''}`;
    if (!s) void refresh();
  };
  shown = { id: c.id, el, timer: setInterval(tick, 1000) };
  tick();
  document.body.append(el);
  el.showModal();
  no.focus();
}
