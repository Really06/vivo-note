package service

import (
	"context"
	"errors"
	"log"
	"mime"
	"net/http"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"vivonote/internal/store"
	"vivonote/internal/syncer"
	"vivonote/internal/vivo"
)

// imageTypes 是允许在页面内直接显示的类型（不含 SVG，它可以带脚本）。
var imageTypes = map[string]string{
	"image/png": "png", "image/jpeg": "jpg", "image/gif": "gif", "image/webp": "webp", "image/bmp": "bmp",
}

// 网页端生成的资源 guid 不是标准 UUID，只有约 30 位字母数字。
var guidRe = regexp.MustCompile(`^[0-9A-Za-z]{16,64}$`)

var errOffline = errors.New("附件尚未缓存，当前未登录")

const downloadTimeout = 5 * time.Minute

// resLoader 提供附件：先查磁盘缓存，没有则下载并落盘。
type resLoader struct {
	st  *store.Store
	eng *syncer.Engine

	mu    sync.Mutex
	calls map[string]*resCall // 正在进行的下载
}

type resCall struct {
	done chan struct{}
	data []byte
	err  error
}

func (l *resLoader) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	guid, ok := strings.CutPrefix(r.URL.Path, "/res/")
	if !ok || !guidRe.MatchString(guid) {
		http.NotFound(w, r)
		return
	}
	res, err := l.st.Resource(guid)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	thumb := r.URL.Query().Get("thumb") == "1" && res.Category == 3 // 其它附件没有缩略图，服务端返回 406
	data, err := l.load(r.Context(), res, thumb)
	if err != nil {
		if r.Context().Err() == nil {
			log.Printf("附件 %s 读取失败 (%T)", guid, err) // 错误文字可能带下载凭证，不写入日志
		}
		http.Error(w, "附件暂时无法读取", http.StatusBadGateway)
		return
	}
	ct := http.DetectContentType(data)
	if _, ok := imageTypes[ct]; !ok {
		ct = "application/octet-stream"
		h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": res.Name}))
	}
	h.Set("Content-Type", ct)
	h.Set("Cache-Control", "private, max-age=86400")
	http.ServeContent(w, r, "", time.Time{}, strings.NewReader(string(data)))
}

func (l *resLoader) load(ctx context.Context, r *store.Resource, thumb bool) ([]byte, error) {
	if thumb {
		if data, err := l.st.ReadBlob(r.Blob, true); err == nil {
			return data, nil
		}
	}
	// 没有缩略图但有原图时直接用原图
	if data, err := l.st.ReadBlob(r.Blob, false); err == nil {
		return data, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if r.ResourceKey == "" {
		return nil, errors.New("附件文件已丢失")
	}
	key := r.Blob
	if thumb {
		key += "_thumb"
	}
	l.mu.Lock()
	c := l.calls[key]
	if c == nil {
		c = &resCall{done: make(chan struct{})}
		l.calls[key] = c
		go func() { // 不受单个请求取消的影响，下载完即入缓存
			c.data, c.err = l.download(r, thumb)
			l.mu.Lock()
			delete(l.calls, key)
			l.mu.Unlock()
			close(c.done)
		}()
	}
	l.mu.Unlock()
	select {
	case <-c.done:
		return c.data, c.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (l *resLoader) download(r *store.Resource, thumb bool) ([]byte, error) {
	// 上一个下载可能恰好在查缓存之后完成
	if data, err := l.st.ReadBlob(r.Blob, thumb); err == nil {
		return data, nil
	}
	api := l.eng.Client()
	if api == nil {
		return nil, errOffline
	}
	ctx, cancel := context.WithTimeout(context.Background(), downloadTimeout)
	defer cancel()
	data, _, err := api.Download(ctx, r.Resource, thumb)
	if err == nil && len(data) == 0 {
		err = errors.New("下载内容为空")
	}
	if err == nil && r.Category == 3 && data[0] == '{' { // 错误信息而不是图片，不能写入缓存
		err = errors.New("下载内容不是图片")
	}
	if err != nil {
		var a *vivo.APIError
		if errors.As(err, &a) && a.Code == vivo.CodeUnauthorized {
			l.eng.SyncNow() // 由引擎确认登录失效
		}
		return nil, err
	}
	if err := l.st.WriteBlob(r.Blob, thumb, data); err != nil {
		log.Println("附件写入缓存失败:", err)
	}
	return data, nil
}
