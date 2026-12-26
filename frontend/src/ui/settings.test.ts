// @vitest-environment jsdom
import { beforeAll, expect, test } from 'vitest';

let accelerator: typeof import('./settings').accelerator;
beforeAll(async () => {
  window.matchMedia = (() => ({ matches: false, addEventListener() {} })) as never;
  ({ accelerator } = await import('./settings'));
});

const key = (code: string, mods = '') => ({ code, ctrlKey: mods.includes('c'), altKey: mods.includes('a'), shiftKey: mods.includes('s'), metaKey: mods.includes('m') });

test('快捷键录制：需要修饰键，功能键除外', () => {
  expect(accelerator(key('KeyN', 'ca'))).toBe('Ctrl+Alt+N');
  expect(accelerator(key('Digit1', 'cs'))).toBe('Ctrl+Shift+1');
  expect(accelerator(key('F9'))).toBe('F9');
  expect(accelerator(key('Space', 'm'))).toBe('Super+Space');
  expect(accelerator(key('KeyN'))).toBe('');
  expect(accelerator(key('KeyN', 's'))).toBe('');
  expect(accelerator(key('ControlLeft', 'c'))).toBe('');
});
