package main

import (
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"testing"
	"time"
)

func TestCrashLog(t *testing.T) {
	dir := t.TempDir()
	t.Cleanup(func() { debug.SetCrashOutput(nil, debug.CrashOptions{}) }) // 释放文件，好让临时目录能删掉
	c := startCrashLog(dir)
	if c.last != nil {
		t.Error("首次启动不应报告异常")
	}
	c.clean()
	c = startCrashLog(dir)
	if c.last != nil {
		t.Error("正常退出后不应报告异常")
	}
	close(c.stop) // 模拟进程被结束：标记没有清除
	when := time.Now().Add(-time.Hour).Truncate(time.Second)
	os.Chtimes(c.marker(), when, when)
	c = startCrashLog(dir)
	if c.last == nil || c.last.Crashed || c.last.Time != when.UnixMilli() || c.last.Version != version {
		t.Fatalf("%+v", c.last)
	}
	close(c.stop)
	os.WriteFile(filepath.Join(dir, "crash.log.new"), []byte("panic: 测试\n"), 0o600)
	c = startCrashLog(dir)
	if c.last == nil || !c.last.Crashed {
		t.Fatalf("%+v", c.last)
	}
	b, _ := os.ReadFile(c.trace())
	if !strings.Contains(string(b), "panic: 测试") {
		t.Errorf("%s", b)
	}
	c.clean()
}
