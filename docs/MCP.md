# 外部 MCP 能力方案

状态：已实现并真机验收（2026-12-25）。只做 MCP，不做命令行版本。参照 [FileTerm](https://github.com/St0ff3l/fileterm)（MIT，2026-12-25 阅读提交 d5563a9 的源码）。只借鉴设计，不拷贝代码、文案和图标。

## 调用方式

```
Claude Code / Codex / …  ──stdio──▶  VivoNote.exe mcp  ──命名管道──▶  正在运行的 VivoNote（托盘/轻量模式）
                                      只转发，不碰数据                  唯一读写笔记库、判定权限、负责同步
```

| 环节 | FileTerm | 我们 | 原因 |
|---|---|---|---|
| 入口 | `fileterm mcp`，同一个 exe | 相同：`VivoNote.exe mcp` | 客户端配置最简单；GUI 子系统的 exe 不会弹黑窗，管道 stdio 已实测可用 |
| 连接主程序 | 127.0.0.1 随机端口 + 发现文件里的令牌 | 命名管道，仅当前 Windows 用户可连 | 不开端口，网页和其他用户连不上，也不必在磁盘上存令牌 |
| 主程序没运行 | 报错 | 由「通用 → 关闭窗口时」决定：留在托盘 → 自动在托盘启动，最多等 15 秒；直接退出 → 返回“原子笔记未运行” | 不另设开关；选了直接退出就说明不想让它在后台 |
| 断线 | 重连，在途写操作不重放 | 相同 | 避免重复写入 |

子命令在建日志、开笔记库、单实例判断之前分流。stdout 只输出协议内容。协议层用官方 Go SDK（`modelcontextprotocol/go-sdk`）。

同一 Windows 用户下的其他程序也能连上管道，这点与 FileTerm 相同，靠总开关和权限等级限制。

## 权限（在主程序判定，切换立即生效）

总开关默认**关闭**；打开后默认**只读**。

| 能力 | 只读 | 基础操作 | 完全访问 |
|---|---|---|---|
| 搜索、读取笔记，列出笔记本和待办 | 允许 | 允许 | 允许 |
| 新建笔记、末尾追加、添加待办、勾选待办 | 禁止 | 允许 | 允许 |
| 改文字（含改标题） | 禁止 | 每条笔记确认一次 | 允许 |
| 移动到其他笔记本、置顶 | 禁止 | 每条笔记确认一次 | 允许 |
| 移入最近删除 | 禁止 | 每条笔记确认一次 | 允许 |
| 永久删除、删除笔记本、读取加密笔记、读取凭证 | 不提供 | 不提供 | 不提供 |

**每条笔记确认一次**：按“笔记 + 操作类别（改文字 / 移动 / 删除）”记住允许结果，三类互不通用。到主程序退出、切换权限等级、关闭总开关或在设置页点“清除已确认”为止；拒绝和超时不记住。由 AI 新建的笔记，在同一有效期内改文字、移动、删除免确认。

**开放范围**（参照 FileTerm 的“所有连接 / 指定连接”），三选一：

| 选项 | 含义 | 以后新建的笔记本 |
|---|---|---|
| 所有笔记本 | 全部开放 | 自动开放 |
| 仅开放指定笔记本 | 只开放勾选的 | 不开放 |
| 不开放指定笔记本 | 除勾选的以外都开放 | 自动开放 |

- “未分类”作为一项参与勾选。勾选上级不自动包含子笔记本，界面提供一并勾选。
- 范围外的笔记对外表现为不存在；新建或移动到范围外的笔记本会被拒绝。最近删除里的笔记不开放。
- 需确认时唤起主窗口，显示操作和改动内容，120 秒内选择允许或拒绝。轻量模式下先重建窗口；待确认队列存在 Go 端，界面就绪后读取，不依赖一次性事件。
- 拒绝和超时返回独立错误码，明确写“未执行”，并收起确认框（FileTerm 把超时报成“结果未知”，确认框也可能残留，这里避开）。

## 工具（10 个，前缀 `vnote_`）

| 工具 | 说明 |
|---|---|
| `search_notes` | 关键词、笔记本、时间范围；返回标题、片段、guid，分页 |
| `list_notebooks` | 笔记本树和数量 |
| `get_note` | 正文转 Markdown；长文按 `offset` 续读；返回 `revision` |
| `list_todos` | 跨笔记汇总待办，可筛未完成、笔记本；每项有稳定编号 |
| `create_note` | 标题、Markdown 正文、笔记本 |
| `append_to_note` | 末尾追加 Markdown |
| `add_todos` | 向某条笔记的待办清单追加若干项 |
| `set_todo_done` | 勾选/取消，按待办编号 + 原文核对，对不上就拒绝 |
| `edit_note` | 改标题；或把一段原文精确替换为新文字，须唯一匹配 |
| `organize_note` | 移动笔记本、置顶、移入最近删除 |

- 不提供“整篇覆盖”：Markdown 装不下颜色、图片、表格等格式，覆盖会丢内容。所有写入都在原正文上局部修改。
- 写入必须带 `revision`，笔记已变则返回冲突，让客户端重新读取。
- 错误统一为 `{code, message, retryable, safeToRetry}`，都带 readOnlyHint / destructiveHint 等标注。
- 附件只返回名称，不返回图片内容。

## 不丢数据

1. 每次外部写入前，把原标题和正文存入 `agent_backups`，每条笔记留最近 20 份，可在调用记录里一键撤销。
2. 要写的笔记正在窗口里编辑时，先让界面保存，写入后编辑器自动重新载入。
3. 写入走现有本地库和同步流程，冲突规则不变。

## 设置页「MCP」

总开关 → 权限三选一卡片 → 能力对照表 → 开放范围三选一与笔记本勾选 → 接入配置（Claude Code、Codex、Antigravity、T3 Code，各有复制按钮，不自动改别人的配置文件）→ 最近调用记录（时间、客户端、工具、笔记标题、结果，可撤销写入）。

调用记录存 `mcp-calls.jsonl`，不记正文，满 2 MB 轮换一次。

页面写明：AI 读取的笔记内容会发送给对应的模型服务商。

## 模块与接口

```
main.go                 最先判断 os.Args[1]=="mcp"，进入 mcpcli.Run，不碰日志、笔记库、单实例
internal/noteedit       在 vivo 正文上做局部修改（纯函数）
internal/agent          主程序侧：配置、权限、范围、确认、工具执行、备份撤销、调用记录；Panel 供界面调用
internal/bridge         命名管道与逐行 JSON 协议（服务端 + 客户端）
internal/mcpcli         stdio MCP 服务端，把工具调用转发给 bridge
```

### noteedit

```go
type Todo struct { Index int; Text string; Done bool }        // Index 为正文中第几个 todo-item（含嵌套），从 0 起
func Todos(content string) []Todo
func SetTodo(content string, index int, text string, done bool) (string, error)   // text 与当前文字不符 → ErrMismatch
func AppendTodos(content string, items []string) string        // 有待办清单则接在最后一个顶层清单末尾，否则在正文末尾新建清单
func Append(content, html string) string
func ReplaceText(content, old, new string) (string, error)     // 同一段落内唯一匹配；ErrNotFound / ErrAmbiguous / ErrMultiline
func FromMarkdown(md string) string                            // 标题、段落、粗斜删、列表、待办、分割线、链接
```

只改动目标处的字节，其余原文逐字节不变。

### 界面方法 `vivonote/internal/agent.Panel`

```ts
interface AgentConfig { enabled: boolean; level: "read"|"basic"|"full"; scope: "all"|"only"|"except"; notebooks: string[] /* guid，"0" = 未分类 */ }
interface AgentStatus { config: AgentConfig; running: boolean; clients: {name: string; since: number}[]; grants: number; error: string }
interface AgentCall { id: string; time: number; client: string; tool: string; title: string /* 笔记标题，可空 */; summary: string; result: "ok"|"denied"|"timeout"|"error"|"unknown"; message: string; undoable: boolean; undone: boolean }
interface AgentConfirm { id: string; client: string; action: "edit"|"move"|"trash"; noteGuid: string; title: string; detail: {label: string; before: string; after: string}[]; deadline: number }
GetStatus(): AgentStatus
SaveConfig(c: AgentConfig): AgentStatus
ClearGrants(): void
ListCalls(offset: number, limit: number): {items: AgentCall[]; total: number}     // 新的在前
UndoCall(id: string): void
ClearCalls(): void
PendingConfirms(): AgentConfirm[]
AnswerConfirm(id: string, allow: boolean): void
ClientConfigs(): {name: string; hint: string; text: string}[]
FlushDone(id: string): void           // 回应 agent-flush
```

事件：`agent-status`（AgentStatus）、`agent-confirm`（队列变化，界面重新取 PendingConfirms）、`agent-call`（有新记录）、`agent-flush` `{id, guid}`（要写的笔记可能正在编辑，界面先保存再答复，2 秒内未答复照常继续，靠版本号兜底）。

### 写入与编辑器并存

外部写入在同一事务内：核对 `revision`（标题 + 正文的散列）→ 存备份 → 写入 → `remote_rev` 加一。这样编辑器里若有没存的旧内容，之后保存会走已有的“冲突副本”逻辑，两边都不丢。

## 验收

- Claude Code 能搜索、汇总待办；关闭总开关后立即失效；主程序未运行时按设置自动启动或报错。
- 三种开放范围各测一次，范围外的笔记搜不到、读不到、写不进。
- 基础操作：同一笔记第二次改文字不再询问，换成移动仍要询问；拒绝、超时、轻量模式下唤起均正确。
- 写入只用测试笔记验证，手机端核对格式；撤销后与原文逐字节一致。
