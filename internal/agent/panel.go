package agent

import (
	"encoding/json"
	"errors"
	"log"
	"strings"

	"vivonote/internal/bridge"
)

// Panel 绑定给界面，导出方法即界面可调用的全部内容，其它功能请写在 Agent 上。
type Panel struct{ a *Agent }

type Status struct {
	Config  Config              `json:"config"`
	Running bool                `json:"running"`
	Clients []bridge.ClientInfo `json:"clients"`
	Grants  int                 `json:"grants"`
	Error   string              `json:"error"`
}

type CallPage struct {
	Items []CallRecord `json:"items"`
	Total int          `json:"total"`
}

type ClientConfig struct {
	Name string `json:"name"`
	Hint string `json:"hint"`
	Text string `json:"text"`
}

func (p *Panel) GetStatus() Status { return p.a.status() }

// SaveConfig 保存并立即生效。
func (p *Panel) SaveConfig(c Config) (Status, error) { return p.a.setConfig(c) }

// ClearGrants 清除已记住的确认，等待中的确认框不受影响。
func (p *Panel) ClearGrants() {
	p.a.mu.Lock()
	p.a.clearGrantsLocked()
	p.a.mu.Unlock()
	p.a.emitStatus()
}

// ListCalls 返回调用记录，新的在前。
func (p *Panel) ListCalls(offset, limit int) (CallPage, error) {
	items, total := p.a.calls.page(max(offset, 0), min(max(limit, 1), 500))
	ids := make([]string, len(items))
	for i := range items {
		ids[i] = items[i].ID
	}
	have, err := p.a.st.AgentBackupIDs(ids)
	for i := range items {
		items[i].Undoable = have[items[i].ID] && !items[i].Undone
	}
	return CallPage{items, total}, err
}

// UndoCall 撤销一次写入；之后笔记又有改动时返回原因。
func (p *Panel) UndoCall(id string) error { return p.a.undo(id) }

// ClearCalls 清空调用记录（之后无法再从记录里撤销）。
func (p *Panel) ClearCalls() error {
	if err := p.a.calls.clear(); err != nil {
		log.Println("清空 MCP 调用记录失败:", err)
		return errors.New("调用记录无法清空，请稍后再试")
	}
	p.a.opt.Emit("agent-call", nil)
	return nil
}

func (p *Panel) PendingConfirms() []Confirm { return p.a.pendingConfirms() }

func (p *Panel) AnswerConfirm(id string, allow bool) error {
	o := outcomeDenied
	if allow {
		o = outcomeAllowed
	}
	if !p.a.resolve(id, o) {
		return errors.New("这个确认已经失效（超时、已取消或权限已改变），操作没有执行")
	}
	return nil
}

// FlushDone 回应 agent-flush：界面已保存正在编辑的内容。
func (p *Panel) FlushDone(id string) { p.a.flushDone(id) }

// ClientConfigs 返回各客户端的接入配置。只供复制，不改动别人的配置文件。
func (p *Panel) ClientConfigs() []ClientConfig {
	exe := p.a.opt.Exe
	server := map[string]any{"command": exe, "args": []string{"mcp"}}
	antigravity := map[string]any{"mcpServers": map[string]any{"vivonote": map[string]any{"command": exe, "args": []string{"mcp"}, "timeoutSeconds": 180}}}
	return []ClientConfig{
		{"Claude Code", "在终端执行一次，然后重新打开 Claude Code。",
			`claude mcp add --scope user vivonote -- "` + exe + `" mcp`},
		{"Codex", "加到 %USERPROFILE%\\.codex\\config.toml 末尾，然后重启 Codex。",
			"[mcp_servers.vivonote]\ncommand = " + encode(exe, "") + "\nargs = [\"mcp\"]\ntool_timeout_sec = 180"},
		{"Antigravity", "合并到 %USERPROFILE%\\.gemini\\config\\mcp_config.json 的 mcpServers 中，然后刷新 MCP 列表。",
			encode(antigravity, "  ")},
		{"T3 Code", "在 T3 Code 的 MCP 设置里新增一个服务器并填入下面的命令，也可以把它发给 T3 Code 里的助手，让助手添加。",
			encode(server, "  ")},
	}
}

// encode 输出 JSON，不转义 & < >。字符串的结果同时是合法的 TOML 基本字符串。
func encode(v any, indent string) string {
	var sb strings.Builder
	e := json.NewEncoder(&sb)
	e.SetEscapeHTML(false)
	e.SetIndent("", indent)
	_ = e.Encode(v)
	return strings.TrimSpace(sb.String())
}
