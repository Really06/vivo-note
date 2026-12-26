package main

import (
	"context"
	"embed"
	"errors"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/wailsapp/wails/v3/pkg/application"

	"vivonote/internal/creds"
	"vivonote/internal/service"
	"vivonote/internal/store"
	"vivonote/internal/syncer"
	"vivonote/internal/vivo"
)

//go:embed all:frontend/dist
var assets embed.FS

//go:embed winres/icon.ico
var trayIcon []byte

func main() {
	dataDir := filepath.Join(os.Getenv("LOCALAPPDATA"), "VivoNote")
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		log.Fatal(err)
	}
	openLog(filepath.Join(dataDir, "app.log"))
	credPath := filepath.Join(dataDir, "cred.bin")

	st, err := store.Open(dataDir)
	if err != nil {
		fatal("打开本地笔记库失败", err)
	}
	eng := syncer.New(st)
	login := &loginFlow{}
	shell := newShell(filepath.Join(dataDir, "settings.json"), eng.SetWindowOpen)
	svc := service.New(st, eng, service.Hooks{
		OnLogin: login.Open,
		OnLogout: func() {
			if err := os.Remove(credPath); err != nil && !errors.Is(err, os.ErrNotExist) {
				log.Println("清除凭证失败:", err)
			}
		},
		Emit: func(name string, data any) { login.app.Event.Emit(name, data) },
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
		Services: []application.Service{
			application.NewService(svc),
			application.NewService(shell),
		},
		Assets: application.AssetOptions{
			Handler:        routes(service.ResHandler(svc)),
			Middleware:     sameOriginOnly,
			DisableLogging: true,
		},
		RawMessageHandler: login.HandleRaw,
		SingleInstance: &application.SingleInstanceOptions{
			UniqueID:               "vivonote-desktop",
			OnSecondInstanceLaunch: func(application.SecondInstanceData) { shell.show() },
		},
		Windows: application.WindowsOptions{
			DisableQuitOnLastWindowClosed: true,
			WebviewUserDataPath:           filepath.Join(dataDir, "webview"),
			AdditionalBrowserArgs:         strings.Fields(os.Getenv("VIVONOTE_WEBVIEW_ARGS")), // 仅供本机调试
		},
		OnShutdown: func() {
			eng.Stop()
			if err := st.Close(); err != nil {
				log.Println("关闭笔记库:", err)
			}
		},
	})
	login.app, shell.app = app, app
	login.done = func(c creds.Creds) {
		if err := connect(c); err != nil {
			log.Println("登录未生效:", err)
			app.Dialog.Error().SetTitle("登录未生效").SetMessage(err.Error()).Show()
			return
		}
		if err := creds.Save(credPath, c); err != nil {
			log.Println("保存凭证失败:", err)
		}
		shell.show()
	}
	if c, err := creds.Load(credPath); err == nil {
		if err := connect(c); err != nil {
			log.Println("无法使用已保存的登录:", err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		log.Println("读取凭证失败，需要重新登录:", err)
	}
	eng.Start(context.Background())
	shell.buildTray(trayIcon, eng.SyncNow)
	if err := app.GlobalShortcut.Register(hotkey, shell.show); err != nil {
		log.Println("注册快捷键失败:", err)
	}
	shell.show()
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
