// 界面调用后端的唯一入口。类型与方法见 docs/ARCHITECTURE.md。
import { Browser, Call, Events } from '@wailsio/runtime';

export interface State {
  loggedIn: boolean; needLogin: boolean; syncing: boolean; online: boolean;
  pending: number; lastSync: number; error: string;
  firstSync?: { done: number; total: number };
}
export interface Notebook { guid: string; name: string; parentGuid: string; color: string; sort: number; count: number }
export interface NotebookList { all: number; unfiled: number; trash: number; books: Notebook[] }
export interface NoteItem {
  guid: string; title: string; digest: string; notebookGuid: string;
  createTime: number; updateTime: number; stickTop: boolean; bgColor: string;
  type: number; encrypted: boolean; trashed: boolean; pending: boolean; thumb: string;
  /** 搜索命中正文时，命中处前后的文字；其它情况为空。 */
  snippet: string;
}
export interface Resource { guid: string; name: string; mime: string; category: number }
/** remoteRev：每当同步用远端版本替换本地标题或正文时加一，保存时带回以防覆盖。 */
export interface NoteDetail extends NoteItem { remoteRev: number; content: string; contentReady: boolean; resources: Resource[] }
export type Scope = 'all' | 'unfiled' | 'trash' | 'book';
export type Sort = 'update' | 'create';
export interface NoteQuery { scope: Scope; notebookGuid?: string; query?: string; sort: Sort }
export interface Draft { guid: string; remoteRev: number; title?: string; content?: string }
/** conflictGuid 非空表示编辑期间远端已更新，提交的内容另存成了这条新笔记。 */
export interface SaveResult { note: NoteItem; conflictGuid: string }
export interface ViewState { guid: string; scroll: number; openSettings?: boolean }
export interface Settings {
  autostart: boolean; startHidden: boolean; lightAfterMinutes: number; hotkey: string;
  theme: 'system' | 'light' | 'dark'; zoom: number; rememberWindow: boolean;
}
export interface AppInfo { version: string; dataDir: string; dbBytes: number; cacheBytes: number }

/** 未分类笔记的 notebookGuid。 */
export const UNFILED = '0';

export interface EventMap { state: State; 'prepare-close': unknown; 'open-settings': unknown; export: { done: number; total: number }; 'notes-changed': { guids: string[] } }

/** 后端通道：真实环境为 Wails，普通浏览器开发时为 mock。 */
export interface Backend {
  /** 默认调用 Service；以 Shell. 开头的由窗口外壳处理。 */
  call(method: string, args: unknown[]): Promise<unknown>;
  on<K extends keyof EventMap>(event: K, fn: (data: EventMap[K]) => void): void;
  resUrl(guid: string, thumb: boolean): string;
  openURL(url: string): void;
}

const wails: Backend = {
  call: (method, args) => Call.ByName(method.startsWith('Shell.') ? `main.${method}` : `vivonote/internal/service.Service.${method}`, ...args),
  on: (event, fn) => { Events.On(event, (e) => fn(e.data)); },
  resUrl: (guid, thumb) => `/res/${encodeURIComponent(guid)}${thumb ? '?thumb=1' : ''}`,
  openURL: (url) => { void Browser.OpenURL(url); },
};

let backend = wails;
// 生产构建时条件恒为假，mock 会被整体裁掉。
if (import.meta.env.DEV && !(window as { chrome?: { webview?: unknown } }).chrome?.webview) {
  backend = (await import('./mock')).createMock();
}

const call = <T>(method: string, ...args: unknown[]) => backend.call(method, args) as Promise<T>;

export const api = {
  getState: () => call<State>('GetState'),
  login: () => call<void>('Login'),
  logout: () => call<void>('Logout'),
  syncNow: () => call<void>('SyncNow'),
  // Go 的空切片可能编码为 null
  listNotebooks: async () => {
    const r = await call<NotebookList>('ListNotebooks');
    return { ...r, books: r.books ?? [] };
  },
  listNotes: async (q: NoteQuery) => (await call<NoteItem[] | null>('ListNotes', q)) ?? [],
  getNote: (guid: string) => call<NoteDetail>('GetNote', guid),
  saveNote: (draft: Draft) => call<SaveResult>('SaveNote', draft),
  createNote: (notebookGuid: string) => call<NoteDetail>('CreateNote', notebookGuid),
  trashNote: (guid: string) => call<void>('TrashNote', guid),
  restoreNote: (guid: string) => call<void>('RestoreNote', guid),
  moveNote: (guid: string, notebookGuid: string) => call<void>('MoveNote', guid, notebookGuid),
  setStickTop: (guid: string, on: boolean) => call<void>('SetStickTop', guid, on),
  createNotebook: (name: string, parentGuid: string) => call<Notebook>('CreateNotebook', name, parentGuid),
  renameNotebook: (guid: string, name: string) => call<void>('RenameNotebook', guid, name),
  deleteNotebook: (guid: string) => call<void>('DeleteNotebook', guid),
  getViewState: () => call<ViewState>('Shell.GetViewState'),
  getSettings: () => call<Settings>('Shell.GetSettings'),
  saveSettings: (s: Settings) => call<Settings>('Shell.SaveSettings', s),
  getAppInfo: () => call<AppInfo>('Shell.GetAppInfo'),
  openDataDir: () => call<void>('Shell.OpenDataDir'),
  createShortcut: () => call<void>('Shell.CreateShortcut'),
  clearImageCache: () => call<number>('Shell.ClearImageCache'),
  exportNotes: () => call<string>('Shell.ExportNotes'),
  saveImage: (guid: string) => call<boolean>('Shell.SaveImage', guid),
  uiReady: (v: ViewState) => call<void>('Shell.UIReady', v),
  addImage: (noteGuid: string, name: string, mime: string, dataBase64: string) =>
    call<{ guid: string; name: string }>('AddImage', noteGuid, name, mime, dataBase64),
};

export const on: Backend['on'] = (event, fn) => backend.on(event, fn);
export const resUrl = (guid: string, thumb = false) => backend.resUrl(guid, thumb);

/** 在系统浏览器中打开链接；只放行 http/https/mailto。 */
export function openLink(raw: string): boolean {
  let url: URL;
  try { url = new URL(raw.trim()); } catch { return false; }
  if (!['http:', 'https:', 'mailto:'].includes(url.protocol)) return false;
  backend.openURL(url.href);
  return true;
}
