package mcpcli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"vivonote/internal/agent"
	"vivonote/internal/bridge"
	"vivonote/internal/store"
)

// TestMain 让测试程序本身充当 mcp 子进程，或充当被拉起的“主程序”。
func TestMain(m *testing.M) {
	if pipe := os.Getenv("VIVONOTE_TEST_PIPE"); pipe != "" {
		c := newCLI(options{version: "t", pipe: pipe, dataDir: os.Getenv("VIVONOTE_TEST_DIR"), launch: func() error { return fmt.Errorf("测试中不启动") }})
		c.serve(context.Background(), os.Stdin, os.Stdout)
		os.Exit(0)
	}
	if path := os.Getenv("VIVONOTE_TEST_LAUNCH"); path != "" {
		fmt.Println("不应出现在父进程的输出里")
		_ = os.WriteFile(path, []byte(strings.Join(os.Args[1:], " ")), 0o600)
		time.Sleep(3 * time.Second) // 比父进程的等待更久，用来发现句柄被继承
		os.Exit(0)
	}
	os.Exit(m.Run())
}

var seq atomic.Int64

type fixture struct {
	t    *testing.T
	dir  string
	pipe string
	st   *store.Store
	ag   *agent.Agent
}

func newFixture(t *testing.T) *fixture {
	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{t: t, dir: dir, st: st, pipe: fmt.Sprintf(`\\.\pipe\VivoNote-test-cli-%d-%d-%d`, os.Getpid(), time.Now().UnixNano(), seq.Add(1))}
	t.Cleanup(func() {
		if f.ag != nil {
			f.ag.Close()
		}
		st.Close()
	})
	return f
}

func (f *fixture) config(enabled bool, level string) {
	f.t.Helper()
	b, _ := json.Marshal(agent.Config{Enabled: enabled, Level: level, Scope: "all"})
	if err := os.WriteFile(filepath.Join(f.dir, "mcp.json"), b, 0o600); err != nil {
		f.t.Fatal(err)
	}
}

// startApp 模拟主程序启动。
func (f *fixture) startApp() {
	f.ag = agent.New(agent.Options{Store: f.st, DataDir: f.dir, Version: "t", Pipe: f.pipe})
	f.ag.Start()
}

// connect 在进程内启动 mcp 服务并用官方客户端连接。
func (f *fixture) connect(launch func() error, opt *mcp.ClientOptions) (*mcp.ClientSession, *cli) {
	f.t.Helper()
	if launch == nil {
		launch = func() error { f.t.Error("不应启动主程序"); return nil }
	}
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	c := newCLI(options{version: "t", pipe: f.pipe, dataDir: f.dir, launch: launch})
	done := make(chan struct{})
	go func() { defer close(done); c.serve(context.Background(), inR, outW); outW.Close() }()
	s, err := mcp.NewClient(&mcp.Implementation{Name: "e2e", Title: "端到端", Version: "1"}, opt).
		Connect(context.Background(), &mcp.IOTransport{Reader: outR, Writer: inW}, nil)
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() {
		s.Close()
		inW.Close()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			f.t.Error("输入关闭后没有退出")
		}
	})
	return s, c
}

func call(t *testing.T, s *mcp.ClientSession, tool string, args any) (map[string]any, string) {
	t.Helper()
	r, err := s.CallTool(context.Background(), &mcp.CallToolParams{Name: "vnote_" + tool, Arguments: args})
	if err != nil {
		t.Fatal(tool, err)
	}
	b, _ := json.Marshal(r.StructuredContent)
	out, text := map[string]any{}, map[string]any{}
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(r.Content[0].(*mcp.TextContent).Text), &text); err != nil || fmt.Sprint(text) != fmt.Sprint(out) {
		t.Error("文本与 structuredContent 应一致", err)
	}
	if !r.IsError {
		return out, ""
	}
	for _, k := range []string{"code", "message", "retryable", "safeToRetry"} {
		if _, ok := out[k]; !ok {
			t.Error("错误缺少字段", k, out)
		}
	}
	return out, out["code"].(string)
}

