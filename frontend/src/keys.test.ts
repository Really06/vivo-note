import { expect, test } from 'vitest';
import { ACTIONS, addKey, comboOf, DEFAULT_KEYMAP, invalidReason, isCustom, keysOf, lookup, setKeys, TEMPLATES } from './keys';

const ev = (code: string, mods = '') => ({ code, ctrlKey: mods.includes('c'), altKey: mods.includes('a'), shiftKey: mods.includes('s'), metaKey: mods.includes('m') });

test('默认模板与官方网页版一致', () => {
  const id = (k: string) => lookup(DEFAULT_KEYMAP).get(k)?.id;
  expect(Object.fromEntries(['Ctrl+D', 'Ctrl+L', 'Ctrl+E', 'Ctrl+R', 'Ctrl+Shift+E', 'Ctrl+Shift+H', 'Ctrl+Shift+C', 'Ctrl+Alt+C', 'Ctrl+Shift+V', 'Ctrl+Alt+V', 'Ctrl+=', 'Ctrl+-', 'Ctrl+0', 'Ctrl+B', 'Ctrl+I', 'Ctrl+U', 'Ctrl+Z', 'Ctrl+Y', 'Ctrl+Shift+Z'].map((k) => [k, id(k)]))).toEqual({
    'Ctrl+D': 'todo', 'Ctrl+L': 'left', 'Ctrl+E': 'center', 'Ctrl+R': 'right', 'Ctrl+Shift+E': 'strike', 'Ctrl+Shift+H': 'highlight',
    'Ctrl+Shift+C': 'copyFormat', 'Ctrl+Alt+C': 'copyFormat', 'Ctrl+Shift+V': 'pasteFormat', 'Ctrl+Alt+V': 'pasteFormat',
    'Ctrl+=': 'zoomIn', 'Ctrl+-': 'zoomOut', 'Ctrl+0': 'zoomReset', 'Ctrl+B': 'bold', 'Ctrl+I': 'italic', 'Ctrl+U': 'underline', 'Ctrl+Z': 'undo', 'Ctrl+Y': 'redo', 'Ctrl+Shift+Z': 'redo',
  });
});

test.each(TEMPLATES.map((t) => [t.name, t] as const))('模板 %s 没有重复或无效的组合', (_n, t) => {
  const all = Object.values(t.keys).flat();
  expect(new Set(all).size).toBe(all.length);
  expect(all.map(invalidReason).filter(Boolean)).toEqual([]);
  expect(Object.keys(t.keys).filter((id) => !ACTIONS.some((a) => a.id === id))).toEqual([]);
});

test('识别按键：按键位而不是字符', () => {
  expect(comboOf(ev('KeyD', 'c'))).toBe('Ctrl+D');
  expect(comboOf(ev('Digit5', 'as'))).toBe('Alt+Shift+5');
  expect(comboOf(ev('Numpad0', 'c'))).toBe('Ctrl+0');
  expect(comboOf(ev('NumpadAdd', 'c'))).toBe('Ctrl+=');
  expect(comboOf(ev('Backslash', 'c'))).toBe('Ctrl+\\');
  expect(comboOf(ev('ControlLeft', 'c'))).toBe('');
  expect(comboOf(ev('KeyD', 'cm'))).toBe('');
});

test('修改：抢占、去掉、与模板相同时不算自定义', () => {
  const { map, from } = addKey(DEFAULT_KEYMAP, 'divider', 'Ctrl+D');
  expect(from?.id).toBe('todo');
  expect(keysOf(map, 'todo')).toEqual([]);
  expect(lookup(map).get('Ctrl+D')?.id).toBe('divider');
  const back = setKeys(setKeys(map, 'divider', []), 'todo', ['Ctrl+D']);
  expect(isCustom(back, 'todo') || isCustom(back, 'divider')).toBe(false);
  expect(invalidReason('Ctrl+C')).not.toBe('');
  expect(invalidReason('D')).not.toBe('');
  expect(invalidReason('F5')).toBe('');
});
