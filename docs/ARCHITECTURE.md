# 架构与模块约定

决定与规则见 [PLAN.md](PLAN.md)，接口见 [API.md](API.md)。原则：简单直接，不做多余抽象；注释和界面文字用简体中文。

```
main.go shell.go settings.go login.go   外壳：窗口、托盘、快捷键、设置、登录
internal/creds          DPAPI 凭证（已完成）
internal/vivo           接口客户端；类型与 API 接口见 types.go
internal/store          SQLite（modernc.org/sqlite，纯 Go，CGO 关闭）
internal/notemd         正文转 Markdown（导出用）
internal/syncer         同步引擎：拉取、推送、冲突
internal/service        绑定给界面的方法 + /res/ 附件 HTTP 处理
frontend/src/api.ts     界面调用后端的唯一入口（含浏览器内 mock）
frontend/src/editor/    编辑器（ProseMirror），与其它界面代码隔离
frontend/src/ui/        三栏界面
```

数据目录由 `internal/setup` 的 `DataDir` 决定（安装目录下的 `data` → 注册表 `HKCU\Software\VivoNote` 登记的位置 → `%LOCALAPPDATA%\VivoNote`）：`cred.bin`、`notes.db`、`res/`（附件缓存）、`webview/`、`app.log`。日志不得包含凭证和笔记内容。

## 界面调用的方法（Go `internal/service.Service`，前端用 `Call.ByName("vivonote/internal/service.Service.方法名", …)`）

类型用前端写法表示，JSON 字段名即此处名称；时间为毫秒。

```ts
interface State { loggedIn: boolean; needLogin: boolean; syncing: boolean; online: boolean; pending: number; lastSync: number; error: string; firstSync?: {done: number; total: number} }
interface Notebook { guid: string; name: string; parentGuid: string; color: string; sort: number; count: number }
interface NoteItem { guid: string; title: string; digest: string; notebookGuid: string; createTime: number; updateTime: number; stickTop: boolean; bgColor: string; type: number; encrypted: boolean; trashed: boolean; pending: boolean; thumb: string /* 首张图片资源 guid 或 "" */ }
interface NoteDetail extends NoteItem { remoteRev: number /* 每当标题或正文在编辑器之外被改（同步换成远端版本、外部工具写入、待办视图勾选或添加）时加一 */; content: string; contentReady: boolean; resources: {guid: string; name: string; mime: string; category: number}[] }

GetState(): State
Login(): void                       // 打开登录窗口
Logout(): void                      // 清除凭证，保留本地笔记
SyncNow(): void
ListNotebooks(): {all: number; unfiled: number; trash: number; todos: number /* 未完成待办总数 */; books: Notebook[]}
ListNotes(q: {scope: "all"|"unfiled"|"trash"|"book"; notebookGuid?: string; query?: string; sort: "update"|"create"}): NoteItem[]   // 置顶在前
GetNote(guid): NoteDetail
SaveNote(r: {guid: string; remoteRev: number; title?: string; content?: string}): {note: NoteItem; conflictGuid: string}
                                    // 与库中相同则什么都不做。remoteRev 与库中不符 = 编辑期间远端版本已写入：
                                    // 不覆盖原笔记，把提交的内容另存为冲突副本，conflictGuid 为副本 guid，否则为 ""
ListTodos(q: {filter: "open"|"done"|"all"; notebookGuid: string /* "" = 全部，"0" = 未分类 */; query: string}):
  {note: NoteItem; notebook: string /* 层级路径 */; open: number; done: number; editable: boolean; items: {index: number; text: string; done: boolean}[]}[]
                                    // 按笔记分组，置顶在前；只含正常、未加密、正文就绪的笔记，不计没有文字的空项。open/done 不受筛选影响
SetTodoDone(guid, index: number, text: string, done: boolean): void         // text 与第 index 项当前文字不符则报错，不写入
AddTodo(guid, text: string): void                                           // 接在最后一个清单末尾，没有清单则在正文末尾新建
CreateNote(notebookGuid: string): NoteDetail                                // 只写本地，内容和标题都为空时不上传
TrashNote(guid) RestoreNote(guid) MoveNote(guid, notebookGuid) SetStickTop(guid, on: boolean): void
CreateNotebook(name: string, parentGuid: string): Notebook   // parentGuid "" = 顶层；最多 3 级
RenameNotebook(guid: string, name: string): void              // 同时更新所有子孙的完整名
DeleteNotebook(guid: string): void                            // 连同子孙笔记本；笔记移到上级（顶层则为未分类），不删笔记
SetBgColor(guid: string, color: "101"…"105"): void           // 白 灰 黄 橙 蓝
ListHistory(guid): {guid: string; time: number; source: string}[]   GetHistory(guid, versionGuid): {title: string; content: string}
AddTable(noteGuid): {guid: string; name: string}              // 登记表格资源，name 写进正文
AddImage(noteGuid, name, mime, dataBase64): {guid: string; name: string}    // 先存本地，随后台同步上传
```

