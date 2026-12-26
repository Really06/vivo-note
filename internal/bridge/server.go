package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/Microsoft/go-winio"
)

// Call 是服务端收到的一次调用。Progress 可随时向客户端报告进度。
type Call struct {
	Client   string
	Tool     string
	Args     json.RawMessage
	Progress func(text string)
}

// Handler 处理一次调用。客户端取消或断开时 ctx 结束。
type Handler func(ctx context.Context, c Call) (any, *Error)

// ClientInfo 是一条已握手的连接。
type ClientInfo struct {
	Name  string `json:"name"`
	Since int64  `json:"since"`
}

// Server 是主程序一侧，Listen 成功后即开始服务。
type Server struct {
	ln       net.Listener
	version  string
	handle   Handler
	onChange func() // 连接列表变化

	mu       sync.Mutex
	conns    map[*serverConn]bool
	draining bool
	calls    sync.WaitGroup
	loops    sync.WaitGroup
}

type serverConn struct {
	*wire
	info   ClientInfo // Since 为 0 表示尚未握手
	cancel context.CancelFunc
}

// Listen 创建管道：仅当前用户可连，拒绝远程连接，同名管道已存在时失败。
func Listen(pipe, version string, h Handler, onChange func()) (*Server, error) {
	sid, err := currentSID()
	if err != nil {
		return nil, err
	}
	ln, err := winio.ListenPipe(pipe, &winio.PipeConfig{ // go-winio 总是带 FILE_PIPE_REJECT_REMOTE_CLIENTS
		SecurityDescriptor: "O:" + sid.String() + "D:P(A;;FA;;;" + sid.String() + ")",
		InputBufferSize:    64 << 10,
		OutputBufferSize:   64 << 10,
	})
	if err != nil {
		return nil, err
	}
	s := &Server{ln: ln, version: version, handle: h, onChange: onChange, conns: map[*serverConn]bool{}}
	s.loops.Add(1)
	go s.accept()
	return s, nil
}

// Clients 返回已连接的客户端，先连的在前。
func (s *Server) Clients() []ClientInfo {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []ClientInfo{}
	for c := range s.conns {
		if c.info.Since != 0 {
			out = append(out, c.info)
		}
	}
	slices.SortFunc(out, func(a, b ClientInfo) int {
		if a.Since != b.Since {
			return int(a.Since - b.Since)
		}
		return strings.Compare(a.Name, b.Name)
	})
	return out
}

// Close 停止监听，最多等 grace 让进行中的调用返回结果，然后断开全部连接。
func (s *Server) Close(grace time.Duration) {
	s.mu.Lock()
	s.draining = true
	s.mu.Unlock()
	s.ln.Close()
	done := make(chan struct{})
	go func() { s.calls.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(grace):
	}
	s.mu.Lock()
	for c := range s.conns {
		c.cancel()
		c.Close()
	}
	s.mu.Unlock()
	s.loops.Wait()
}

func (s *Server) accept() {
	defer s.loops.Done()
	for {
		conn, err := s.ln.Accept()
		if errors.Is(err, net.ErrClosed) || errors.Is(err, winio.ErrPipeListenerClosed) {
			return
		}
		if err != nil {
			log.Println("MCP 管道接受连接失败:", err)
			time.Sleep(200 * time.Millisecond)
			continue
		}
		ctx, cancel := context.WithCancel(context.Background())
		c := &serverConn{wire: newWire(conn), cancel: cancel}
		s.mu.Lock()
		full, draining := len(s.conns) >= maxConns, s.draining
		if !full && !draining {
			s.conns[c] = true
			s.loops.Add(1)
		}
		s.mu.Unlock()
		switch {
		case draining:
			cancel()
			c.Close()
		case full:
			cancel()
			go func() {
				_ = c.send(&message{Type: "hello", Protocol: Protocol, Error: &Error{CodeBusy,
					"同时连接原子笔记的 MCP 客户端过多（最多 8 个），请关闭不用的客户端后再试。未执行。", true, true}})
				c.Close()
			}()
		default:
			go s.serve(ctx, c)
		}
	}
}

