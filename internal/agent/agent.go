// Package agent 是外部 MCP 能力的主程序一侧：配置、权限、范围、确认、工具执行、撤销和调用记录。
// 方案与接口见 docs/MCP.md。界面只能用到 Panel 的方法。
package agent

import (
	"context"
	"errors"
	"log"
	"sync"
	"time"

	"vivonote/internal/bridge"
	"vivonote/internal/store"
)

// Options 是主程序提供的依赖。除 Store、DataDir 外均可为零值。
type Options struct {
	Store        *store.Store
	DataDir      string
	Exe          string                      // 写进接入配置的程序路径
	Version      string                      // 程序版本
	LocalChanged func()                      // 有新的本地改动，安排同步
	Emit         func(name string, data any) // 向界面发送事件
	ShowWindow   func()                      // 唤起主窗口（轻量模式下重建），会在新协程里调用
	Pipe         string                      // 仅测试使用；为空则用当前用户的管道
	WindowOpen   func() bool                 // 界面是否存在（隐藏但未销毁也算），决定写入前要不要请它先保存
}

// Agent 持有全部状态。New 之后、界面事件可用时调用 Start，关闭笔记库之前调用 Close。
type Agent struct {
	Panel *Panel

	opt   Options
	st    *store.Store
	calls *callLog

	confirmTimeout, progressEvery, flushTimeout, grace time.Duration

	saving sync.Mutex // 串行化配置变更与服务启停，先于 mu 获取

	// mu 只保护内存状态，持有时不得访问 Store、发事件或等待。
	mu       sync.Mutex
	cfg      Config
	problem  string
	srv      *bridge.Server
	started  bool
	epoch    int // 授权每次失效时加一
	grants   map[grantKey]bool
	created  map[string]bool // 有效期内由外部程序新建的笔记
	confirms []*confirm
	flushes  map[string]chan struct{}
}

// New 读取配置和调用记录，不启动服务。
func New(opt Options) *Agent {
	if opt.LocalChanged == nil {
		opt.LocalChanged = func() {}
	}
	if opt.Emit == nil {
		opt.Emit = func(string, any) {}
	}
	if opt.ShowWindow == nil {
		opt.ShowWindow = func() {}
	}
	if opt.WindowOpen == nil {
		opt.WindowOpen = func() bool { return false }
	}
	a := &Agent{opt: opt, st: opt.Store, calls: openCallLog(opt.DataDir),
		confirmTimeout: 120 * time.Second, progressEvery: 10 * time.Second, flushTimeout: 2 * time.Second, grace: 2 * time.Second,
		grants: map[grantKey]bool{}, created: map[string]bool{}, flushes: map[string]chan struct{}{}}
	a.Panel = &Panel{a}
	var err error
	if a.cfg, err = loadConfig(opt.DataDir); err != nil {
		log.Println("读取 MCP 设置失败，按关闭处理:", err)
		a.problem = "MCP 设置文件损坏，已按关闭处理。重新打开并保存即可恢复。"
	}
	return a
}

// Start 在总开关打开时开始监听管道。
func (a *Agent) Start() {
	a.saving.Lock()
	defer a.saving.Unlock()
	a.mu.Lock()
	a.started = true
	a.mu.Unlock()
	a.applyServer()
}

// Close 停止服务，等进行中的写入结束。
func (a *Agent) Close() {
	a.saving.Lock()
	defer a.saving.Unlock()
	a.mu.Lock()
	a.started = false
	a.mu.Unlock()
	a.resetGrants()
	a.applyServer()
}

// applyServer 按当前配置启动或停止管道。调用方须持有 saving。
func (a *Agent) applyServer() {
	a.mu.Lock()
	want, srv := a.started && a.cfg.Enabled, a.srv
	if !want {
		a.srv = nil
	}
	a.mu.Unlock()
	switch {
	case !want && srv != nil:
		srv.Close(a.grace)
	case want && srv == nil:
		srv, err := a.listen()
		a.mu.Lock()
		a.srv = srv
		a.problem = ""
		if err != nil {
			a.problem = "MCP 服务启动失败，请重启原子笔记后再试。"
		}
		a.mu.Unlock()
		if err != nil {
			log.Println("MCP 管道监听失败:", err)
		}
	}
}

func (a *Agent) listen() (srv *bridge.Server, err error) {
	pipe := a.opt.Pipe
	if pipe == "" {
		if pipe, err = bridge.PipeName(); err != nil {
			return nil, err
		}
	}
	for range 5 { // 刚退出的旧进程可能还没释放管道
		if srv, err = bridge.Listen(pipe, a.opt.Version, a.handle, a.emitStatus); err == nil {
			return srv, nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	return nil, err
}

func (a *Agent) status() Status {
	a.mu.Lock()
	defer a.mu.Unlock()
	s := Status{Config: a.cfg, Running: a.srv != nil, Clients: []bridge.ClientInfo{}, Grants: len(a.grants) + len(a.created), Error: a.problem}
	if a.srv != nil {
		s.Clients = a.srv.Clients()
	}
	return s
}

func (a *Agent) emitStatus() { a.opt.Emit("agent-status", a.status()) }

// noteChanged 在写入成功后通知界面刷新并安排同步。
func (a *Agent) noteChanged(guid string) {
	a.opt.Emit("notes-changed", map[string][]string{"guids": {guid}})
	a.opt.LocalChanged()
}

// flush 请界面先保存正在编辑的内容。界面没有及时答复也照常继续，由 revision 核对兜底。
func (a *Agent) flush(ctx context.Context, guid string) {
	if !a.opt.WindowOpen() {
		return
	}
	id, ch := store.NewGUID(), make(chan struct{})
	a.mu.Lock()
	a.flushes[id] = ch
	a.mu.Unlock()
	a.opt.Emit("agent-flush", map[string]string{"id": id, "guid": guid})
	t := time.NewTimer(a.flushTimeout)
	defer t.Stop()
	select {
	case <-ch:
	case <-t.C:
	case <-ctx.Done():
	}
	a.mu.Lock()
	delete(a.flushes, id)
	a.mu.Unlock()
}

func (a *Agent) flushDone(id string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if ch := a.flushes[id]; ch != nil {
		close(ch)
		delete(a.flushes, id)
	}
}

func (a *Agent) undo(id string) error {
	guid, err := a.st.AgentBackupNote(id)
	if err == nil {
		a.flush(context.Background(), guid) // 有没保存的输入时先存下，随后会因笔记已变化而拒绝撤销
		err = a.st.AgentUndo(id)
	}
	if err != nil {
		for _, known := range []error{store.ErrNoBackup, store.ErrChanged, store.ErrUndoGone, store.ErrUndoLater} {
			if errors.Is(err, known) {
				return known
			}
		}
		log.Println("撤销 MCP 写入失败:", err)
		return errors.New("撤销失败，笔记没有改动，请稍后再试")
	}
	a.calls.undone(id)
	a.noteChanged(guid)
	a.opt.Emit("agent-call", nil)
	return nil
}
