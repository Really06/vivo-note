// Package mcpcli 是 `VivoNote.exe mcp`：标准输入输出上的 MCP 服务，把工具调用经命名管道转发给主程序。
// 本进程不打开笔记库，也不写日志；标准输出只有协议内容。
package mcpcli

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"vivonote/internal/bridge"
)

// Run 运行到标准输入关闭为止，返回进程退出码。
func Run(version string) int {
	pipe, err := bridge.PipeName()
	if err != nil {
		return 1
	}
	exe, err := os.Executable()
	if err != nil {
		return 1
	}
	c := newCLI(options{
		version: version, pipe: pipe, dataDir: filepath.Join(os.Getenv("LOCALAPPDATA"), "VivoNote"),
		launch: func() error { return launch(exe) },
	})
	c.serve(context.Background(), os.Stdin, os.Stdout)
	return 0
}

type options struct {
	version, pipe, dataDir string
	launch                 func() error // 在托盘启动主程序
}

type cli struct {
	options
	client   *bridge.Client
	starting chan struct{} // 容量 1：同一时间只有一个调用在启动主程序
	launched time.Time     // 上次启动的时间，持有 starting 时访问
}

func newCLI(o options) *cli {
	return &cli{options: o, client: bridge.NewClient(o.pipe, o.version), starting: make(chan struct{}, 1)}
}

const exitGrace = time.Second // 输入关闭后等协议层收尾的时间

// serve 在 in 关闭时取消全部调用并返回。
func (c *cli) serve(ctx context.Context, in io.ReadCloser, out io.Writer) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer c.client.Close()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = c.server().Run(ctx, &mcp.IOTransport{Reader: &eofReader{in, cancel}, Writer: keepOpen{out}})
	}()
	select {
	case <-done:
	case <-ctx.Done():
		select {
		case <-done:
		case <-time.After(exitGrace):
		}
	}
}

// eofReader 在读到结尾或出错时调用 onEnd。
type eofReader struct {
	io.ReadCloser
	onEnd func()
}

func (r *eofReader) Read(p []byte) (int, error) {
	n, err := r.ReadCloser.Read(p)
	if err != nil {
		r.onEnd()
	}
	return n, err
}

type keepOpen struct{ io.Writer }

func (keepOpen) Close() error { return nil }

func (c *cli) server() *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "vivonote", Title: "原子笔记", Version: c.version}, &mcp.ServerOptions{
		Instructions: instructions,
		Capabilities: &mcp.ServerCapabilities{Tools: &mcp.ToolCapabilities{}},
	})
	for _, t := range tools() {
		s.AddTool(t, func(ctx context.Context, r *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return c.call(ctx, t, r)
		})
	}
	return s
}

func (c *cli) call(ctx context.Context, t *mcp.Tool, r *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	steps := 0
	progress := func(text string) {
		if token := r.Params.GetProgressToken(); token != nil {
			steps++
			_ = r.Session.NotifyProgress(ctx, &mcp.ProgressNotificationParams{ProgressToken: token, Progress: float64(steps), Message: text})
		}
	}
	req := bridge.Request{Tool: t.Name, Args: r.Params.Arguments, ReadOnly: t.Annotations.ReadOnlyHint, Progress: progress}
	if info := r.ClientInfo(); info != nil {
		if req.Client = info.Title; req.Client == "" {
			req.Client = info.Name
		}
	}
	res, err := c.client.Call(ctx, req)
	if errors.Is(err, bridge.ErrNotRunning) {
		if err = c.wake(ctx, req.Client, progress); err == nil {
			res, err = c.client.Call(ctx, req)
		}
	}
	if err == nil {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(res)}}, StructuredContent: res}, nil
	}
	var e *bridge.Error
	switch {
	case errors.As(err, &e):
	case errors.Is(err, bridge.ErrNotRunning):
		e = notRunning("原子笔记未运行，未执行。请让用户打开原子笔记后再试。")
	default: // 调用已被客户端取消，结果不会再被使用
		return nil, err
	}
	b, _ := json.Marshal(e)
	return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: string(b)}}, StructuredContent: json.RawMessage(b)}, nil
}
