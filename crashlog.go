package main

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync"
	"time"
)

// 程序是窗口子系统，崩溃时的错误输出没有去处。这里做三件事：
// 把 Go 的崩溃堆栈写进 crash.log；运行期间保留一个标记文件，正常退出时删除；
// 下次启动发现标记还在，就说明上次没有正常结束，记入日志并在「设置 → 关于」里告知。

const heartbeat = time.Minute

// abnormalExit 是上次非正常结束的情况。
type abnormalExit struct {
	Time    int64  `json:"time"`    // 最后一次确认还在运行的时间
	Crashed bool   `json:"crashed"` // 有崩溃堆栈；否则可能是被结束进程、关机等
	Version string `json:"version"`
}

type runMarker struct {
	PID     int    `json:"pid"`
	Version string `json:"version"`
	Started int64  `json:"started"`
}

type crashLog struct {
	dir  string
	last *abnormalExit
	stop chan struct{}
	once sync.Once
}

func (c *crashLog) marker() string { return filepath.Join(c.dir, "running.json") }
func (c *crashLog) trace() string  { return filepath.Join(c.dir, "crash.log") }

// startCrashLog 须在确认是唯一实例之后调用，否则会误把另一个实例的标记当成异常退出。
func startCrashLog(dir string) *crashLog {
	c := &crashLog{dir: dir, stop: make(chan struct{})}
	crashed := c.collectTrace()
	if fi, err := os.Stat(c.marker()); err == nil {
		var m runMarker
		if b, err := os.ReadFile(c.marker()); err == nil {
			_ = json.Unmarshal(b, &m)
		}
		c.last = &abnormalExit{fi.ModTime().UnixMilli(), crashed, m.Version}
		what := "没有崩溃记录，可能是被结束进程、关机或断电"
		if crashed {
			what = "崩溃堆栈见 crash.log"
		}
		log.Printf("上次没有正常退出：版本 %s，最后运行于 %s，%s", m.Version, fi.ModTime().Format("01-02 15:04:05"), what)
	}
	if f, err := os.OpenFile(c.trace()+".new", os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600); err == nil {
		if err := debug.SetCrashOutput(f, debug.CrashOptions{}); err != nil {
			log.Println("设置崩溃日志失败:", err)
		}
		f.Close() // SetCrashOutput 会自行复制句柄
	}
	b, _ := json.Marshal(runMarker{os.Getpid(), version, time.Now().UnixMilli()})
	if err := os.WriteFile(c.marker(), b, 0o600); err != nil {
		log.Println("写入运行标记失败:", err)
	}
	log.Printf("启动，版本 %s，PID %d", version, os.Getpid())
	go func() {
		t := time.NewTicker(heartbeat)
		defer t.Stop()
		for {
			select {
			case <-c.stop:
				return
			case now := <-t.C:
				_ = os.Chtimes(c.marker(), now, now)
			}
		}
	}()
	return c
}

// collectTrace 把上次运行留下的崩溃堆栈并入 crash.log，返回是否有。
func (c *crashLog) collectTrace() bool {
	b, err := os.ReadFile(c.trace() + ".new")
	if err != nil || len(strings.TrimSpace(string(b))) == 0 {
		return false
	}
	if fi, err := os.Stat(c.trace()); err == nil && fi.Size() > 1<<20 {
		_ = os.Rename(c.trace(), c.trace()+".old")
	}
	f, err := os.OpenFile(c.trace(), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return true
	}
	defer f.Close()
	fmt.Fprintf(f, "==== %s 启动时收集到上次运行的崩溃 ====\n%s\n", time.Now().Format("2006-01-02 15:04:05"), b)
	return true
}

// record 记下框架捕获的错误和 panic。框架报告后可能直接结束进程，所以立即写入。
func (c *crashLog) record(what, detail string) {
	log.Println(what)
	f, err := os.OpenFile(c.trace(), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = io.WriteString(f, fmt.Sprintf("==== %s %s ====\n%s\n", time.Now().Format("2006-01-02 15:04:05"), what, detail))
}

// clean 在正常退出时调用。
func (c *crashLog) clean() {
	c.once.Do(func() {
		close(c.stop)
		_ = os.Remove(c.marker())
		log.Println("正常退出")
	})
}
