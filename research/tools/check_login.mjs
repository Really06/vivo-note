import { VivoNoteClient } from '../lib/client.mjs';
const c = new VivoNoteClient({ token: process.env.VIVO_TOKEN, openId: process.env.VIVO_OPENID });
console.log('凭证有效, updateCount =', await c.usn());
