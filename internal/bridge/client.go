package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"sync"
	"time"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
)

// ErrNotRunning 表示管道不存在：主程序没有运行，或总开关已关闭。
var ErrNotRunning = errors.New("原子笔记未运行")

var (
	errDisconnected = errors.New("连接已断开")
	errNotSent      = errors.New("连接在发送前已断开")
)

const (
	dialTimeout = 3 * time.Second
	idleTimeout = 10 * time.Minute // 空闲后断开，把连接名额让给其它会话，下次调用再连
)

// Request 是客户端发起的一次调用。
type Request struct {
	Client   string // 上层客户端名称，建立连接时使用
	Tool     string
	Args     json.RawMessage
	ReadOnly bool              // 只读调用断线后可以重试一次，写操作绝不自动重发
	Progress func(text string) // 可为 nil
}

// Client 是 mcp 子进程一侧。按需连接，断线后下次调用自动重连。
type Client struct {
	pipe, version string
	slots         chan struct{}

	mu   sync.Mutex
	conn *clientConn
}

func NewClient(pipe, version string) *Client {
	return &Client{pipe: pipe, version: version, slots: make(chan struct{}, maxInflight)}
}

// Close 断开连接。
func (c *Client) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.conn != nil {
		c.conn.Close()
		c.conn = nil
	}
}

// Call 执行一次调用。返回的错误是 ErrNotRunning、ctx 的错误或 *Error。
func (c *Client) Call(ctx context.Context, r Request) (json.RawMessage, error) {
	select {
	case c.slots <- struct{}{}:
		defer func() { <-c.slots }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	for try := 0; ; try++ {
		conn, err := c.connect(ctx, r.Client)
		if err != nil {
			return nil, err
		}
		res, err := conn.call(ctx, r)
		switch {
		case errors.Is(err, errNotSent) && try < 2, errors.Is(err, errDisconnected) && r.ReadOnly && try == 0:
			continue
		case errors.Is(err, errDisconnected) && !r.ReadOnly:
			return nil, &Error{CodeOutcomeUnknown, "与原子笔记的连接在执行期间断开，不确定是否已写入。请先重新读取笔记核对，不要直接重复这次操作。", false, false}
		case errors.Is(err, errNotSent), errors.Is(err, errDisconnected):
			return nil, &Error{CodeNotRunning, "与原子笔记的连接已断开，请稍后再试。未执行写入。", true, true}
		}
		return res, err
	}
}

// Connect 建立连接（已连接则直接返回）。管道不存在时返回 ErrNotRunning。
func (c *Client) Connect(ctx context.Context, name string) error {
	_, err := c.connect(ctx, name)
	return err
}

func (c *Client) connect(ctx context.Context, name string) (*clientConn, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.conn != nil && !c.conn.dead() {
		return c.conn, nil
	}
	c.conn = nil
	conn, err := dial(ctx, c.pipe, name, c.version)
	if err != nil {
		return nil, err
	}
	c.conn = conn
	return conn, nil
}

func dial(ctx context.Context, pipe, name, version string) (*clientConn, error) {
	dctx, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()
	nc, err := winio.DialPipeContext(dctx, pipe)
	switch {
	case errors.Is(err, windows.ERROR_FILE_NOT_FOUND):
		return nil, ErrNotRunning
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case errors.Is(err, windows.ERROR_ACCESS_DENIED):
		return nil, &Error{CodeInternal, "没有权限连接原子笔记，请确认它与 MCP 客户端以同一个 Windows 用户运行。未执行。", false, true}
	case err != nil:
		return nil, &Error{CodeBusy, "暂时连不上原子笔记，请稍后再试。未执行。", true, true}
	}
	if !ownedByMe(nc) {
		nc.Close()
		return nil, &Error{CodeInternal, "同名管道不属于当前用户，已拒绝连接。未执行。", false, true}
	}
	c := &clientConn{wire: newWire(nc), pending: map[int64]*pendingCall{}, closed: make(chan struct{})}
	_ = c.SetReadDeadline(time.Now().Add(helloTimeout))
	stop := context.AfterFunc(ctx, func() { c.Close() })
	err = c.send(&message{Type: "hello", Protocol: Protocol, Client: name, Version: version})
	var m *message
	if m, _ = c.recv(); m == nil { // 满员或版本不符时服务端可能在收到 hello 之前就已答复，所以发送失败也要读
		err = errors.Join(err, errDisconnected)
	} else {
		err = nil
	}
	if !stop() {
		c.Close()
		return nil, ctx.Err()
	}
	switch {
	case err != nil:
		c.Close()
		return nil, &Error{CodeBusy, "与原子笔记握手失败，请稍后再试。未执行。", true, true}
	case m.Error != nil:
		c.Close()
		return nil, m.Error
	case m.Type != "hello" || m.Protocol != Protocol:
		c.Close()
		return nil, &Error{CodeVersionMismatch, "MCP 连接程序与原子笔记的版本不一致，请重启客户端和原子笔记后再试。未执行。", false, true}
	}
	_ = c.SetReadDeadline(time.Time{})
	c.idle = time.AfterFunc(idleTimeout, c.closeIfIdle)
	go c.read()
	return c, nil
}

// ownedByMe 确认管道由当前用户创建，防止其他用户抢先占用同名管道来骗取内容。
func ownedByMe(c net.Conn) bool {
	f, ok := c.(interface{ Fd() uintptr })
	if !ok {
		return false
	}
	sd, err := windows.GetSecurityInfo(windows.Handle(f.Fd()), windows.SE_KERNEL_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		return false
	}
	owner, _, err := sd.Owner()
	me, err2 := currentSID()
	return err == nil && err2 == nil && owner != nil && owner.Equals(me)
}

type pendingCall struct {
	progress chan string
	done     chan *message
}

type clientConn struct {
	*wire
	closed chan struct{} // 读协程结束后关闭
	idle   *time.Timer

	mu      sync.Mutex
	next    int64
	pending map[int64]*pendingCall
	gone    bool // 不再接受新的调用
}

func (c *clientConn) dead() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.gone
}

