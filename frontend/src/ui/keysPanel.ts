// 设置页「快捷键」里可修改的部分：模板与逐项设置。
import { ACTIONS, addKey, comboOf, invalidReason, isCustom, keysOf, setKeys, TEMPLATES, type Keymap } from '../keys';
import { h } from './dom';
import { button, cards, group, row } from './form';
import { toast } from './toast';

export function keymapGroups(map: Keymap, hotkey: string, save: (m: Keymap) => void): HTMLElement[] {
  const custom = Object.keys(map.overrides).length;
  const names = [...new Set(ACTIONS.map((a) => a.group))];
  const pick = (id: string) => {
    save({ template: id, overrides: {} });
    if (custom) toast(`已切换模板，${custom} 项自定义已清除`, { label: '撤销', run: () => save(map) });
  };
  return [
    group('模板',
      h('div', { class: 'set-block' }, cards('快捷键模板', TEMPLATES.map((t) => ({ value: t.id, name: t.name, hint: t.hint })), map.template, pick, 2)),
      row('自定义', custom ? `在模板基础上修改了 ${custom} 项` : '点下面任意一项的 + 添加快捷键，点 × 去掉',
        custom ? button('恢复为模板', () => { save({ ...map, overrides: {} }); toast('已恢复', { label: '撤销', run: () => save(map) }); }, '', 'keys-reset') : null)),
    ...names.map((name) => group(name, ...ACTIONS.filter((a) => a.group === name).map((a) => {
      const keys = keysOf(map, a.id);
      const chips = keys.map((k) => h('span', { class: 'key-chip' }, k,
        h('button', { attrs: { type: 'button', title: `去掉 ${k}`, 'aria-label': `去掉 ${a.name} 的 ${k}`, 'data-key': `del-${a.id}-${k}` }, on: { click: () => save(setKeys(map, a.id, keys.filter((x) => x !== k))) } }, '×')));
      const add = recorder(`add-${a.id}`, `为「${a.name}」添加快捷键`, (combo) => {
        if (combo === hotkey) { toast(`${combo} 已用作全局快捷键`); return; }
        const { map: next, from } = addKey(map, a.id, combo);
        if (next === map) return;
        save(next);
        if (from) toast(`${combo} 已从「${from.name}」改给「${a.name}」`, { label: '撤销', run: () => save(map) });
      });
      return row(a.name, '', ...chips, add,
        isCustom(map, a.id) ? button('还原', () => save(setKeys(map, a.id, TEMPLATES.find((t) => t.id === map.template)?.keys[a.id] ?? [])), 'link', `undo-key-${a.id}`) : null);
    }))),
  ];
}

/** 「+」按钮：点击后等待按下组合键。 */
function recorder(key: string, label: string, done: (combo: string) => void): HTMLElement {
  const b = h('button', { class: 'key-add', attrs: { type: 'button', title: label, 'aria-label': label, 'data-key': key } }, '+');
  let active = false;
  const stop = () => { active = false; b.classList.remove('active'); b.textContent = '+'; };
  b.addEventListener('click', () => { active = true; b.classList.add('active'); b.textContent = '请按键，Esc 取消'; b.focus(); });
  b.addEventListener('blur', stop);
  b.addEventListener('keydown', (e) => {
    if (!active) return;
    e.preventDefault();
    e.stopPropagation();
    if (e.key === 'Escape') { stop(); return; }
    const combo = comboOf(e);
    if (!combo) return;
    const bad = invalidReason(combo);
    if (bad) { toast(bad); return; }
    stop();
    done(combo);
  });
  return b;
}
