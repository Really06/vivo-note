package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
)

var seq atomic.Int64

func testPipe() string {
	return fmt.Sprintf(`\\.\pipe\VivoNote-test-%d-%d-%d`, windows.GetCurrentProcessId(), time.Now().UnixNano(), seq.Add(1))
}

func listen(t *testing.T, pipe string, h Handler) *Server {
	t.Helper()
	s, err := Listen(pipe, "1", h, func() {})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close(0) })
	return s
}

func echo(_ context.Context, c Call) (any, *Error) {
	c.Progress("进度")
	return map[string]any{"tool": c.Tool, "client": c.Client, "args": c.Args}, nil
}

func newClient(t *testing.T, pipe string) *Client {
	c := NewClient(pipe, "1")
	t.Cleanup(c.Close)
	return c
}

func code(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return fmt.Sprint(err)
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for range 500 {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("等待超时:", what)
}

func TestRoundTripAndReconnect(t *testing.T) {
	pipe := testPipe()
	c := newClient(t, pipe)
	ctx := context.Background()
	if _, err := c.Call(ctx, Request{Tool: "x"}); !errors.Is(err, ErrNotRunning) {
		t.Fatal("没有监听时应报未运行", err)
	}
	s := listen(t, pipe, echo)
	var got atomic.Value
	big := `"` + strings.Repeat("长", 500000) + `"`
	res, err := c.Call(ctx, Request{Client: " 甲\n客户端 ", Tool: "t", Args: json.RawMessage(big), Progress: func(s string) { got.Store(s) }})
	if err != nil || !strings.Contains(string(res), "甲客户端") || !strings.Contains(string(res), big) {
		t.Fatal(len(res), err)
	}
	if got.Load() != "进度" {
		t.Error("没有收到进度")
	}
	if l := s.Clients(); len(l) != 1 || l[0].Name != "甲客户端" || l[0].Since == 0 {
		t.Error(l)
	}
	if _, err := Listen(pipe, "1", echo, func() {}); err == nil {
		t.Error("同名管道不能重复监听")
	}
	s.Close(time.Second)
	if _, err := c.Call(ctx, Request{Tool: "t"}); !errors.Is(err, ErrNotRunning) {
		t.Fatal("关闭后应报未运行", err)
	}
	listen(t, pipe, echo)
	if _, err := c.Call(ctx, Request{Tool: "t"}); err != nil {
		t.Fatal("应自动重连", err)
	}
	if _, err := c.Call(ctx, Request{Tool: "t", Args: json.RawMessage(`"` + strings.Repeat("a", maxLine) + `"`)}); code(err) != CodeInvalidArgument {
		t.Error("超长参数", err)
	}
	if _, err := c.Call(ctx, Request{Tool: "t"}); err != nil {
		t.Error("超长参数不应影响连接", err)
	}
}

func TestDisconnectInFlight(t *testing.T) {
	pipe := testPipe()
	var calls atomic.Int32
	entered := make(chan bool, 10)
	block := func(ctx context.Context, c Call) (any, *Error) {
		if calls.Add(1) == 1 || c.Tool == "always" {
			entered <- true
			<-ctx.Done()
			return nil, &Error{Code: CodeCancelled}
		}
		return "好", nil
	}
	for _, readOnly := range []bool{false, true} {
		calls.Store(0)
		s := listen(t, pipe, block)
		c := newClient(t, pipe)
		type result struct {
			res json.RawMessage
			err error
		}
		done := make(chan result, 1)
		go func() {
			res, err := c.Call(context.Background(), Request{Tool: "t", ReadOnly: readOnly})
			done <- result{res, err}
		}()
		<-entered
		// 只断开连接，不停止监听
		s.mu.Lock()
		for conn := range s.conns {
			conn.Close()
		}
		s.mu.Unlock()
		r := <-done
		if readOnly {
			if r.err != nil || string(r.res) != `"好"` || calls.Load() != 2 {
				t.Error("读操作应重试一次", r.err, calls.Load())
			}
		} else {
			var e *Error
			if !errors.As(r.err, &e) || e.Code != CodeOutcomeUnknown || e.SafeToRetry || e.Retryable || calls.Load() != 1 {
				t.Error("写操作不得重发", r.err, calls.Load())
			}
		}
		s.Close(0)
	}
}

func TestCancelReachesServer(t *testing.T) {
	pipe := testPipe()
	entered, cancelled := make(chan bool, 1), make(chan bool, 1)
	listen(t, pipe, func(ctx context.Context, _ Call) (any, *Error) {
		entered <- true
		<-ctx.Done()
		cancelled <- true
		return nil, &Error{Code: CodeCancelled}
	})
	c := newClient(t, pipe)
	ctx, cancel := context.WithCancel(context.Background())
	go func() { <-entered; cancel() }()
	if _, err := c.Call(ctx, Request{Tool: "t"}); !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
	select {
	case <-cancelled:
	case <-time.After(5 * time.Second):
		t.Fatal("服务端没有收到取消")
	}
	// 客户端进程退出同样视为取消
	go c.Call(context.Background(), Request{Tool: "t"})
	<-entered
	c.Close()
	select {
	case <-cancelled:
	case <-time.After(5 * time.Second):
		t.Fatal("断开后服务端没有取消")
	}
}

func TestGracefulClose(t *testing.T) {
	pipe := testPipe()
	entered, release := make(chan bool), make(chan bool)
	s := listen(t, pipe, func(context.Context, Call) (any, *Error) {
		entered <- true
		<-release
		return "写完", nil
	})
	c := newClient(t, pipe)
	go func() {
		<-entered
		time.AfterFunc(100*time.Millisecond, func() { close(release) })
		s.Close(5 * time.Second)
	}()
	if res, err := c.Call(context.Background(), Request{Tool: "t"}); err != nil || string(res) != `"写完"` {
		t.Error("关闭时应等进行中的调用返回", string(res), err)
	}
}

func TestLimits(t *testing.T) {
	pipe := testPipe()
	var running, most atomic.Int32
	s := listen(t, pipe, func(ctx context.Context, c Call) (any, *Error) {
		n := running.Add(1)
		defer running.Add(-1)
		for m := most.Load(); n > m && !most.CompareAndSwap(m, n); m = most.Load() {
		}
		time.Sleep(20 * time.Millisecond)
		return 1, nil
	})
	c := newClient(t, pipe)
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			if _, err := c.Call(context.Background(), Request{Tool: "t"}); err != nil {
				t.Error("多出的调用应排队", err)
			}
		})
	}
	wg.Wait()
	if most.Load() > maxInflight {
		t.Error("并发", most.Load())
	}
	var extra []*Client
	for range maxConns - 1 {
		e := newClient(t, pipe)
		if _, err := e.Call(context.Background(), Request{Tool: "t"}); err != nil {
			t.Fatal(err)
		}
		extra = append(extra, e)
	}
	over := newClient(t, pipe)
	if _, err := over.Call(context.Background(), Request{Tool: "t"}); code(err) != CodeBusy || !strings.Contains(err.Error(), "过多") {
		t.Error("第 9 条连接应拒绝", err)
	}
	extra[0].Close()
	waitFor(t, "释放名额", func() bool { return len(s.Clients()) < maxConns })
	if _, err := over.Call(context.Background(), Request{Tool: "t"}); err != nil {
		t.Error(err)
	}
}

