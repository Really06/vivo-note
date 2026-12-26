package main

import (
	"errors"
	"log"
	"path/filepath"
	"runtime/debug"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"vivonote/internal/service"
	"vivonote/internal/store"
)

const (
	prepareTimeout = 10 * time.Second
	retryDelay     = time.Minute
)

type lightChoice struct {
	label   string
	minutes int
}

// lightChoices 是托盘里可选的“关闭多久后进入轻量模式”。0 = 立即，-1 = 从不。
var lightChoices = []lightChoice{{"立即", 0}, {"1 分钟后", 1}, {"5 分钟后", 5}, {"15 分钟后", 15}, {"30 分钟后", 30}, {"从不", -1}}

// ViewState 是销毁窗口前的界面位置，重新打开时恢复。
type ViewState struct {
	GUID   string `json:"guid"`
	Scroll int    `json:"scroll"`
	// OpenSettings 表示这次打开窗口是为了进设置页。
	OpenSettings bool `json:"openSettings,omitempty"`
}

// Shell 管理主窗口、托盘和轻量模式。导出方法会暴露给界面，只放界面需要的。
type Shell struct {
	app          *application.App
	settingsPath string
	dataDir      string
	st           *store.Store
	svc          *service.Service
	onVisible    func(bool) // 窗口显示/隐藏时通知同步引擎
	onSync       func()
	login        func()
	expiry       *expiry
	crash        *crashLog
	tray         *application.SystemTray

	saving    sync.Mutex // SaveSettings 串行
	exporting sync.Mutex
	quitting  sync.Mutex

	mu     sync.Mutex
	win    *application.WebviewWindow
	timer  *time.Timer
	seq    int // 每次显示/隐藏加一，使过期的销毁流程作废
	view   ViewState
	set    Settings
	bounds *windowState
	ready  chan ViewState // 非 nil 表示正在等界面保存完毕

	allowClose bool
}

func newShell(dataDir string, onVisible func(bool)) *Shell {
	path := filepath.Join(dataDir, "settings.json")
	f := loadSettings(path)
	return &Shell{settingsPath: path, dataDir: dataDir, onVisible: onVisible, set: f.Settings, bounds: f.Window}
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
	v := s.view
	s.view.OpenSettings = false
	return v
}

// openSettings 打开窗口并进入设置页。
func (s *Shell) openSettings() {
	s.mu.Lock()
	open := s.win != nil
	s.view.OpenSettings = !open
	s.mu.Unlock()
	s.show()
	if open {
		s.app.Event.Emit("open-settings")
	}
}

// toggle 是全局快捷键：窗口在最前时隐藏，否则显示。
func (s *Shell) toggle() {
	if w := s.window(); w != nil && w.IsVisible() && !w.IsMinimised() && w.IsFocused() {
		s.hide()
		return
	}
	s.show()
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
	if w.IsMinimised() {
		w.UnMinimise()
	}
	w.Focus()
	s.onVisible(true)
}

func (s *Shell) newWindow() *application.WebviewWindow {
	opt := application.WebviewWindowOptions{
		Name: "main", Title: "原子笔记", Width: 1180, Height: 760, MinWidth: 760, MinHeight: 480, URL: "/",
		Zoom:             float64(s.set.Zoom) / 100,
		BackgroundColour: application.NewRGB(239, 241, 244),
		Windows:          application.WindowsWindow{Theme: windowTheme(s.set.Theme)},
	}
	if s.set.dark(s.app) {
		opt.BackgroundColour = application.NewRGB(21, 22, 24)
	}
	if b := s.bounds; s.set.RememberWindow && s.visibleBounds(b) {
		opt.X, opt.Y, opt.Width, opt.Height, opt.InitialPosition = b.X, b.Y, b.Width, b.Height, application.WindowXY
		if b.Maximised {
			opt.StartState = application.WindowStateMaximised
		}
	} else if sc := s.app.Screen.GetPrimary(); sc != nil { // 小屏或高缩放时不能超出屏幕，否则标题栏会被顶出去
		opt.Width = min(opt.Width, sc.WorkArea.Width-40)
		opt.Height = min(opt.Height, sc.WorkArea.Height-40)
	}
	w := s.app.Window.NewWithOptions(opt)
	w.OnWindowEvent(events.Common.WindowShow, func(*application.WindowEvent) { s.syncTitleBar() })
	w.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		s.mu.Lock()
		allow, exit := s.allowClose, s.set.CloseAction == "exit"
		s.mu.Unlock()
		if allow {
			return
		}
		e.Cancel()
		if exit {
			go s.quit()
			return
		}
		s.hide()
	})
	return w
}

// hide 隐藏窗口，并按设置安排进入轻量模式。
func (s *Shell) hide() {
	s.rememberBounds()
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

func (s *Shell) quit() {
	if !s.quitting.TryLock() {
		return
	}
	defer s.quitting.Unlock()
	s.rememberBounds()
	if err := s.prepareClose(); err != nil {
		log.Println("退出前保存:", err)
		if !confirmBox("正在编辑的内容没能保存，退出会丢失。仍要退出吗？") {
			s.show()
			return
		}
	}
	s.app.Quit()
}

func (s *Shell) buildTray(icon []byte) {
	s.tray = s.app.SystemTray.New()
	s.tray.SetIcon(icon)
	s.tray.SetTooltip("原子笔记")
	s.tray.OnClick(s.show)
	s.refreshTray()
}

// refreshTray 按当前设置重建托盘菜单。
func (s *Shell) refreshTray() {
	s.mu.Lock()
	light := s.set.LightAfterMinutes
	s.mu.Unlock()
	m := s.app.NewMenu()
	m.Add("打开原子笔记").OnClick(func(*application.Context) { s.show() })
	m.Add("立即同步").OnClick(func(*application.Context) { s.onSync() })
	m.Add("设置…").OnClick(func(*application.Context) { s.openSettings() })
	m.AddSeparator()
	m.Add("立即进入轻量模式").OnClick(func(*application.Context) { s.lightNow() })
	sub := m.AddSubmenu("关闭窗口后进入轻量模式")
	for _, c := range lightChoices {
		sub.AddRadio(c.label, c.minutes == light).OnClick(func(*application.Context) {
			go func() {
				v := s.GetSettings()
				v.LightAfterMinutes = c.minutes
				if _, err := s.SaveSettings(v); err != nil {
					log.Println("保存设置:", err)
				}
			}()
		})
	}
	m.AddSeparator()
	m.Add("退出").OnClick(func(*application.Context) { go s.quit() })
	s.tray.SetMenu(m)
}
