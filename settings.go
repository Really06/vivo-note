package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/w32"

	"vivonote/internal/service"
)

const (
	version       = "0.5.0"
	defaultHotkey = "Ctrl+Alt+N"
	hiddenArg     = "--hidden" // 开机自启时带上，不显示窗口
)

// Settings 是界面可改的设置。Autostart 以系统注册表为准，不写入文件。
type Settings struct {
	Autostart         bool   `json:"autostart"`
	StartHidden       bool   `json:"startHidden"`
	CloseAction       string `json:"closeAction"` // 关闭窗口时：tray 留在托盘，exit 直接退出；mcp 子进程也读它决定是否拉起主程序
	LightAfterMinutes int    `json:"lightAfterMinutes"`
	Hotkey            string `json:"hotkey"` // 空 = 停用
	Theme             string `json:"theme"`  // system light dark
	Zoom              int    `json:"zoom"`   // 百分比
	RememberWindow    bool   `json:"rememberWindow"`
	Keymap            Keymap `json:"keymap"`
}

// Keymap 是程序内快捷键：模板加逐项修改。内容由界面解释，见 frontend/src/keys.ts。
type Keymap struct {
	Template  string              `json:"template"`
	Overrides map[string][]string `json:"overrides"`
}

// windowState 是上次关闭时的窗口位置（与缩放无关的逻辑像素）。
type windowState struct {
	X, Y, Width, Height int
	Maximised           bool
}

type settingsFile struct {
	Settings
	Window *windowState `json:"window,omitempty"`
}

func defaultSettings() Settings {
	return Settings{StartHidden: true, CloseAction: "tray", LightAfterMinutes: 5, Hotkey: defaultHotkey, Theme: "system", Zoom: 100, RememberWindow: true}
}

func (v *Settings) normalize() {
	if !slices.ContainsFunc(lightChoices, func(c lightChoice) bool { return c.minutes == v.LightAfterMinutes }) {
		v.LightAfterMinutes = 5
	}
	if v.Theme != "light" && v.Theme != "dark" {
		v.Theme = "system"
	}
	if v.CloseAction != "exit" {
		v.CloseAction = "tray"
	}
	if v.Zoom < 50 || v.Zoom > 200 {
		v.Zoom = 100
	}
	v.Hotkey = strings.TrimSpace(v.Hotkey)
	if v.Keymap.Template == "" {
		v.Keymap.Template = "vivo"
	}
	if v.Keymap.Overrides == nil {
		v.Keymap.Overrides = map[string][]string{}
	}
}

func loadSettings(path string) settingsFile {
	f := settingsFile{Settings: defaultSettings()}
	b, err := os.ReadFile(path)
	if err == nil {
		err = json.Unmarshal(b, &f)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Println("读取设置失败，使用默认值:", err)
		f = settingsFile{Settings: defaultSettings()}
	}
	f.normalize()
	return f
}

// store 写入设置文件。调用方须持有 mu。
func (s *Shell) store() error {
	b, _ := json.MarshalIndent(settingsFile{s.set, s.bounds}, "", "  ")
	tmp := s.settingsPath + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.settingsPath)
}

func (s *Shell) GetSettings() Settings {
	s.mu.Lock()
	v := s.set
	s.mu.Unlock()
	v.Autostart, _ = s.app.Autostart.IsEnabled()
	return v
}

// SaveSettings 应用并保存设置，返回实际生效的值。
func (s *Shell) SaveSettings(v Settings) (Settings, error) {
	s.saving.Lock()
	defer s.saving.Unlock()
	v.normalize()
	old := s.GetSettings()
	if v.Hotkey != old.Hotkey {
		if err := s.changeHotkey(old.Hotkey, v.Hotkey); err != nil {
			return old, err
		}
	}
	if v.Autostart != old.Autostart || v.Autostart && v.StartHidden != old.StartHidden {
		if err := s.setAutostart(v); err != nil {
			log.Println("设置开机自启失败:", err)
			if v.Hotkey != old.Hotkey {
				_ = s.changeHotkey(v.Hotkey, old.Hotkey)
			}
			return old, errors.New("无法修改开机自启，可能被安全软件拦截")
		}
	}
	s.mu.Lock()
	s.set = v
	if s.timer != nil && v.LightAfterMinutes != old.LightAfterMinutes { // 正处于隐藏计时中
		s.stopTimer()
		if v.LightAfterMinutes >= 0 {
			s.schedule(time.Duration(v.LightAfterMinutes) * time.Minute)
		}
	}
	err := s.store()
	w := s.win
	s.mu.Unlock()
	if w != nil {
		if v.Zoom != old.Zoom {
			w.SetZoom(float64(v.Zoom) / 100)
		}
		if v.Theme != old.Theme {
			applyTitleBar(w, v.dark(s.app))
		}
	}
	s.refreshTray()
	if err != nil {
		log.Println("保存设置失败:", err)
		return s.GetSettings(), errors.New("设置已生效，但没能写入文件，重启后会失效")
	}
	return s.GetSettings(), nil
}

