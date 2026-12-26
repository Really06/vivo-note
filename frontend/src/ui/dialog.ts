import { h } from './dom';

interface Options {
  title: string;
  text?: string;
  ok: string;
  danger?: boolean;
  /** 有此项时显示输入框，值为初始内容。 */
  value?: string;
  placeholder?: string;
  maxLength?: number;
}

/** 对话框。确定后执行 submit，成功才关闭；失败时留在原处显示原因，输入不丢。 */
export function openDialog(o: Options, submit: (value: string) => Promise<unknown>): void {
  const input = o.value === undefined ? null
    : h('input', { attrs: { type: 'text', value: o.value, placeholder: o.placeholder ?? '', 'aria-label': o.title, maxlength: String(o.maxLength ?? 200), spellcheck: 'false' } });
  const error = h('p', { class: 'dialog-error', attrs: { role: 'alert' } });
  const cancel = h('button', { class: 'dialog-btn', attrs: { type: 'button' }, on: { click: () => close() } }, '取消');
  const ok = h('button', { class: o.danger ? 'dialog-btn danger' : 'dialog-btn main', attrs: { type: 'submit' } }, o.ok);
  const form = h('form', {
    on: {
      submit: (e) => {
        e.preventDefault();
        void run();
      },
    },
  }, h('h2', {}, o.title), o.text && h('p', {}, o.text), input, error, h('div', { class: 'dialog-foot' }, cancel, ok));
  const el = h('dialog', { class: 'dialog' }, form);
  let busy = false;

  const close = () => { if (!busy) el.close(); };
  const run = async () => {
    const value = input?.value.trim() ?? '';
    if (busy || (input && !value)) { input?.focus(); return; }
    busy = ok.disabled = cancel.disabled = true;
    error.textContent = '';
    try {
      await submit(value);
      busy = false;
      el.close();
    } catch (e) {
      busy = ok.disabled = cancel.disabled = false;
      error.textContent = e instanceof Error && e.message ? e.message.slice(0, 160) : '操作失败，请重试';
      input?.focus();
    }
  };
  el.addEventListener('cancel', (e) => { if (busy) e.preventDefault(); });
  el.addEventListener('close', () => el.remove());
  // 全局快捷键（新建、搜索等）在对话框打开时不生效
  el.addEventListener('keydown', (e) => { if (e.ctrlKey) e.stopPropagation(); });
  document.body.append(el);
  el.showModal();
  if (input) { input.focus(); input.select(); } else cancel.focus();
}

/** 只读信息框。 */
export function openInfo(title: string, rows: [string, string][]): void {
  const ok = h('button', { class: 'dialog-btn main', attrs: { type: 'button' }, on: { click: () => el.close() } }, '关闭');
  const el = h('dialog', { class: 'dialog' }, h('h2', {}, title),
    h('dl', { class: 'info' }, ...rows.flatMap(([k, v]) => [h('dt', {}, k), h('dd', {}, v)])), h('div', { class: 'dialog-foot' }, ok));
  el.addEventListener('close', () => el.remove());
  document.body.append(el);
  el.showModal();
  ok.focus();
}
