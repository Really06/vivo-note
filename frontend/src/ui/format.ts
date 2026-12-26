import type { NoteItem } from '../api';

/** 列表日期：当天「21:50」，当年「12月2日」，往年「2025/12/29」。 */
export function listDate(ms: number, now = new Date()): string {
  if (!ms) return '';
  const d = new Date(ms);
  if (d.toDateString() === now.toDateString()) return `${d.getHours()}:${pad(d.getMinutes())}`;
  return d.getFullYear() === now.getFullYear()
    ? `${d.getMonth() + 1}月${d.getDate()}日`
    : `${d.getFullYear()}/${d.getMonth() + 1}/${d.getDate()}`;
}

const pad = (n: number) => String(n).padStart(2, '0');

export function fullTime(ms: number): string {
  if (!ms) return '';
  const d = new Date(ms);
  return `${d.getFullYear()}年${d.getMonth() + 1}月${d.getDate()}日 ${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

/** 列表显示的标题和摘要；没有标题时用摘要首行代替标题。 */
export function headline(n: NoteItem): { title: string; digest: string } {
  const lines = n.digest.split(/\r?\n/).map((s) => s.trim()).filter(Boolean);
  const title = n.title.trim() || lines.shift() || '';
  const digest = n.encrypted ? '加密笔记' : lines.join(' ');
  return { title: title || (n.encrypted ? '加密笔记' : '无标题'), digest };
}

// 官方 SKIN_TYPE：101 白 102 灰 103 黄 104 红 105 蓝，其余编号是图片背景，这里用相近的纯色代替。
const SKINS = new Set(['102', '103', '104', '105', '1', '3', '4', '6', '7', '8', '9', '10', '12', '13', '14', '15']);

/** 笔记背景对应的 CSS 类；白色和未知编号返回空串。 */
export const skinClass = (bg: string) => (SKINS.has(bg) ? `skin-${bg}` : '');

/** 剩余时间：「约 2 天后」「约 5 小时后」；已过为「已」。 */
export function leftText(ms: number): string {
  if (ms <= 0) return '已';
  const hours = ms / 3_600_000;
  return hours < 24 ? `约 ${Math.max(1, Math.floor(hours))} 小时后` : `约 ${Math.round(hours / 24)} 天后`;
}
