package main

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"vivonote/internal/agent"
	"vivonote/internal/creds"
	"vivonote/internal/mcpcli"
	"vivonote/internal/service"
	"vivonote/internal/setup"
	"vivonote/internal/store"
	"vivonote/internal/syncer"
	"vivonote/internal/vivo"
)

//go:embed all:frontend/dist
var assets embed.FS

//go:embed winres/icon.ico
var trayIcon []byte

//go:embed winres/icon.png
var appIcon []byte

func main() {
	if len(os.Args) > 1 && os.Args[1] == "mcp" { // 只做转发，不碰日志、笔记库和单实例
		os.Exit(mcpcli.Run(version))
	}
	if len(os.Args) > 1 && os.Args[1] == "setup" { // 由安装程序调用
		os.Exit(setup.Run(os.Args[2:]))
	}
	dataDir := setup.DataDir()
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		log.Fatal(err)
	}
	openLog(filepath.Join(dataDir, "app.log"))
	cleanPDFTemp(dataDir)
	credPath := filepath.Join(dataDir, "cred.bin")

	st, err := store.Open(dataDir)
	if err != nil {
		fatal("打开本地笔记库失败", err)
	}
	eng := syncer.New(st)
	login := &loginFlow{}
	shell := newShell(dataDir, eng.SetWindowOpen)
	notifier, notify := newNotifier(shell.show)
	exp := &expiry{
		visible: func() bool { w := shell.window(); return w != nil && w.IsVisible() },
		notify:  notify,
		changed: func(i LoginInfo) {
			if login.app != nil {
				login.app.Event.Emit("login-info", i)
			}
		},
	}
	shell.expiry, shell.login = exp, login.Open
	login.canceled = shell.show
	svc := service.New(st, eng, service.Hooks{
		OnLogin: login.Open,
		OnLogout: func() {
			if err := os.Remove(credPath); err != nil && !errors.Is(err, os.ErrNotExist) {
				log.Println("清除凭证失败:", err)
			}
			exp.set(time.Time{})
		},
		Emit: func(name string, data any) {
			if s, ok := data.(syncer.State); ok {
				go exp.onState(s)
			}
			login.app.Event.Emit(name, data)
		},
	})
	shell.st, shell.svc, shell.onSync = st, svc, eng.SyncNow
	exe, err := os.Executable()
	if err != nil {
		fatal("启动失败", err)
	}
	ag := agent.New(agent.Options{
		Store: st, DataDir: dataDir, Exe: exe, Version: version,
		LocalChanged: eng.LocalChanged,
		Emit:         func(name string, data any) { login.app.Event.Emit(name, data) },
		ShowWindow:   shell.show,
		WindowOpen:   func() bool { return shell.window() != nil },
	})
	connect := func(c creds.Creds) error {
		if err := st.BindAccount(c.OpenID); err != nil {
			return err
		}
		eng.SetClient(guardAPI(vivo.NewClient(c.Token, c.OpenID)))
		return nil
	}

	app := application.New(application.Options{
		Name: "VivoNote",
		Icon: appIcon,
		Services: []application.Service{
			application.NewService(svc),
			application.NewService(shell),
			application.NewService(ag.Panel),
			notifier,
		},
		Assets: application.AssetOptions{
			Handler:        routes(service.ResHandler(svc)),
			Middleware:     sameOriginOnly,
			DisableLogging: true,
		},
		RawMessageHandler: login.HandleRaw,
		ErrorHandler:      func(err error) { recordError(shell, "框架错误: "+err.Error(), "") },
		PanicHandler: func(p *application.PanicDetails) {
			recordError(shell, fmt.Sprint("panic: ", p.Error), p.FullStackTrace)
		},
		SingleInstance: &application.SingleInstanceOptions{
			UniqueID: setup.AppID,
			OnSecondInstanceLaunch: func(d application.SecondInstanceData) {
				if !slices.Contains(d.Args, hiddenArg) { // 开机自启或 MCP 拉起时不弹窗
					shell.show()
				}
			},
		},
		Windows: application.WindowsOptions{
			DisableQuitOnLastWindowClosed: true,
			WebviewUserDataPath:           filepath.Join(dataDir, "webview"),
			AdditionalBrowserArgs:         strings.Fields(os.Getenv("VIVONOTE_WEBVIEW_ARGS")), // 仅供本机调试
		},
		OnShutdown: func() {
			ag.Close()
			eng.Stop()
			if err := st.Close(); err != nil {
				log.Println("关闭笔记库:", err)
			}
			shell.crash.clean()
		},
	})
	// 走到这里说明是唯一实例（第二个实例在 application.New 里就退出了）
	shell.crash = startCrashLog(dataDir)
	login.app, shell.app = app, app
	if err := setup.OnQuit(shell.quit); err != nil {
		log.Println("无法接收安装程序的退出请求:", err)
	}
	login.done = func(c creds.Creds) {
		if err := connect(c); err != nil {
			log.Println("登录未生效:", err)
			app.Dialog.Error().SetTitle("登录未生效").SetMessage(err.Error()).Show()
			return
		}
		at := time.Now()
		if old, err := creds.Load(credPath); err == nil && old.Token == c.Token { // 网页沿用了旧凭证，期限不变
			at = loggedAt(old, credPath)
		}
		c.LoggedAt = at.UnixMilli()
		if err := creds.Save(credPath, c); err != nil {
			log.Println("保存凭证失败:", err)
		}
		exp.set(at)
		shell.show()
	}
	c, err := creds.Load(credPath)
	loggedIn := err == nil
	if loggedIn {
		if err := connect(c); err != nil {
			log.Println("无法使用已保存的登录:", err)
		}
		exp.set(loggedAt(c, credPath))
	} else if !errors.Is(err, os.ErrNotExist) {
		log.Println("读取凭证失败，需要重新登录:", err)
	}
	go func() {
		time.Sleep(time.Minute) // 等界面和通知服务就绪
		for {
			exp.check(time.Now())
			time.Sleep(time.Hour)
		}
	}()
	eng.Start(context.Background())
	ag.Start()
	shell.buildTray(trayIcon)
	app.Event.OnApplicationEvent(events.Common.ThemeChanged, func(*application.ApplicationEvent) { shell.syncTitleBar() })
	if err := shell.changeHotkey("", shell.set.Hotkey); err != nil {
		log.Println(err)
	}
	// 开机自启时留在托盘；没登录过则仍显示窗口。启动完成后才有屏幕信息，窗口大小要据此确定。
	if !(slices.Contains(os.Args[1:], hiddenArg) && loggedIn) {
		app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) { shell.show() })
	}
	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}

func openLog(path string) {
	if fi, err := os.Stat(path); err == nil && fi.Size() > 1<<20 {
		_ = os.Rename(path, path+".old")
	}
	if f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
		log.SetOutput(f)
	}
}

func routes(res http.Handler) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/res/", res)
	dist, err := fs.Sub(assets, "frontend/dist")
	if err != nil {
		log.Fatal(err)
	}
	mux.Handle("/", application.BundledAssetFileServer(dist))
	return mux
}

// sameOriginOnly 拒绝其它网站（例如登录窗口里的页面）调用本程序的内部接口。
func sameOriginOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if o := r.Header.Get("Origin"); o != "" && o != "http://wails.localhost" {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func recordError(s *Shell, what, detail string) {
	if s.crash != nil {
		s.crash.record(what, detail)
	} else {
		log.Println(what)
	}
}