func (s *Shell) changeHotkey(old, next string) error {
	if next != "" {
		if err := s.app.GlobalShortcut.Register(next, s.toggle); err != nil {
			log.Println("注册快捷键失败:", err)
			return fmt.Errorf("快捷键 %s 无法使用，可能已被其他程序占用", next)
		}
	}
	if old != "" && s.app.GlobalShortcut.IsRegistered(old) {
		if err := s.app.GlobalShortcut.Unregister(old); err != nil {
			log.Println("取消旧快捷键失败:", err)
		}
	}
	return nil
}

func (s *Shell) setAutostart(v Settings) error {
	if !v.Autostart {
		return s.app.Autostart.Disable()
	}
	var args []string
	if v.StartHidden {
		args = []string{hiddenArg}
	}
	return s.app.Autostart.EnableWithOptions(application.AutostartOptions{Arguments: args})
}

func windowTheme(theme string) application.Theme {
	switch theme {
	case "dark":
		return application.Dark
	case "light":
		return application.Light
	}
	return application.SystemDefault
}

// dark 返回当前是否应显示深色。
func (v Settings) dark(app *application.App) bool {
	return v.Theme == "dark" || v.Theme == "system" && app.Env.IsDarkMode()
}

// applyTitleBar 让标题栏深浅和底色与界面一致（界面底色见 style.css 的 --bg）。
func applyTitleBar(w *application.WebviewWindow, dark bool) {
	application.InvokeSync(func() {
		hwnd := uintptr(w.NativeWindow())
		if hwnd == 0 {
			return
		}
		bg := uint32(0xf4f1ef) // #eff1f4，COLORREF 为 BGR
		if dark {
			bg = 0x181615 // #151618
		}
		w32.SetTitleBarColour(hwnd, bg)
		w32.SetTitleBarDark(hwnd, dark)
	})
}

// syncTitleBar 按当前设置刷新标题栏；窗口显示和系统深浅色变化时调用。
func (s *Shell) syncTitleBar() {
	s.mu.Lock()
	w, v := s.win, s.set
	s.mu.Unlock()
	if w != nil {
		applyTitleBar(w, v.dark(s.app))
	}
}

// AppInfo 是设置页「数据」和「关于」的内容。
type AppInfo struct {
	Version    string `json:"version"`
	DataDir    string `json:"dataDir"`
	DBBytes    int64  `json:"dbBytes"`
	CacheBytes int64  `json:"cacheBytes"`
	// LastCrash 是上次非正常结束的情况，没有则为空。
	LastCrash *abnormalExit `json:"lastCrash"`
}

func (s *Shell) GetAppInfo() AppInfo {
	db, cache := s.st.Sizes()
	i := AppInfo{Version: version, DataDir: s.dataDir, DBBytes: db, CacheBytes: cache}
	if s.crash != nil {
		i.LastCrash = s.crash.last
	}
	return i
}

// OpenLog 用系统默认程序打开日志：有崩溃记录时打开崩溃日志，否则打开运行日志。
func (s *Shell) OpenLog() error {
	p := filepath.Join(s.dataDir, "app.log")
	if s.crash != nil && s.crash.last != nil && s.crash.last.Crashed {
		p = s.crash.trace()
	}
	return exec.Command("notepad.exe", p).Start()
}

func (s *Shell) OpenDataDir() error { return exec.Command("explorer.exe", s.dataDir).Start() }

func (s *Shell) ClearImageCache() (int64, error) { return s.st.ClearCache() }

// CreateShortcut 在桌面创建快捷方式。
func (s *Shell) CreateShortcut() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	// 路径经环境变量传入，不拼进脚本
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command",
		`$ErrorActionPreference='Stop'; $l=(New-Object -ComObject WScript.Shell).CreateShortcut((Join-Path ([Environment]::GetFolderPath('Desktop')) '原子笔记.lnk')); $l.TargetPath=$env:VN_EXE; $l.WorkingDirectory=$env:VN_DIR; $l.Save()`)
	cmd.Env = append(os.Environ(), "VN_EXE="+exe, "VN_DIR="+filepath.Dir(exe))
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if out, err := cmd.CombinedOutput(); err != nil {
		log.Printf("创建快捷方式失败: %v %s", err, out)
		return errors.New("无法在桌面创建快捷方式")
	}
	return nil
}