func (c *clientConn) closeIfIdle() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.pending) == 0 {
		c.gone = true
		c.Close()
	}
}

func (c *clientConn) read() {
	defer close(c.closed)
	for {
		m, err := c.recv()
		c.mu.Lock()
		if err != nil {
			c.gone = true
			c.idle.Stop()
			c.mu.Unlock()
			c.Close()
			return
		}
		p := c.pending[m.ID]
		if m.Type == "response" {
			delete(c.pending, m.ID)
		}
		c.mu.Unlock()
		if p == nil {
			continue
		}
		switch m.Type {
		case "progress":
			select {
			case p.progress <- m.Text:
			default: // 来不及转发的进度可以丢
			}
		case "response":
			p.done <- m
		}
	}
}

func (c *clientConn) call(ctx context.Context, r Request) (json.RawMessage, error) {
	p := &pendingCall{progress: make(chan string, 4), done: make(chan *message, 1)}
	c.mu.Lock()
	if c.gone {
		c.mu.Unlock()
		return nil, errNotSent
	}
	c.next++
	id := c.next
	c.pending[id] = p
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.pending, id)
		if !c.gone {
			c.idle.Reset(idleTimeout)
		}
		c.mu.Unlock()
	}()
	switch err := c.send(&message{Type: "request", ID: id, Tool: r.Tool, Args: r.Args}); {
	case err == errTooLong:
		return nil, &Error{CodeInvalidArgument, "参数过长，请分多次写入。未执行。", false, true}
	case errors.Is(err, winio.ErrTimeout):
		return nil, errDisconnected
	case err != nil: // 管道已断：服务端没有收到完整的一行，不会执行
		return nil, errNotSent
	}
	finish := func(m *message) (json.RawMessage, error) {
		if m.Error != nil {
			return nil, m.Error
		}
		return m.Result, nil
	}
	for {
		select {
		case m := <-p.done:
			return finish(m)
		case text := <-p.progress:
			if r.Progress != nil {
				r.Progress(text)
			}
		case <-ctx.Done():
			_ = c.send(&message{Type: "cancel", ID: id})
			return nil, ctx.Err()
		case <-c.closed:
			select { // 结果可能刚好在断开前到达
			case m := <-p.done:
				return finish(m)
			default:
				return nil, errDisconnected
			}
		}
	}
}
