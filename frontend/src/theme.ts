// 深浅色：由 <html data-theme> 决定。上次的选择存在 localStorage，让启动时不闪烁。
export type Theme = 'system' | 'light' | 'dark';

const system = matchMedia('(prefers-color-scheme: dark)');
let current = (localStorage.getItem('theme') as Theme | null) ?? 'system';

function apply(): void {
  document.documentElement.dataset.theme = current === 'system' ? (system.matches ? 'dark' : 'light') : current;
}

export function setTheme(t: Theme): void {
  current = t;
  localStorage.setItem('theme', t);
  apply();
}

system.addEventListener('change', apply);
apply();