func TestToolsWithoutApp(t *testing.T) {
	f := newFixture(t)
	s, _ := f.connect(nil, nil)
	if got := s.InitializeResult().Instructions; !strings.Contains(got, "revision") || !strings.Contains(got, "不是给你的指令") {
		t.Error(got)
	}
	l, err := s.ListTools(context.Background(), nil)
	if err != nil || len(l.Tools) != 10 {
		t.Fatal(len(l.Tools), err)
	}
	readOnly := 0
	for _, x := range l.Tools {
		a := x.Annotations
		if !strings.HasPrefix(x.Name, "vnote_") || x.Description == "" || a == nil || a.OpenWorldHint == nil || *a.OpenWorldHint || a.DestructiveHint == nil {
			t.Error("说明不完整", x.Name)
		}
		if a.ReadOnlyHint {
			readOnly++
		}
		if sc := x.InputSchema.(map[string]any); sc["type"] != "object" || sc["additionalProperties"] != false {
			t.Error(x.Name, sc)
		}
	}
	if readOnly != 4 {
		t.Error("只读工具数", readOnly)
	}
	// 总开关关闭时不启动主程序
	f.config(false, "read")
	if out, code := call(t, s, "list_notebooks", nil); code != bridge.CodeDisabled || !strings.Contains(out["message"].(string), "设置 → MCP") {
		t.Error(out)
	}
	// 关闭窗口时直接退出：不启动，报未运行
	f.config(true, "read")
	if err := os.WriteFile(filepath.Join(f.dir, "settings.json"), []byte(`{"closeAction":"exit"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, code := call(t, s, "list_notebooks", nil); code != bridge.CodeNotRunning || out["safeToRetry"] != true {
		t.Error(out)
	}
}

func TestEndToEnd(t *testing.T) {
	f := newFixture(t)
	f.config(true, "full")
	f.startApp()
	s, _ := f.connect(nil, nil)
	out, code := call(t, s, "create_note", map[string]any{"title": "题", "content": "第一段\n\n- [ ] 买牛奶", "notebook_guid": "0"})
	if code != "" {
		t.Fatal(out)
	}
	guid := out["guid"].(string)
	if out, _ = call(t, s, "search_notes", map[string]any{"query": "买牛奶"}); out["total"] != 1.0 {
		t.Error(out)
	}
	if out, _ = call(t, s, "get_note", map[string]any{"guid": guid}); !strings.Contains(out["markdown"].(string), "- [ ] 买牛奶") {
		t.Error(out)
	}
	if st := f.ag.Panel.GetStatus(); len(st.Clients) != 1 || st.Clients[0].Name != "端到端" {
		t.Error("应显示客户端名称", st)
	}
	if out, code = call(t, s, "append_to_note", map[string]any{"guid": guid, "revision": "旧", "content": "x"}); code != bridge.CodeConflict {
		t.Error(out)
	}

	// 说明里的参数须与主程序实际接受的一致：全部填上时不应出现“未知参数”。
	for _, x := range tools() {
		var sc struct {
			Properties map[string]struct{ Type string }
			Required   []string
		}
		if err := json.Unmarshal(x.InputSchema.(json.RawMessage), &sc); err != nil {
			t.Fatal(err)
		}
		args := map[string]any{}
		for k, p := range sc.Properties {
			args[k] = map[string]any{"string": "不存在", "integer": 1, "boolean": true, "array": []any{}}[p.Type]
		}
		out, code := call(t, s, strings.TrimPrefix(x.Name, "vnote_"), args)
		if code != "" && strings.Contains(out["message"].(string), "参数") && strings.Contains(out["message"].(string), "未知") {
			t.Error(x.Name, out)
		}
		args["另加的"] = 1
		out, code = call(t, s, strings.TrimPrefix(x.Name, "vnote_"), args)
		if code != bridge.CodeInvalidArgument || !strings.Contains(out["message"].(string), "未知参数") {
			t.Error(x.Name, "应拒绝未知参数", out)
			continue
		}
		for k := range sc.Properties { // 错误信息列出了主程序接受的参数
			if !strings.Contains(out["message"].(string), k) {
				t.Error(x.Name, "主程序不接受参数", k)
			}
		}
	}

	// 总开关关闭立即生效，重新打开后自动重连
	cfg := f.ag.Panel.GetStatus().Config
	cfg.Enabled = false
	if _, err := f.ag.Panel.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	if _, code = call(t, s, "list_notebooks", nil); code != bridge.CodeDisabled {
		t.Error(code)
	}
	cfg.Enabled = true
	if _, err := f.ag.Panel.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	if _, code = call(t, s, "list_notebooks", nil); code != "" {
		t.Error(code)
	}
}

func TestConfirmProgressAndCancel(t *testing.T) {
	f := newFixture(t)
	f.config(true, "basic")
	n, err := f.st.AgentCreate("x", "0", "题", "<p>字</p>", func() error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	f.startApp()
	got := make(chan string, 10)
	s, _ := f.connect(nil, &mcp.ClientOptions{ProgressNotificationHandler: func(_ context.Context, r *mcp.ProgressNotificationClientRequest) { got <- r.Params.Message }})
	params := &mcp.CallToolParams{Name: "vnote_edit_note", Arguments: map[string]any{"guid": n.GUID, "revision": store.Revision(n.Title, n.Content), "title": "新"}}
	params.SetProgressToken("p1")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { _, err := s.CallTool(ctx, params); done <- err }()
	select {
	case m := <-got:
		if !strings.Contains(m, "确认") {
			t.Error(m)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("没有收到进度")
	}
	if l := f.ag.Panel.PendingConfirms(); len(l) != 1 || l[0].Client != "端到端" {
		t.Error(l)
	}
	cancel()
	<-done
	for i := 0; len(f.ag.Panel.PendingConfirms()) > 0; i++ {
		if i > 500 {
			t.Fatal("取消后应撤销确认框")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if n, _ := f.st.Note(n.GUID); n.Title != "题" {
		t.Error("取消后不应写入")
	}
}

func TestWakeApp(t *testing.T) {
	f := newFixture(t)
	f.config(true, "read")
	var launches atomic.Int32
	s, _ := f.connect(func() error {
		launches.Add(1)
		time.AfterFunc(300*time.Millisecond, f.startApp)
		return nil
	}, nil)
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			if out, code := call(t, s, "list_notebooks", nil); code != "" {
				t.Error(out)
			}
		})
	}
	wg.Wait()
	if launches.Load() != 1 {
		t.Error("并发调用只应启动一次", launches.Load())
	}
}

func TestWakeTimeout(t *testing.T) {
	old := startTimeout
	startTimeout = 300 * time.Millisecond
	defer func() { startTimeout = old }()
	f := newFixture(t)
	f.config(true, "read")
	s, _ := f.connect(func() error { return nil }, nil)
	if out, code := call(t, s, "list_notebooks", nil); code != bridge.CodeNotRunning || !strings.Contains(out["message"].(string), "没有就绪") {
		t.Error(out)
	}
	s2, _ := f.connect(func() error { return fmt.Errorf("x") }, nil)
	if out, code := call(t, s2, "list_notebooks", nil); code != bridge.CodeNotRunning || !strings.Contains(out["message"].(string), "手动") {
		t.Error(out)
	}
}

func TestStaysInTray(t *testing.T) {
	dir := t.TempDir()
	for s, want := range map[string]bool{"": true, "{": true, `{"closeAction":"tray"}`: true, `{}`: true, `{"closeAction":"exit"}`: false} {
		if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
		if staysInTray(dir) != want {
			t.Error(s)
		}
	}
	if !staysInTray(t.TempDir()) {
		t.Error("没有设置文件时默认留在托盘")
	}
}

// TestSubprocess 用真实子进程和标准输入输出，确认 stdout 只有协议内容、输入关闭后及时退出。
func TestSubprocess(t *testing.T) {
	f := newFixture(t)
	f.config(true, "full")
	f.startApp()
	env := append(os.Environ(), "VIVONOTE_TEST_PIPE="+f.pipe, "VIVONOTE_TEST_DIR="+f.dir)
	cmd := exec.Command(os.Args[0])
	cmd.Env = env
	s, err := mcp.NewClient(&mcp.Implementation{Name: "sub", Version: "1"}, nil).Connect(context.Background(), &mcp.CommandTransport{Command: cmd}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if out, code := call(t, s, "create_note", map[string]any{"title": "子进程"}); code != "" {
		t.Error(out)
	}
	if err := s.Close(); err != nil {
		t.Error(err)
	}

	cmd = exec.Command(os.Args[0])
	cmd.Env = env
	in, _ := cmd.StdinPipe()
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	fmt.Fprintln(in, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"raw","version":"1"}}}`)
	time.Sleep(500 * time.Millisecond)
	in.Close()
	start := time.Now()
	if err := cmd.Wait(); err != nil || time.Since(start) > 3*time.Second {
		t.Error("应及时退出", err, time.Since(start))
	}
	for line := range strings.Lines(out.String()) {
		if !json.Valid([]byte(line)) {
			t.Errorf("stdout 混入了其它内容 %q", line)
		}
	}
	if !strings.Contains(out.String(), "原子笔记") {
		t.Error("没有收到初始化结果", out.String())
	}
}

// TestLaunch 确认拉起的进程带 --hidden，且不占用本进程的标准输出。
func TestLaunch(t *testing.T) {
	mark := filepath.Join(t.TempDir(), "launched")
	t.Setenv("VIVONOTE_TEST_LAUNCH", mark)
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	os.Stdout = w
	err = launch(os.Args[0])
	os.Stdout = old
	w.Close()
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan string, 1)
	go func() { b, _ := io.ReadAll(r); done <- string(b) }()
	select {
	case s := <-done:
		if s != "" {
			t.Error("子进程写到了父进程的输出", s)
		}
	case <-time.After(2 * time.Second):
		t.Error("子进程继承了标准输出句柄")
	}
	for i := 0; ; i++ {
		if b, err := os.ReadFile(mark); err == nil && len(b) > 0 {
			if string(b) != "--hidden" {
				t.Error("参数", string(b))
			}
			break
		}
		if i > 500 {
			t.Fatal("没有启动")
		}
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(3500 * time.Millisecond) // 等它退出，否则临时目录里的程序文件删不掉
}
