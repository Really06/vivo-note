package main

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/services/notifications"

	"vivonote/internal/creds"
	"vivonote/internal/syncer"
)

const (
	loginLifetime = 14 * 24 * time.Hour // 登录 cookie 的有效期，再次访问不会延长（2026-12-26 实测）
	remindBefore  = 3 * 24 * time.Hour
)

// LoginInfo 供界面显示登录期限。
type LoginInfo struct {
	LoggedAt int64 `json:"loggedAt"` // 0 = 未登录
	Expires  int64 `json:"expires"`
	Soon     bool  `json:"soon"` // 已进入提醒期
}

// expiry 在登录快到期和已失效时提醒。窗口开着由界面显示横幅，否则发系统通知。
type expiry struct {
	mu       sync.Mutex
	loggedAt time.Time
	reminded string // 已发过通知的日期
	lost     bool   // 已就“登录失效”发过通知

	visible func() bool
	notify  func(title, body string)
	changed func(LoginInfo)
}

func (e *expiry) info(now time.Time) LoginInfo {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.loggedAt.IsZero() {
		return LoginInfo{}
	}
	end := e.loggedAt.Add(loginLifetime)
	return LoginInfo{e.loggedAt.UnixMilli(), end.UnixMilli(), end.Sub(now) <= remindBefore}
}

// set 记录登录时间；零值表示已退出登录。
func (e *expiry) set(at time.Time) {
	e.mu.Lock()
	e.loggedAt, e.reminded, e.lost = at, "", false
	e.mu.Unlock()
	e.changed(e.info(time.Now()))
}

// check 每小时调用一次。同一天只通知一次。
func (e *expiry) check(now time.Time) {
	i := e.info(now)
	if !i.Soon {
		return
	}
	e.changed(i)
	day := now.Format("2006-01-02")
	e.mu.Lock()
	skip := e.reminded == day || e.lost || e.visible()
	if !skip {
		e.reminded = day
	}
	e.mu.Unlock()
	if skip {
		return
	}
	if left := time.UnixMilli(i.Expires).Sub(now); left > 0 {
		e.notify("vivo 登录即将到期", fmt.Sprintf("%s到期，到期后暂停同步。点此打开原子笔记重新登录。", leftText(left)))
	} else {
		e.notify("vivo 登录已到期", "点此打开原子笔记重新登录，本机的笔记不受影响。")
	}
}

func leftText(d time.Duration) string {
	if d < 24*time.Hour {
		return fmt.Sprintf("约 %d 小时后", max(1, int(d.Hours())))
	}
	return fmt.Sprintf("约 %d 天后", int((d+12*time.Hour)/(24*time.Hour)))
}

// onState 在服务端拒绝凭证时通知一次。
func (e *expiry) onState(s syncer.State) {
	e.mu.Lock()
	fire := s.NeedLogin && !e.lost && !e.visible()
	e.lost = s.NeedLogin && (e.lost || fire)
	e.mu.Unlock()
	if fire {
		e.notify("vivo 登录已失效", "同步已暂停，改动会先存在本机。点此打开原子笔记重新登录。")
	}
}

// loggedAt 返回凭证的登录时间；旧版本没有记录，用凭证文件的修改时间。
func loggedAt(c creds.Creds, path string) time.Time {
	if c.LoggedAt > 0 {
		return time.UnixMilli(c.LoggedAt)
	}
	if fi, err := os.Stat(path); err == nil {
		return fi.ModTime()
	}
	return time.Now()
}

func (s *Shell) GetLogin() LoginInfo { return s.expiry.info(time.Now()) }

// Relogin 提前重新登录。网页登录状态还在时，登录页会直接沿用旧凭证，所以要先清掉 WebView 里的 cookie，
// 而它们在窗口打开时被占用。因此：保存并关闭主窗口 → 清 cookie → 打开登录窗口。原凭证在新登录成功前一直有效。
func (s *Shell) Relogin() error {
	if err := s.prepareClose(); err != nil {
		return errors.New("正在编辑的内容还没保存成功，请稍后再试")
	}
	go func() {
		s.mu.Lock()
		s.seq++
		s.stopTimer()
		w := s.win
		s.win, s.allowClose = nil, true
		s.mu.Unlock()
		if w != nil {
			w.Close()
		}
		if err := clearLoginCookies(s.dataDir); err != nil {
			log.Println("清除旧登录状态失败:", err)
		}
		s.login()
	}()
	return nil
}

// clearLoginCookies 等 WebView 进程退出后删除其 cookie 库。
func clearLoginCookies(dataDir string) error {
	dir := filepath.Join(dataDir, "webview", "EBWebView", "Default", "Network")
	var err error
	for range 40 {
		if err = os.Remove(filepath.Join(dir, "Cookies")); err == nil || errors.Is(err, os.ErrNotExist) {
			_ = os.Remove(filepath.Join(dir, "Cookies-journal"))
			return nil
		}
		time.Sleep(250 * time.Millisecond)
	}
	return err
}

// newNotifier 返回系统通知服务和发送函数；点击通知时打开窗口。
func newNotifier(show func()) (application.Service, func(title, body string)) {
	ns := notifications.New()
	ns.OnNotificationResponse(func(notifications.NotificationResult) { show() })
	return application.NewService(ns), func(title, body string) {
		if err := ns.SendNotification(notifications.NotificationOptions{ID: fmt.Sprint(time.Now().UnixNano()), Title: title, Body: body}); err != nil {
			log.Println("发送系统通知失败:", err)
		}
	}
}
