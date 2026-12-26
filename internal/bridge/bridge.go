// Package bridge 是 `VivoNote.exe mcp` 与主程序之间的命名管道，按行传输 JSON。
//
// 顺序：客户端发 hello → 服务端回 hello（或带 error）→ request / progress / response / cancel。
package bridge

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"sync"
	"time"

	"golang.org/x/sys/windows"
)

// Protocol 是管道协议版本，不兼容的改动才加一。
const Protocol = 1

const (
	maxLine      = 8 << 20
	maxConns     = 8
	maxInflight  = 4 // 每条连接
	helloTimeout = 5 * time.Second
	writeTimeout = 10 * time.Second
)

// 错误码，整个 MCP 链路共用。
const (
	CodeDisabled        = "DISABLED"
	CodeReadOnly        = "READ_ONLY"
	CodeNotFound        = "NOT_FOUND"
	CodeConflict        = "CONFLICT"
	CodeDenied          = "DENIED"
	CodeConfirmTimeout  = "CONFIRM_TIMEOUT"
	CodeInvalidArgument = "INVALID_ARGUMENT"
	CodeNotReady        = "NOT_READY"
	CodeNotRunning      = "NOT_RUNNING"
	CodeOutcomeUnknown  = "OUTCOME_UNKNOWN"
	CodeVersionMismatch = "VERSION_MISMATCH"
	CodeBusy            = "BUSY"
	CodeCancelled       = "CANCELLED"
	CodeInternal        = "INTERNAL"
)

// Error 是返回给外部程序的错误。Retryable 表示稍后原样再试可能成功，SafeToRetry 表示再试不会造成重复写入。
type Error struct {
	Code        string `json:"code"`
	Message     string `json:"message"`
	Retryable   bool   `json:"retryable"`
	SafeToRetry bool   `json:"safeToRetry"`
}

func (e *Error) Error() string { return e.Message }

type message struct {
	Type     string          `json:"type"`
	ID       int64           `json:"id,omitempty"`
	Protocol int             `json:"protocol,omitempty"` // hello
	Client   string          `json:"client,omitempty"`   // hello
	Version  string          `json:"version,omitempty"`  // hello
	Tool     string          `json:"tool,omitempty"`     // request
	Args     json.RawMessage `json:"args,omitempty"`     // request
	Text     string          `json:"text,omitempty"`     // progress
	Result   json.RawMessage `json:"result,omitempty"`   // response
	Error    *Error          `json:"error,omitempty"`    // response、hello
}

// currentSID 返回当前 Windows 用户的 SID。
func currentSID() (*windows.SID, error) {
	u, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, err
	}
	return u.User.Sid, nil
}

// PipeName 返回当前用户专用的管道名。
func PipeName() (string, error) {
	sid, err := currentSID()
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte("vivonote-mcp:" + sid.String()))
	return `\\.\pipe\VivoNote-mcp-` + hex.EncodeToString(sum[:8]), nil
}

var errTooLong = errors.New("消息过长")

// wire 在一条连接上收发消息；send 可并发调用，recv 只能由一个协程调用。
type wire struct {
	net.Conn
	r  *bufio.Reader
	mu sync.Mutex
}

func newWire(c net.Conn) *wire { return &wire{Conn: c, r: bufio.NewReaderSize(c, 64<<10)} }

func (w *wire) recv() (*message, error) {
	var line []byte
	for {
		part, err := w.r.ReadSlice('\n')
		if len(line)+len(part) > maxLine {
			return nil, errTooLong
		}
		line = append(line, part...)
		if err == bufio.ErrBufferFull {
			continue
		}
		if err != nil {
			return nil, err
		}
		m := &message{}
		return m, json.Unmarshal(line, m)
	}
}

// send 发送一条消息。除 errTooLong（什么都没发出）外，出错后连接已关闭。
func (w *wire) send(m *message) error {
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	b = append(b, '\n')
	if len(b) > maxLine {
		return errTooLong
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	_ = w.SetWriteDeadline(time.Now().Add(writeTimeout))
	if _, err := w.Write(b); err != nil {
		w.Close() // 可能只写出了半行，不能再用
		return err
	}
	return nil
}
