package setup

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/windows/registry"
)

// Run 执行安装程序的辅助命令。失败时把原因写入 out 指定的文件，供安装程序显示。
//
//	setup prepare <out> <安装目录>  退出程序，把数据搬到 <安装目录>\data
//	setup quit    <out> <安装目录>  退出程序（卸载前）
//	setup clean   <out> <安装目录>  卸载时清理注册表
//	setup purge   <out> <安装目录>  同上，并删除本机笔记数据
func Run(args []string) int {
	if len(args) != 3 || !filepath.IsAbs(args[2]) {
		return 2
	}
	if err := run(args[0], filepath.Clean(args[2])); err != nil {
		_ = os.WriteFile(args[1], []byte("\xef\xbb\xbf"+err.Error()), 0o600)
		return 1
	}
	return 0
}

func run(cmd, dir string) error {
	exe, data := filepath.Join(dir, exeName), filepath.Join(dir, dataName)
	switch cmd {
	case "prepare", "quit":
		if cmd == "prepare" && !sameUser() {
			return errOtherUser
		}
		if err := stopApp(time.Minute); err != nil {
			return err
		}
		for _, p := range []string{exe, filepath.Join(filepath.Dir(registered()), exeName)} { // 更换安装目录时旧程序也要让出
			if err := stopRelays(p); err != nil {
				return err
			}
		}
		if cmd == "quit" {
			return nil
		}
		return errors.Join(prepareData(data), moveAutostart(exe))
	case "clean":
		return unregister(dir, false)
	case "purge":
		if err := unregister(dir, true); err != nil {
			return err
		}
		return purge(data)
	}
	return fmt.Errorf("未知命令 %s", cmd)
}

// purge 删除数据目录。只删确实是笔记数据的目录。
func purge(data string) error {
	if !isDir(data) {
		return nil
	}
	if left, err := os.ReadDir(data); err != nil || len(left) > 0 && !hasNotes(data) {
		return fmt.Errorf("%s 不像是笔记数据，没有删除", data)
	}
	var err error
	for end := time.Now().Add(moveWait); ; time.Sleep(250 * time.Millisecond) {
		if err = os.RemoveAll(data); err == nil || time.Now().After(end) {
			return err
		}
	}
}

var (
	runKey  = `Software\Microsoft\Windows\CurrentVersion\Run` // 测试时替换
	runName = "vivonote"                                      // Wails 由程序名生成
	classes = `Software\Classes\`
)

// moveAutostart 让已开启的开机自启指向新位置，参数不变。
func moveAutostart(exe string) error {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return nil
	}
	defer k.Close()
	old, _, err := k.GetStringValue(runName)
	if err != nil {
		return nil // 没有开启
	}
	args := ""
	if i := strings.Index(strings.ToLower(old), strings.ToLower(exeName)); i >= 0 {
		args = strings.TrimPrefix(old[i+len(exeName):], `"`)
	}
	return k.SetStringValue(runName, `"`+exe+`"`+args)
}

// unregister 清理程序写入的注册表项。保留数据时也保留数据位置，重新安装后能接着用。
func unregister(dir string, all bool) error {
	if k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE|registry.SET_VALUE); err == nil {
		if v, _, err := k.GetStringValue(runName); err == nil && strings.Contains(strings.ToLower(v), strings.ToLower(dir+`\`)) {
			_ = k.DeleteValue(runName)
		}
		k.Close()
	}
	// 系统通知
	app := classes + `AppUserModelId\VivoNote`
	if k, err := registry.OpenKey(registry.CURRENT_USER, app, registry.QUERY_VALUE); err == nil {
		id, _, _ := k.GetStringValue("CustomActivator")
		k.Close()
		if strings.HasPrefix(id, "{") && strings.HasSuffix(id, "}") {
			_ = registry.DeleteKey(registry.CURRENT_USER, classes+`CLSID\`+id+`\LocalServer32`)
			_ = registry.DeleteKey(registry.CURRENT_USER, classes+`CLSID\`+id)
		}
		_ = registry.DeleteKey(registry.CURRENT_USER, app)
	}
	if all && strings.EqualFold(registered(), filepath.Join(dir, dataName)) {
		if k, err := registry.OpenKey(registry.CURRENT_USER, regKey, registry.SET_VALUE); err == nil {
			_ = k.DeleteValue(regDir)
			k.Close()
		}
		_ = registry.DeleteKey(registry.CURRENT_USER, regKey+`\NotificationCategories`) // Wails 写入
		_ = registry.DeleteKey(registry.CURRENT_USER, regKey)
	}
	return nil
}
