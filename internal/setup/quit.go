package setup

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// AppID 是主程序的单实例标识。
const AppID = "vivonote-desktop"

var (
	quitEvent = `Local\VivoNote-quit`         // 测试时替换
	appMutex  = "wails-app-" + AppID + "-sim" // Wails 单实例锁的名字
)

// OnQuit 在安装程序要求退出时调用 quit。用户可能取消退出，所以会一直监听。
func OnQuit(quit func()) error {
	h, err := windows.CreateEvent(nil, 0, 0, windows.StringToUTF16Ptr(quitEvent))
	if h == 0 {
		return err
	}
	go func() {
		for {
			if r, err := windows.WaitForSingleObject(h, windows.INFINITE); err != nil || r != windows.WAIT_OBJECT_0 {
				return
			}
			quit()
		}
	}()
	return nil
}

// stopApp 让正在运行的主程序保存并退出。
func stopApp(wait time.Duration) error {
	h, err := windows.OpenEvent(windows.EVENT_MODIFY_STATE, false, windows.StringToUTF16Ptr(quitEvent))
	if err != nil {
		if running() {
			return errors.New("请先退出原子笔记（在任务栏右下角的托盘图标上点右键，选“退出”），再继续")
		}
		return nil
	}
	err = windows.SetEvent(h)
	windows.CloseHandle(h)
	if err != nil {
		return err
	}
	for end := time.Now().Add(wait); time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
		h, err := windows.OpenEvent(windows.SYNCHRONIZE, false, windows.StringToUTF16Ptr(quitEvent))
		if err != nil {
			return nil // 进程结束后事件随之消失
		}
		windows.CloseHandle(h)
	}
	return errors.New("原子笔记没有退出，请手动退出后重试")
}

func running() bool {
	h, err := windows.OpenMutex(windows.SYNCHRONIZE, false, windows.StringToUTF16Ptr(appMutex))
	if err != nil {
		return errors.Is(err, windows.ERROR_ACCESS_DENIED) // 主程序以管理员身份运行
	}
	windows.CloseHandle(h)
	return true
}

// stopRelays 结束 AI 工具启动的 MCP 转发进程，它们会占用程序文件。转发进程没有状态，AI 工具会自行重连。
func stopRelays(exe string) error {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(snap)
	e := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	for err = windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		if int(e.ProcessID) == os.Getpid() || !strings.EqualFold(windows.UTF16ToString(e.ExeFile[:]), filepath.Base(exe)) {
			continue
		}
		h, err := windows.OpenProcess(windows.PROCESS_TERMINATE|windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, e.ProcessID)
		if err != nil {
			continue
		}
		buf := make([]uint16, windows.MAX_LONG_PATH)
		n := uint32(len(buf))
		if windows.QueryFullProcessImageName(h, 0, &buf[0], &n) == nil && strings.EqualFold(windows.UTF16ToString(buf[:n]), exe) {
			_ = windows.TerminateProcess(h, 0)
			_, _ = windows.WaitForSingleObject(h, 5000)
		}
		windows.CloseHandle(h)
	}
	return nil
}

var errOtherUser = errors.New("安装程序是用另一个 Windows 账户的管理员权限打开的，找不到当前账户的笔记数据。请安装到不需要管理员权限的位置")

// sameUser 检查本进程和桌面是否属于同一个账户。普通账户借用管理员账户提权后，注册表和数据目录都会变成管理员的。
func sameUser() bool {
	w := windows.GetShellWindow()
	if w == 0 {
		return true // 没有桌面，例如远程命令行
	}
	var pid uint32
	if _, err := windows.GetWindowThreadProcessId(w, &pid); err != nil {
		return true
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return true
	}
	defer windows.CloseHandle(h)
	var t windows.Token
	if err := windows.OpenProcessToken(h, windows.TOKEN_QUERY, &t); err != nil {
		return true
	}
	defer t.Close()
	desk, err := t.GetTokenUser()
	if err != nil {
		return true
	}
	me, err := windows.GetCurrentProcessToken().GetTokenUser()
	return err != nil || desk.User.Sid.Equals(me.User.Sid)
}
