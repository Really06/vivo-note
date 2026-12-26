// 历史版本：左侧版本列表，右侧只读预览，可恢复。
import { api, resUrl, type HistoryItem, type NoteDetail } from '../api';
import { createEditor } from '../editor';
import { h } from './dom';
import { fullTime } from './format';

/** restore 在用户确认恢复时调用，负责写入正文。 */
export async function openHistory(note: NoteDetail, restore: (v: { title: string; content: string }) => void): Promise<void> {
  const list = h('div', { class: 'hist-list' }, h('p', { class: 'set-hint' }, '正在读取…'));
  const body = h('div', { class: 'hist-body' });
  const title = h('h3', { class: 'hist-title' });
  const use = h('button', { class: 'dialog-btn main', attrs: { type: 'button' } }, '恢复到这个版本');
  use.disabled = true;
  const close = () => el.close();
  const el = h('dialog', { class: 'dialog hist' },
    h('h2', {}, '历史版本'), h('div', { class: 'hist-main' }, list, h('div', { class: 'hist-view' }, title, body)),
    h('div', { class: 'dialog-foot' }, h('span', { class: 'set-hint confirm-left' }, '恢复后，手机上也会变成这个版本'),
      h('button', { class: 'dialog-btn', attrs: { type: 'button' }, on: { click: close } }, '关闭'), use));
  const images = new Map(note.resources.map((r) => [r.name, r.guid]));
  const view = createEditor(body, { onChange() {}, onState() {}, onPasteImage() {}, onOpenLink() {}, resUrl: (guid, name) => { const id = images.get(name) ?? guid; return id ? resUrl(id) : ''; } });
  view.load('', { readOnly: true });
  el.addEventListener('close', () => { view.destroy(); el.remove(); });
  document.body.append(el);
  el.showModal();

  let seq = 0;
  const show = async (v: HistoryItem, b: HTMLElement) => {
    const mine = ++seq;
    list.querySelector('.active')?.classList.remove('active');
    b.classList.add('active');
    use.disabled = true;
    title.textContent = '正在读取…';
    try {
      const d = await api.getHistory(note.guid, v.guid);
      if (mine !== seq) return;
      title.textContent = d.title || '无标题';
      const { lossless } = view.load(d.content, { readOnly: true });
      use.disabled = !lossless || d.content === note.content && d.title === note.title;
      use.onclick = () => { close(); restore(d); };
    } catch (e) {
      if (mine === seq) title.textContent = e instanceof Error ? e.message : '读取失败';
    }
  };
  try {
    const items = await api.listHistory(note.guid);
    list.replaceChildren(...(items.length ? items.map((v) => {
      const b = h('button', { class: 'hist-item', attrs: { type: 'button' }, on: { click: () => void show(v, b) } }, h('span', {}, fullTime(v.time)), h('span', { class: 'set-hint' }, v.source));
      return b;
    }) : [h('p', { class: 'set-hint' }, '云端还没有这条笔记的历史版本')]));
    if (items.length) await show(items[0], list.firstElementChild as HTMLElement);
  } catch (e) {
    list.replaceChildren(h('p', { class: 'dialog-error' }, e instanceof Error ? e.message : '读取失败'));
  }
}