func TestVersionMismatchAndGarbage(t *testing.T) {
	pipe := testPipe()
	listen(t, pipe, echo)
	raw := func(line string) *message {
		nc, err := winio.DialPipe(pipe, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer nc.Close()
		w := newWire(nc)
		_, _ = w.Write([]byte(line + "\n"))
		m, _ := w.recv()
		return m
	}
	for v, want := range map[string]string{"0": "请重启客户端", "2": "更新程序"} {
		if m := raw(`{"type":"hello","protocol":` + v + `}`); m == nil || m.Error == nil || m.Error.Code != CodeVersionMismatch || !strings.Contains(m.Error.Message, want) {
			t.Errorf("协议 %s: %+v", v, m)
		}
	}
	for _, s := range []string{"不是 JSON", `{"type":"request","id":1,"tool":"t"}`} {
		if m := raw(s); m != nil {
			t.Error("未握手的连接应直接断开", m)
		}
	}
	if _, err := newClient(t, pipe).Call(context.Background(), Request{Tool: "t"}); err != nil {
		t.Error(err)
	}
}

func TestPipeSecurity(t *testing.T) {
	name, err := PipeName()
	if err != nil || !strings.HasPrefix(name, `\\.\pipe\VivoNote-mcp-`) || len(name) != len(`\\.\pipe\VivoNote-mcp-`)+16 {
		t.Fatal(name, err)
	}
	pipe := testPipe()
	listen(t, pipe, echo)
	nc, err := winio.DialPipe(pipe, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer nc.Close()
	sd, err := windows.GetSecurityInfo(windows.Handle(nc.(interface{ Fd() uintptr }).Fd()), windows.SE_KERNEL_OBJECT,
		windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	sid, _ := currentSID()
	// 内置账户的 SID 会显示成缩写（如 LA），所以期望值也转换一遍再比
	want, err := windows.SecurityDescriptorFromString("D:P(A;;FA;;;" + sid.String() + ")")
	if err != nil {
		t.Fatal(err)
	}
	if got := sd.String(); !strings.HasSuffix(got, want.String()) || strings.Count(got, "(") != 1 {
		t.Error("只应允许当前用户", got)
	}
	if !ownedByMe(nc) {
		t.Error("所有者应为当前用户")
	}
}
