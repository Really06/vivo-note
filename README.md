# vivo-note

vivo 原子笔记的轻量桌面客户端（非官方，自用）。Windows，Wails v3（Go + 系统 WebView2），本地缓存、离线可编辑、自动同步。

- 安装：运行 `build/VivoNote-Setup-<版本>.exe`，先选普通安装（装在个人文件夹，不需要管理员权限）或管理员安装（默认 `C:\Program Files\VivoNote`），再选安装目录。升级直接再装一次；换目录时重新安装并选新位置，数据会跟着搬。卸载时可选保留或删除数据。
- 使用：`Ctrl+Alt+N`（可改）或托盘图标打开窗口；关闭窗口后进入轻量模式。设置：左下角齿轮或 `Ctrl+,`。
- 构建：`sh build.sh`（需要 Go、Node；首次先在 `frontend/` 执行 `npm ci`）；`sh build.sh installer` 同时生成安装程序（需要 Inno Setup 6：`winget install JRSoftware.InnoSetup`）。发新版要同时改 `settings.go` 的 `version` 和 `winres/winres.json`。改了图标或版本信息：`go run github.com/tc-hib/go-winres@v0.3.3 make --in winres/winres.json --arch amd64`。
- 测试：`go test ./...`，`cd frontend && npm test`。提交 PR 和合并到 main 时，GitHub 会自动跑同样的测试并试打安装包（`.github/workflows/test.yml`）；需要登录或真实笔记的联调只能在本机跑。
- 日志：数据目录下的 `app.log`（运行）、`crash.log`（崩溃堆栈）；`running.json` 仅运行期间存在，下次启动时还在说明上次没有正常退出。
- 数据目录：安装目录下的 `data`（凭证经 DPAPI 加密；`notes.db` 是本地笔记库，未加密；目录只允许当前用户和管理员访问）。开发构建 `build/VivoNote.exe` 与安装版共用同一份数据；从未安装过时用 `%LOCALAPPDATA%\VivoNote`。`VIVONOTE_DATA` 可临时指定其他位置。

## 文档

- `docs/PLAN.md`：方案、规则、进度
- `docs/ARCHITECTURE.md`：模块、接口约定、同步规则
- `docs/MCP.md`：外部 MCP 能力：调用方式、权限、工具、界面接口
- `docs/API.md`：vivo 接口、加密、正文格式、附件流程

## 联调工具（本机）

- `VIVONOTE_READONLY=1`：拦截一切写入，用真实账号看效果时用。
- `VIVONOTE_WEBVIEW_ARGS="--remote-debugging-port=9334 --remote-allow-origins=*"`：开调试端口，配合 `research/tools/shot.mjs` 截图、执行脚本。
- `go run ./cmd/devexport node research/tools/e2e_write.mjs`：端到端写入测试，只操作自己新建的测试笔记。
- `go run ./cmd/devexport node research/tools/e2e_mcp.mjs`：MCP 真机联调（先删除 数据目录的 `mcp.json` 恢复默认，轻量模式设为“立即”）。
- `go run ./cmd/devexport node research/tools/e2e_books.mjs`：笔记本与回收站联调，只操作自己新建的测试笔记本。
- `go run ./cmd/devexport node research/tools/probe_history.mjs`：历史版本接口的行为测试，只写自己新建的测试笔记，结束后移入回收站。
- `go run ./cmd/devexport node research/tools/export_corpus.mjs`：导出真实正文，再用 `go run ./cmd/devexport npm --prefix frontend test` 做往返测试，用完请删除数据目录下的 `corpus`（含私人内容）。改编辑器后务必重跑。
- `research/tools/mem.ps1`：统计程序及 WebView2 子进程内存。
- `research/assets/`、`research/pretty/`：官方前端资源，仅供本地分析，勿分发。
