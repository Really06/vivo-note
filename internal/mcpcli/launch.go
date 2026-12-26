package mcpcli

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"golang.org/x/sys/windows"

	"vivonote/internal/agent"
	"vivonote/internal/bridge"
)

const pollEvery = 200 * time.Millisecond

var startTimeout = 15 * time.Second

func notRunning(msg string) *bridge.Error {
	return &bridge.Error{Code: bridge.CodeNotRunning, Message: msg, Retryable: true, SafeToRetry: true}
}

// wake 在管道不存在时调用：总开关关闭则报 DISABLED；设置为留在托盘则启动主程序并等管道就绪。
func (c *cli) wake(ctx context.Context, client string, progress func(string)) error {
	if !agent.Enabled(c.dataDir) {
		return agent.ErrDisabled()
	}
	if !staysInTray(c.dataDir) {
		return notRunning("原子笔记未运行，未执行。请让用户打开原子笔记后再试。（关闭窗口时留在托盘，才会自动启动。）")
	}
	select {
	case c.starting <- struct{}{}:
		defer func() { <-c.starting }()
	case <-ctx.Done():
		return ctx.Err()
	}
	// 其它并发调用可能刚把它启动好；主程序已在运行但管道异常时，也不要反复启动。
	if err := c.client.Connect(ctx, client); !errors.Is(err, bridge.ErrNotRunning) {
		return err
	}
	if time.Since(c.launched) > startTimeout {
		progress("正在启动原子笔记")
		c.launched = time.Now()
		if err := c.launch(); err != nil {
			return notRunning("原子笔记未运行，自动启动失败，未执行。请让用户手动打开后再试。")
		}
	}
	deadline := time.After(startTimeout)
	tick := time.NewTicker(pollEvery)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-deadline:
			return notRunning("已尝试启动原子笔记，但 15 秒内没有就绪，未执行。请让用户检查原子笔记是否正常打开。")
		case <-tick.C:
			if err := c.client.Connect(ctx, client); !errors.Is(err, bridge.ErrNotRunning) {
				return err
			}
			if !agent.Enabled(c.dataDir) {
				return agent.ErrDisabled()
			}
		}
	}
}

// staysInTray 读取“关闭窗口时”的设置，默认留在托盘。
func staysInTray(dataDir string) bool {
	var v struct {
		CloseAction string `json:"closeAction"`
	}
	if b, err := os.ReadFile(filepath.Join(dataDir, "settings.json")); err == nil {
		_ = json.Unmarshal(b, &v)
	}
	return v.CloseAction != "exit"
}

// launch 在托盘启动主程序。标准输入输出指向 NUL，子进程不会继承本进程的管道句柄；
// 优先脱离当前作业对象，以免 MCP 客户端退出时把主程序一起结束。
func launch(exe string) error {
	var err error
	for _, extra := range []uint32{windows.CREATE_BREAKAWAY_FROM_JOB, 0} {
		cmd := exec.Command(exe, "--hidden")
		cmd.Dir = filepath.Dir(exe)
		cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.DETACHED_PROCESS | windows.CREATE_NEW_PROCESS_GROUP | extra}
		if err = cmd.Start(); err == nil {
			return cmd.Process.Release()
		}
	}
	return err
}