func (s *Server) serve(ctx context.Context, c *serverConn) {
	defer s.loops.Done()
	var calls sync.WaitGroup
	defer func() {
		c.cancel()
		c.Close()
		calls.Wait()
		s.mu.Lock()
		delete(s.conns, c)
		s.mu.Unlock()
		if c.info.Since != 0 {
			s.onChange()
		}
	}()
	_ = c.SetReadDeadline(time.Now().Add(helloTimeout))
	m, err := c.recv()
	if err != nil || m.Type != "hello" {
		return
	}
	reply := &message{Type: "hello", Protocol: Protocol, Version: s.version}
	if m.Protocol != Protocol {
		text := "MCP 连接程序的版本较旧，请重启客户端（例如 Claude Code）后再试。未执行。"
		if m.Protocol > Protocol {
			text = "正在运行的原子笔记版本较旧，请退出并重新打开原子笔记（必要时更新程序）后再试。未执行。"
		}
		reply.Error = &Error{CodeVersionMismatch, text, false, true}
	}
	if c.send(reply) != nil || reply.Error != nil {
		return
	}
	_ = c.SetReadDeadline(time.Time{})
	s.mu.Lock()
	c.info = ClientInfo{cleanName(m.Client), time.Now().UnixMilli()}
	s.mu.Unlock()
	s.onChange()

	var mu sync.Mutex
	running := map[int64]context.CancelFunc{}
	for {
		m, err := c.recv()
		if err != nil {
			return
		}
		switch m.Type {
		case "cancel":
			mu.Lock()
			if cancel := running[m.ID]; cancel != nil {
				cancel()
			}
			mu.Unlock()
		case "request":
			mu.Lock()
			busy := len(running) >= maxInflight || running[m.ID] != nil
			callCtx, cancel := context.WithCancel(ctx)
			if !busy {
				running[m.ID] = cancel
			}
			mu.Unlock()
			if busy {
				cancel()
				_ = c.send(&message{Type: "response", ID: m.ID, Error: &Error{CodeBusy, "同时进行的调用过多，请等前面的完成后再试。未执行。", true, true}})
				continue
			}
			if !s.begin() {
				cancel()
				_ = c.send(&message{Type: "response", ID: m.ID, Error: &Error{CodeNotRunning, "原子笔记正在关闭 MCP 服务，请稍后再试。未执行。", true, true}})
				mu.Lock()
				delete(running, m.ID)
				mu.Unlock()
				continue
			}
			calls.Add(1)
			go func() {
				defer calls.Done()
				defer s.calls.Done()
				resp := s.call(callCtx, c, m)
				cancel()
				mu.Lock()
				delete(running, m.ID)
				mu.Unlock()
				if err := c.send(resp); err == errTooLong {
					_ = c.send(&message{Type: "response", ID: m.ID, Error: &Error{CodeInternal, "结果过大，请减小 limit 后再读。", false, true}})
				}
			}()
		}
	}
}

// begin 登记一次调用；正在关闭时返回 false。
func (s *Server) begin() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.draining {
		s.calls.Add(1)
	}
	return !s.draining
}

func (s *Server) call(ctx context.Context, c *serverConn, m *message) *message {
	resp := &message{Type: "response", ID: m.ID}
	v, e := s.handle(ctx, Call{Client: c.info.Name, Tool: m.Tool, Args: m.Args, Progress: func(text string) {
		_ = c.send(&message{Type: "progress", ID: m.ID, Text: text})
	}})
	if e == nil {
		var err error
		if resp.Result, err = json.Marshal(v); err != nil {
			e = &Error{CodeInternal, "结果无法编码。", false, false}
		}
	}
	resp.Error = e
	return resp
}

// cleanName 去掉控制字符并限制长度，名称会显示在确认框里。
func cleanName(s string) string {
	r := []rune(strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, s)))
	if len(r) == 0 {
		return "未知客户端"
	}
	return string(r[:min(len(r), 60)])
}
