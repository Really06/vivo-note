import { api } from '../api';
import { toast } from './toast';

export const IMAGE_TYPES = ['image/png', 'image/jpeg', 'image/gif', 'image/webp'];
const MAX_BYTES = 20 * 1024 * 1024;

const toBase64 = (file: File) => new Promise<string>((resolve, reject) => {
  const r = new FileReader();
  r.onload = () => resolve((r.result as string).split(',', 2)[1] ?? '');
  r.onerror = () => reject(r.error);
  r.readAsDataURL(file);
});

/** 检查并存入图片，返回资源；不合要求或失败时提示并返回 null。 */
export async function addImage(noteGuid: string, file: File): Promise<{ guid: string; name: string } | null> {
  if (!IMAGE_TYPES.includes(file.type)) { toast('只支持 PNG、JPG、GIF、WebP 图片'); return null; }
  if (file.size > MAX_BYTES) { toast('图片不能超过 20 MB'); return null; }
  if (!file.size) { toast('图片是空文件'); return null; }
  try {
    const ext = file.type.slice(6).replace('jpeg', 'jpg');
    return await api.addImage(noteGuid, file.name || `图片.${ext}`, file.type, await toBase64(file));
  } catch {
    toast('插入图片失败，请重试');
    return null;
  }
}
