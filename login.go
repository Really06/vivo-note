package main

import (
	"encoding/json"
	"net/url"
	"strings"
	"sync"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"vivonote/internal/creds"
)

const (
	loginWindowName = "login"
	loginHost       = "pc.vivo.com.cn"
	loginURL        = "https://passport.vivo.com.cn/#/login?client_id=131&redirect_uri=https%3A%2F%2Fpc.vivo.com.cn%2Fsuite"
	credPrefix      = "vivo-cred:"
)

// 登录完成后跳回 pc.vivo.com.cn，此时在同源页面内换取接口凭证并交回程序。
const loginScript = `(async()=>{
  if(location.hostname!=="pc.vivo.com.cn"||window.__vnBusy)return; window.__vnBusy=1;
  for(let i=0;i<10;i++){
    try{
      const r=await fetch("/note-api/account/getUserCookie",{credentials:"include"});
      const b=await r.json(), d=b.data||b;
      const token=d.vivo_account_cookie_iqoo_vivotoken, openId=d.vivo_account_cookie_iqoo_openid;
      if(token&&openId){window.chrome.webview.postMessage("vivo-cred:"+JSON.stringify({token,openId}));return;}
    }catch(e){}
    await new Promise(r=>setTimeout(r,1000));
  }
  window.__vnBusy=0;
})()`

type loginFlow struct {
	mu   sync.Mutex
	app  *application.App
	win  *application.WebviewWindow
	done func(creds.Creds)
	ok   bool // 本次窗口已取得凭证
	// canceled 在没登录就关掉窗口时调用，回到主窗口。
	canceled func()
}

// Open 打开登录窗口；已打开则只聚焦。
func (l *loginFlow) Open() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.win != nil {
		l.win.Show().Focus()
		return
	}
	w := l.app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name: loginWindowName, Title: "登录 vivo 账号", Width: 1000, Height: 720, URL: loginURL,
	})
	l.win, l.ok = w, false
	w.OnWindowEvent(events.Windows.WebViewNavigationCompleted, func(*application.WindowEvent) {
		// 外部页面不会加载 Wails 运行时，这里手动标记就绪，ExecJS 才会执行。
		w.HandleMessage("wails:runtime:ready")
		w.ExecJS(loginScript)
	})
	w.OnWindowEvent(events.Common.WindowClosing, func(*application.WindowEvent) {
		l.mu.Lock()
		canceled := !l.ok
		l.win = nil
		l.mu.Unlock()
		if canceled {
			go l.canceled()
		}
	})
}

// HandleRaw 只接受登录窗口中、来自 vivo 办公套件域名的凭证消息。
func (l *loginFlow) HandleRaw(w application.Window, msg string, o *application.OriginInfo) {
	if w.Name() != loginWindowName || !strings.HasPrefix(msg, credPrefix) || o == nil {
		return
	}
	if u, err := url.Parse(o.Origin); err != nil || u.Scheme != "https" || u.Host != loginHost {
		return
	}
	var c creds.Creds
	if json.Unmarshal([]byte(strings.TrimPrefix(msg, credPrefix)), &c) != nil || c.Token == "" || c.OpenID == "" {
		return
	}
	l.mu.Lock()
	l.ok = true
	l.mu.Unlock()
	w.Close()
	l.done(c)
}