- 未分类的 notebookGuid 一律为 `"0"`；正文下载完成后发带该 guid 的 `notes-changed`。
- 正文图片靠 `filename` 与该笔记资源的 `name` 相等来对应，一般没有 guid 属性。新图片命名 `IMG_yyyyMMdd_HHmmssSSS_guid({资源guid}).{ext}`。
- `NoteItem.snippet: string`：仅在 ListNotes 带 query 且命中正文时非空，为命中处前后约 60 字的纯文本；界面用它代替摘要并高亮关键词。
- 笔记本的新建、重命名、删除必须联网，直接在云端完成后再同步到本地；失败时返回可直接显示的中文错误。
- 附件地址：`/res/{资源guid}`，缩略图 `/res/{资源guid}?thumb=1`。
- `SetTodoDone`、`AddTodo` 在一个事务里读出最新正文、局部修改、写回（`store.EditContent`），并让 `remoteRev` 加一：编辑器里没保存的旧内容之后保存时走冲突副本，不会盖掉勾选结果。界面在调用前先保存编辑器内容，写入后编辑器随 `notes-changed` 重新载入。云端有新正文尚未下载完时拒绝写入。
- 事件（Wails Event）：`state` 携带 State；`notes-changed` 携带 `{guids: string[]}`（空数组 = 整体刷新）。

## 窗口生命周期与轻量模式（外壳负责）

- 状态：窗口打开 → 隐藏（计时）→ 轻量（WebView2 已销毁）。设置存 `settings.json`：`lightAfterMinutes`，0 = 立即，-1 = 从不，默认 5。
- 销毁前外壳发事件 `prepare-close`；界面保存正文后调用 `UIReady({guid, scroll})`，外壳收到后才销毁。10 秒没有回应则不销毁，恢复为隐藏状态并记日志，稍后重试。
- 重新打开时界面调用 `GetViewState()` 取回 `{guid, scroll}` 并恢复。这两个方法在外壳的 `main.Shell` 服务上，不属于 `Service`。
- 隐藏与轻量状态下引擎按低频同步（`SetWindowOpen(false)`），重新打开时 `SetWindowOpen(true)` 并立即同步一次。

## 设置（外壳 `main.Shell`，存 `settings.json`）

```ts
interface Settings { autostart: boolean; startHidden: boolean; lightAfterMinutes: number; hotkey: string /* 空 = 停用 */; theme: "system"|"light"|"dark"; zoom: number /* 百分比 */; rememberWindow: boolean; closeAction: "tray"|"exit"; keymap: {template: string; overrides: Record<string, string[]>} /* 见 frontend/src/keys.ts */ }
GetSettings(): Settings
SaveSettings(s: Settings): Settings        // 立即生效；快捷键被占用等返回中文错误，且不改动原设置
GetAppInfo(): {lastCrash: {time: number; crashed: boolean; version: string} | null; version: string; dataDir: string; dbBytes: number; cacheBytes: number}
OpenDataDir(): void
OpenLog(): void
GetLogin(): {loggedAt: number; expires: number; soon: boolean}   // 事件 login-info 携带同样内容
Relogin(): void                            // 保存并关闭窗口 → 清 WebView cookie → 登录窗口；原凭证在新登录成功前有效
ClearImageCache(): number                  // 返回释放的字节数；未上传的图片不清
ExportNote(guid: string, format: "md"|"txt"): boolean  // 导出一条，取消返回 false
ExportPDF(guid: string, html: string): boolean   // html 由 frontend/src/print.ts 排好版，用系统 Edge 在后台转成 PDF
ExportNotes(): string                      // 选择目录后导出为 Markdown，返回目录；取消返回 ""。进度事件 export {done,total}
SaveImage(guid: string): boolean           // 另存图片，取消返回 false
```

主题由界面在 `<html data-theme="light|dark">` 上切换，CSS 只认这个属性，不直接用 prefers-color-scheme。

## 同步规则

- 基线 `lastUSN` 存在 meta 表。一轮同步 = 先拉取到最新，再推送本地改动。
- 拉取：从 `lastUSN` 起逐块取；整块写库与推进 `lastUSN` 在同一事务。正文变更（contentUpdateTime 或 USN 变化）的笔记随后用 GetContent 补正文，4 并发，可中断续传。加密笔记（encryptType!=0）不取正文。
- 本地行保存 `base_title/base_content/base_usn`（上次与服务端一致时的值）和脏标记。
- 推送：`lastUpdateCount` 用本轮拉取到的 updateCount；返回 50000 就重新拉取再试，最多 3 次。推送后立即更新基线。只发改过的字段。
- 冲突：某笔记本地有改动，且拉取后远端正文/标题与 base 不同 → 若本地与远端相同则视为一致；否则原笔记采用远端版本，本地版本另存为新笔记，标题加「（电脑冲突副本）」。改动字段互不相交（如远端只移动了笔记本）不算冲突。本地改过而远端被删除/进回收站：本地版本同样另存为新笔记，不丢弃。
- 首次改动某笔记前把原始 title/content 写入 backups 表。
- 任何路径都不调用永久删除。
- 401 → needLogin，停止轮询，保留本地改动。网络错误 → online=false，稍后重试。
- 轮询：窗口打开时 15 秒一次 getSyncState；窗口关闭时 5 分钟一次；本地改动后约 3 秒推送。

