package setup

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// sandbox 把注册表、旧数据目录和同步对象都换成测试专用的，不碰本机真实数据。
func sandbox(t *testing.T) (root, legacy string) {
	t.Helper()
	root = t.TempDir()
	t.Setenv("LOCALAPPDATA", root)
	t.Setenv("VIVONOTE_DATA", "")
	base := `Software\VivoNoteTest\` + filepath.Base(filepath.Dir(root))
	k1, k2, k3, e, m, w := regKey, runKey, classes, quitEvent, appMutex, moveWait
	regKey, runKey, classes = base+`\app`, base+`\run`, base+`\classes\`
	quitEvent, appMutex, moveWait = `Local\VivoNoteTest-quit-`+t.Name(), "VivoNoteTest-"+t.Name(), 300*time.Millisecond
	t.Cleanup(func() {
		for _, k := range []string{regKey, runKey, base, `Software\VivoNoteTest`} {
			_ = registry.DeleteKey(registry.CURRENT_USER, k)
		}
		regKey, runKey, classes, quitEvent, appMutex, moveWait = k1, k2, k3, e, m, w
	})
	return root, filepath.Join(root, "VivoNote")
}

var stamp = time.Date(2026, 12, 25, 21, 21, 20, 0, time.UTC)

func notes(t *testing.T, dir, text string) {
	t.Helper()
	for name, s := range map[string]string{"notes.db": text, "cred.bin": "凭证", `res\图片.png`: "图"} {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
}

func check(t *testing.T, dir, text string) {
	t.Helper()
	b, _ := os.ReadFile(filepath.Join(dir, "notes.db"))
	if string(b) != text {
		t.Errorf("%s 的笔记库为 %q，应为 %q", dir, b, text)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "res", "图片.png")); string(b) != "图" {
		t.Error("附件没有跟过来")
	}
	if fi, err := os.Stat(filepath.Join(dir, "cred.bin")); err != nil || !fi.ModTime().Equal(stamp) {
		t.Error("凭证的修改时间应保留", err)
	}
}

func TestPrepareData(t *testing.T) {
	root, legacy := sandbox(t)
	if DataDir() != legacy {
		t.Fatal("没有登记时应使用旧位置", DataDir())
	}
	a, b := filepath.Join(root, "甲 目录", "data"), filepath.Join(root, "乙", "data")

	notes(t, legacy, "一")
	if err := prepareData(a); err != nil {
		t.Fatal(err)
	}
	check(t, a, "一")
	if isDir(legacy) || DataDir() != a {
		t.Error("应已搬走并登记", DataDir())
	}
	if err := prepareData(a); err != nil { // 覆盖安装
		t.Fatal(err)
	}
	check(t, a, "一")
	if err := prepareData(b); err != nil { // 更换安装目录
		t.Fatal(err)
	}
	check(t, b, "一")
	if isDir(a) || DataDir() != b {
		t.Error("应跟着新目录走", DataDir())
	}
}

func TestPrepareEmpty(t *testing.T) {
	root, _ := sandbox(t)
	d := filepath.Join(root, "新", "data")
	for range 2 {
		if err := prepareData(d); err != nil || DataDir() != d || !isDir(d) {
			t.Fatal(err, DataDir())
		}
	}
}

func TestPrepareRefuses(t *testing.T) {
	root, legacy := sandbox(t)
	notes(t, legacy, "一")
	other, foreign := filepath.Join(root, "另一份", "data"), filepath.Join(root, "别的程序", "data")
	notes(t, other, "二")
	if err := os.MkdirAll(filepath.Join(foreign, "x"), 0o700); err != nil {
		t.Fatal(err)
	}
	held, err := os.Open(filepath.Join(legacy, "notes.db"))
	if err != nil {
		t.Fatal(err)
	}
	for dir, want := range map[string]error{
		other: errConflict, foreign: errForeign, filepath.Join(legacy, "data"): errInside, filepath.Join(root, "占用", "data"): errBusy,
	} {
		if err := prepareData(dir); !errors.Is(err, want) {
			t.Errorf("%s: %v，应为 %v", dir, err, want)
		}
	}
	held.Close()
	check(t, legacy, "一")
	check(t, other, "二")
	if DataDir() != legacy {
		t.Error("失败时不应改动登记", DataDir())
	}
}

func TestCopyThenRemove(t *testing.T) {
	root, legacy := sandbox(t)
	notes(t, legacy, "一")
	to := filepath.Join(root, "别的盘", "data")
	if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
		t.Fatal(err)
	}
	held, _ := os.Open(filepath.Join(legacy, "notes.db"))
	if err := copyThenRemove(legacy, to); !errors.Is(err, errBusy) || isDir(to) {
		t.Error("占用时不应复制", err)
	}
	held.Close()
	if err := copyThenRemove(legacy, to); err != nil {
		t.Fatal(err)
	}
	check(t, to, "一")
	if isDir(legacy) || isDir(to+".moving") {
		t.Error("原目录和临时目录应已删除")
	}
}

func TestRestrict(t *testing.T) {
	root, legacy := sandbox(t)
	notes(t, legacy, "一")
	d := filepath.Join(root, "x", "data")
	if err := prepareData(d); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{d, filepath.Join(d, "notes.db")} {
		sd, err := windows.GetNamedSecurityInfo(p, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
		if err != nil {
			t.Fatal(err)
		}
		if s := sd.String(); strings.Contains(s, ";;;BU)") || strings.Contains(s, ";;;AU)") || strings.Contains(s, ";;;WD)") || !strings.Contains(s, ";;;SY)") {
			t.Error("其他账户不应有权限", p, s)
		}
	}
}

func TestQuit(t *testing.T) {
	sandbox(t)
	if err := stopApp(time.Second); err != nil {
		t.Error("没有运行时应直接成功", err)
	}
	m, err := windows.CreateMutex(nil, false, windows.StringToUTF16Ptr(appMutex))
	if err != nil {
		t.Fatal(err)
	}
	if err := stopApp(time.Second); err == nil {
		t.Error("旧版本在运行时应提示手动退出")
	}
	windows.CloseHandle(m)
	asked := make(chan bool, 4)
	if err := OnQuit(func() { asked <- true }); err != nil {
		t.Fatal(err)
	}
	for range 2 { // 用户第一次取消，第二次仍能收到
		if err := stopApp(300 * time.Millisecond); err == nil {
			t.Error("程序没有退出时应报错")
		}
		select {
		case <-asked:
		case <-time.After(time.Second):
			t.Fatal("没有收到退出请求")
		}
	}
}

func setRun(t *testing.T, v string) {
	t.Helper()
	k, _, err := registry.CreateKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	defer k.Close()
	if err := k.SetStringValue(runName, v); err != nil {
		t.Fatal(err)
	}
}

func getRun() string {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer k.Close()
	v, _, _ := k.GetStringValue(runName)
	return v
}

func TestUninstall(t *testing.T) {
	root, legacy := sandbox(t)
	notes(t, legacy, "一")
	dir, msg := filepath.Join(root, "装 这里"), filepath.Join(root, "msg.txt")
	do := func(cmd string) {
		t.Helper()
		if n := Run([]string{cmd, msg, dir}); n != 0 {
			b, _ := os.ReadFile(msg)
			t.Fatal(cmd, n, string(b))
		}
	}
	setRun(t, `C:\old\VivoNote.exe --hidden`)
	do("prepare")
	want := `"` + filepath.Join(dir, exeName) + `" --hidden`
	if getRun() != want {
		t.Error("开机自启应指向新位置", getRun())
	}
	setRun(t, want)
	do("prepare")
	if getRun() != want {
		t.Error("重复执行应不变", getRun())
	}
	do("clean")
	check(t, filepath.Join(dir, dataName), "一")
	if getRun() != "" || registered() == "" {
		t.Error("应取消自启、保留数据位置", getRun(), registered())
	}
	do("purge")
	if isDir(filepath.Join(dir, dataName)) || registered() != "" {
		t.Error("应已删除数据和登记")
	}
	if err := os.MkdirAll(filepath.Join(dir, dataName, "别人的"), 0o700); err != nil {
		t.Fatal(err)
	}
	if n := Run([]string{"purge", msg, dir}); n != 1 || !isDir(filepath.Join(dir, dataName, "别人的")) {
		t.Error("不像笔记数据时不能删除")
	}
	if n := Run([]string{"purge", msg, "相对路径"}); n != 2 {
		t.Error("应拒绝相对路径")
	}
}

func TestSameUser(t *testing.T) {
	if !sameUser() {
		t.Error("同一个账户被认成了别人")
	}
}