// ExportNotes 让用户选择位置，导出全部笔记，返回导出目录；取消返回空串。
func (s *Shell) ExportNotes() (string, error) {
	if !s.exporting.TryLock() {
		return "", errors.New("正在导出，请稍候")
	}
	defer s.exporting.Unlock()
	parent, err := s.app.Dialog.OpenFile().SetTitle("选择导出位置").CanChooseFiles(false).CanChooseDirectories(true).CanCreateDirectories(true).
		AttachToWindow(s.window()).PromptForSingleSelection()
	if err != nil || parent == "" {
		return "", err
	}
	dir := filepath.Join(parent, "原子笔记导出 "+time.Now().Format("2006-01-02 150405"))
	if err := os.Mkdir(dir, 0o755); err != nil {
		return "", errors.New("无法在所选位置创建文件夹")
	}
	last := time.Time{}
	res, err := service.Export(context.Background(), s.svc, dir, func(done, total int) {
		if done == total || time.Since(last) > 200*time.Millisecond {
			last = time.Now()
			s.app.Event.Emit("export", map[string]int{"done": done, "total": total})
		}
	})
	if err != nil {
		log.Println("导出失败:", err)
		return "", fmt.Errorf("导出中断：%w", err)
	}
	log.Printf("导出完成：%d 条，跳过 %d 条，缺图 %d 张", res.Notes, res.Skipped, res.MissingImages)
	_ = exec.Command("explorer.exe", dir).Start()
	return dir, nil
}

// ExportNote 导出一条笔记，format 为 md 或 txt；取消返回 false。
func (s *Shell) ExportNote(guid, format string) (bool, error) {
	kind, pattern := "Markdown", "*.md"
	if format != "md" {
		format, kind, pattern = "txt", "文本文件", "*.txt"
	}
	p, err := s.app.Dialog.SaveFile().SetFilename(service.ExportName(s.svc, guid)+"."+format).AddFilter(kind, pattern).
		AttachToWindow(s.window()).PromptForSingleSelection()
	if err != nil || p == "" {
		return false, err
	}
	if filepath.Ext(p) == "" {
		p += "." + format
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	if err := service.ExportNote(ctx, s.svc, guid, p, format); err != nil {
		log.Println("导出单条笔记失败:", err)
		return false, errors.New("导出失败，请检查所选位置是否可写")
	}
	return true, nil
}

// SaveImage 另存图片，取消返回 false。
func (s *Shell) SaveImage(guid string) (bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	data, name, err := service.ReadRes(ctx, s.svc, guid)
	if err != nil {
		return false, errors.New("图片暂时无法读取")
	}
	p, err := s.app.Dialog.SaveFile().SetFilename(name).AttachToWindow(s.window()).PromptForSingleSelection()
	if err != nil || p == "" {
		return false, err
	}
	if filepath.Ext(p) == "" {
		p += filepath.Ext(name)
	}
	if err := os.WriteFile(p, data, 0o644); err != nil {
		return false, errors.New("保存失败，请检查所选位置是否可写")
	}
	return true, nil
}

func (s *Shell) window() application.Window {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.win == nil {
		return nil
	}
	return s.win
}

// visibleBounds 判断保存的位置是否还在某个屏幕内（可能拔掉了外接屏）。
func (s *Shell) visibleBounds(b *windowState) bool {
	return b != nil && b.Width >= 400 && b.Height >= 300 && slices.ContainsFunc(s.app.Screen.GetAll(), func(sc *application.Screen) bool {
		a := sc.WorkArea
		return b.X+b.Width > a.X+100 && b.X < a.X+a.Width-100 && b.Y >= a.Y-10 && b.Y < a.Y+a.Height-60
	})
}

// rememberBounds 记下窗口当前位置。
func (s *Shell) rememberBounds() {
	w, ok := s.window().(*application.WebviewWindow)
	if !ok || w == nil || w.IsMinimised() {
		return
	}
	b := windowState{Maximised: w.IsMaximised()}
	s.mu.Lock()
	prev := s.bounds
	s.mu.Unlock()
	if b.Maximised {
		if prev != nil { // 保留最大化之前的大小
			b.X, b.Y, b.Width, b.Height = prev.X, prev.Y, prev.Width, prev.Height
		}
	} else {
		r := w.Bounds()
		b.X, b.Y, b.Width, b.Height = r.X, r.Y, r.Width, r.Height
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if prev != nil && *prev == b {
		return
	}
	s.bounds = &b
	if err := s.store(); err != nil {
		log.Println("保存窗口位置失败:", err)
	}
}