## 编辑器接口（`frontend/src/editor/index.ts`）

```ts
interface EditorHandle {
  load(html: string, opts: {readOnly: boolean}): {lossless: boolean}  // 重置撤销历史，不触发 onChange
  getHTML(): string
  isDirty(): boolean            // 与 load 时的归一化结果比较
  setReadOnly(b: boolean): void
  focus(): void
  destroy(): void
  textLength(): number
  state(): ToolbarState         // 当前选区的格式状态
  run(cmd: Command): void
  insertImage(filename: string): void
}
type Command =
  | {type: "undo"|"redo"|"bold"|"italic"|"underline"|"strike"|"bullet"|"ordered"|"todo"|"divider"|"clearFormat"}
  | {type: "heading"; level: 0|1|2|3} | {type: "align"; value: "left"|"center"|"right"}
  | {type: "indent"; delta: 1|-1} | {type: "fontSize"; px: number}
  | {type: "color"; value: string|null} | {type: "highlight"; value: string|null}
interface ToolbarState { bold: boolean; italic: boolean; underline: boolean; strike: boolean; heading: 0|1|2|3; align: "left"|"center"|"right"; fontSize: number; color: string|null; highlight: string|null; list: "bullet"|"ordered"|"todo"|null; canUndo: boolean; canRedo: boolean }
function createEditor(el: HTMLElement, opts: {onChange(): void; onState(s: ToolbarState): void; resUrl(guid: string, filename: string): string; onPasteImage(file: File): void; onOpenLink(url: string): void}): EditorHandle
```

- 若 `parse → serialize` 与原文语义不等（`lossless=false`），该笔记强制只读，保证不丢数据。

## 历史版本上报

vivo 的历史版本由客户端主动上报，云端每条笔记只留最新 10 个。`internal/store/history.go` 记录要上报的内容，`internal/syncer/history.go` 在每轮同步成功后上报：

- 标题或正文推送成功时，在同一事务里记下推送的内容和这段编辑之前的内容（`history` 表，每条笔记一行）。
- 停止编辑 10 分钟、连续编辑满 30 分钟或退出程序时上报。不像网页端那样每次离开笔记都上报，以免挤掉手机留下的版本。
- 先补报改动前的内容，再报改动后的内容；与前一版相同的跳过。
- 只是附加功能：断网留到下次；被拒绝则间隔加倍，5 次后放弃。都不影响同步状态。笔记被加密或永久删除时，待上报的明文一并删除。

## 安装程序

`installer/VivoNote.iss`（Inno Setup）负责界面和文件，其余由 `VivoNote.exe setup <命令>`（`internal/setup`）完成：

- `prepare`：在复制文件之前执行。通过命名事件让主程序保存并退出，结束 MCP 转发进程，把现有数据搬到 `<安装目录>\data` 并登记，更新开机自启的路径。任何一步失败都中止安装。
- 搬数据：同一磁盘直接改名；跨磁盘先复制、逐个核对，再删除原目录。文件修改时间要保留，登录到期时间可能由它推算。
- 两种安装方式：普通安装登记在 HKCU；管理员安装登记在 HKLM，可放进 Program Files，更新时自动沿用。从普通安装改为管理员安装时，会清掉原来的登记、快捷方式和程序文件。
- 管理员安装的 `data` 仍属于执行安装的账户：单独授予它写入权限，主程序始终以普通权限运行（安装完成后经资源管理器启动）。用另一个账户的管理员权限提权时，`prepare` 会拒绝，否则会找不到当前账户的数据。
- 向导使用 `windows11` 样式并指定微软雅黑：系统弹窗和 Tahoma、Segoe UI 在英文界面的 Windows 上会把中文替换成多种字体。`side.png`、`corner.png` 由 `winres/icon.png` 排版而成。
- 不接受：已有另一份笔记数据或其他程序 `data` 的文件夹、现有数据目录内部、Windows 文件夹、Program Files 本身、普通安装时的 Program Files 子文件夹、网络位置。
- `quit` / `clean` / `purge`：卸载时退出程序、清理注册表、（用户选择删除时）删除数据。静默卸载一律保留数据。
- `ChineseSimplified.isl` 取自 Inno Setup 官方仓库。
