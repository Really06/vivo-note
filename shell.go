package main

import (
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

const (
	hotkey         = "Ctrl+Alt+N"
	prepareTimeout = 10 * time.Second
	retryDelay     = time.Minute
)

// lightChoices 是托盘里可选的“关闭多久后进入轻量模式”。0 = 立即，-1 = 从不。
var lightChoices = []struct {
	label   string
	minutes int
}{{"立即", 0}, {"1 分钟后", 1}, {"5 分钟后", 5}, {"15 分钟后", 15}, {"30 分钟后", 30}, {"从不", -1}}

type settings struct {
	LightAfterMinutes int `json:"lightAfterMinutes"`
}

// ViewState 是销毁窗口前的界面位置，重新打开时恢复。
type ViewState struct {
	GUID   string `json:"guid"`
	Scroll int    `json:"scroll"`
}

// Shell 管理主窗口、托盘和轻量模式。导出方法会暴露给界面，只放界面需要的。
type Shell struct {
	app          *application.App
	settingsPath string
	onVisible    func(bool) // 窗口显示/隐藏时通知同步引擎

	mu    sync.Mutex
	win   *application.WebviewWindow
	timer *time.Timer
	seq   int // 每次显示/隐藏加一，使过期的销毁流程作废
	view  ViewState
	set   settings
	ready chan ViewState // 非 nil 表示正在等界面保存完毕

	allowClose bool
}

func newShell(settingsPath string, onVisible func(bool)) *Shell {
	s := &Shell{settingsPath: settingsPath, onVisible: onVisible, set: settings{LightAfterMinutes: 5}}
	if b, err := os.ReadFile(settingsPath); err == nil {
		if err := json.Unmarshal(b, &s.set); err != nil {
			log.Println("读取设置失败，使用默认值:", err)
		}
	}
	return s
}

// UIReady 由界面在保存完正文后调用，表示可以销毁窗口。
func (s *Shell) UIReady(v ViewState) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ready != nil {
		select {
		case s.ready <- v:
		default:
		}
	}
}

// GetViewState 返回上次销毁窗口前的位置。
func (s *Shell) GetViewState() ViewState {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.view
}

// show 显示主窗口；处于轻量模式时重新创建。
func (s *Shell) show() {
	s.mu.Lock()
	s.seq++
	s.stopTimer()
	if s.win == nil {
		s.allowClose = false
		s.win = s.newWindow()
	}
	w := s.win
	s.mu.Unlock()
	w.Show()
	w.Restore()
	w.Focus()
	s.onVisible(true)
}

func (s *Shell) newWindow() *application.WebviewWindow {
	w := s.app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name: "main", Title: "原子笔记", Width: 1180, Height: 760, MinWidth: 760, MinHeight: 480, URL: "/",
		BackgroundColour: application.NewRGB(239, 241, 244),
	})
	w.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		s.mu.Lock()
		allow := s.allowClose
		s.mu.Unlock()
		if allow {
			return
		}
		e.Cancel()
		s.hide()
	})
	return w
}

// hide 隐藏窗口，并按设置安排进入轻量模式。
func (s *Shell) hide() {
	s.mu.Lock()
	if s.win == nil {
		s.mu.Unlock()
		return
	}
	s.seq++
	s.win.Hide()
	if m := s.set.LightAfterMinutes; m >= 0 {
		s.schedule(time.Duration(m) * time.Minute)
	}
	s.mu.Unlock()
	s.onVisible(false)
}

// schedule 安排销毁窗口。调用方须持有 mu。
func (s *Shell) schedule(d time.Duration) {
	s.stopTimer()
	seq := s.seq
	s.timer = time.AfterFunc(d, func() { s.enterLight(seq) })
}

func (s *Shell) stopTimer() {
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
	}
}

// lightNow 是托盘的“立即进入轻量模式”。
func (s *Shell) lightNow() {
	s.hide()
	s.mu.Lock()
	s.stopTimer()
	seq := s.seq
	s.mu.Unlock()
	go s.enterLight(seq)
}

// enterLight 等界面保存完毕后销毁窗口。期间用户重新打开窗口则放弃。
func (s *Shell) enterLight(seq int) {
	err := s.prepareClose()
	s.mu.Lock()
	if seq != s.seq || s.win == nil {
		s.mu.Unlock()
		return
	}
	if err != nil {
		log.Println("暂不进入轻量模式:", err)
		s.schedule(retryDelay)
		s.mu.Unlock()
		return
	}
	w := s.win
	s.win, s.allowClose = nil, true
	s.mu.Unlock()
	w.Close()
	debug.FreeOSMemory()
	log.Println("已进入轻量模式")
}

// prepareClose 让界面保存正文并交回当前位置。
func (s *Shell) prepareClose() error {
	s.mu.Lock()
	if s.win == nil {
		s.mu.Unlock()
		return nil
	}
	if s.ready != nil {
		s.mu.Unlock()
		return errors.New("上一次保存尚未完成")
	}
	ch := make(chan ViewState, 1)
	s.ready = ch
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.ready = nil
		s.mu.Unlock()
	}()
	s.app.Event.Emit("prepare-close")
	select {
	case v := <-ch:
		s.mu.Lock()
		s.view = v
		s.mu.Unlock()
		return nil
	case <-time.After(prepareTimeout):
		return errors.New("界面没有在限定时间内完成保存")
	}
}

func (s *Shell) setLightAfter(minutes int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.set.LightAfterMinutes = minutes
	b, _ := json.Marshal(s.set)
	tmp := s.settingsPath + ".tmp"
	err := os.WriteFile(tmp, b, 0o600)
	if err == nil {
		err = os.Rename(tmp, filepath.Clean(s.settingsPath))
	}
	if err != nil {
		log.Println("保存设置失败:", err)
	}
	if s.timer != nil { // 正处于隐藏计时中，按新设置重新计时
		s.stopTimer()
		if minutes >= 0 {
			s.schedule(time.Duration(minutes) * time.Minute)
		}
	}
}

func (s *Shell) quit() {
	if err := s.prepareClose(); err != nil {
		log.Println("退出前保存:", err)
	}
	s.app.Quit()
}

func (s *Shell) buildTray(icon []byte, syncNow func()) {
	tray := s.app.SystemTray.New()
	tray.SetIcon(icon)
	tray.SetTooltip("原子笔记")
	m := s.app.NewMenu()
	m.Add("打开原子笔记").OnClick(func(*application.Context) { s.show() })
	m.Add("立即同步").OnClick(func(*application.Context) { syncNow() })
	m.AddSeparator()
	m.Add("立即进入轻量模式").OnClick(func(*application.Context) { s.lightNow() })
	sub := m.AddSubmenu("关闭窗口后进入轻量模式")
	if !slices.ContainsFunc(lightChoices, func(c struct {
		label   string
		minutes int
	}) bool {
		return c.minutes == s.set.LightAfterMinutes
	}) {
		s.set.LightAfterMinutes = 5
	}
	for _, c := range lightChoices {
		sub.AddRadio(c.label, c.minutes == s.set.LightAfterMinutes).OnClick(func(*application.Context) { s.setLightAfter(c.minutes) })
	}
	m.AddSeparator()
	m.Add("退出").OnClick(func(*application.Context) { go s.quit() })
	tray.SetMenu(m)
	tray.OnClick(s.show)
}
