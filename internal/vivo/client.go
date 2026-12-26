package vivo

import (
	"bytes"
	"context"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	defaultBaseURL  = "https://pc.vivo.com.cn/note-api"
	defaultCloudURL = "https://pc.vivo.com.cn/clouddisk-api"
	webVersion      = "7.2.1"

	apiTimeout      = 30 * time.Second
	transferTimeout = 10 * time.Minute // 单次上传/下载
	maxAPIResponse  = 64 << 20
)

var (
	// ErrEmptyChangeSet：Push 收到空的 ChangeSet，未发送任何请求。
	ErrEmptyChangeSet = errors.New("没有要提交的改动")
	// ErrExpunge：改动里带有 deleted=-1（永久删除），本程序拒绝提交。
	ErrExpunge = errors.New("不支持永久删除")

	errFormat = errors.New("响应格式异常")
)

// Client 实现 API，可被多个 goroutine 同时使用。导出字段须在首次请求前设置。
type Client struct {
	BaseURL  string // note-api 基址
	CloudURL string // clouddisk-api 基址
	HTTP     *http.Client

	token, openID string
	pub           *rsa.PublicKey
	maxDownload   int64

	stsMu     sync.Mutex
	sts       string
	stsExpire time.Time
}

var _ API = (*Client)(nil)

var readOnlyPaths = map[string]bool{
	"/sync/getSyncState": true, "/sync/getSyncChunk/v2": true, "/note/getContent/v2": true,
	"/service/getRecentlyDeleted/v2": true, "/noteBook/getList": true, metaPath + "getStsToken.do": true,
}

// NewClient 用登录得到的 token 和 openId 创建客户端。
func NewClient(token, openID string) *Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.IdleConnTimeout = 10 * time.Second // 短于轮询间隔，避免复用服务端已关闭的连接
	return &Client{
		BaseURL: defaultBaseURL, CloudURL: defaultCloudURL, HTTP: &http.Client{Transport: tr},
		token: token, openID: openID, pub: jvqPublicKey, maxDownload: 200 << 20,
	}
}

// httpError 是非 200（且非 401）的 HTTP 状态。
type httpError struct {
	name   string
	status int
}

func (e *httpError) Error() string { return fmt.Sprintf("%s: HTTP %d", e.name, e.status) }

// send 发出请求并读取响应。name 只用于错误信息；错误里不带 URL（查询参数含凭证）。
func (c *Client) send(req *http.Request, name string, limit int64, redirect func(*http.Request, []*http.Request) error) ([]byte, http.Header, error) {
	req.Header.Set("Accept", "application/json, text/plain, */*")
	hc := *c.HTTP
	hc.CheckRedirect = redirect
	res, err := hc.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return nil, nil, fmt.Errorf("%s: 网络错误: %w", name, err)
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusUnauthorized {
		return nil, nil, &APIError{Path: name, Code: CodeUnauthorized, Msg: "HTTP 401"}
	}
	if res.StatusCode != http.StatusOK {
		return nil, nil, &httpError{name, res.StatusCode}
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil {
		return nil, nil, fmt.Errorf("%s: 读取响应失败: %w", name, err)
	}
	if int64(len(body)) > limit {
		return nil, nil, fmt.Errorf("%s: 响应超过 %d 字节上限", name, limit)
	}
	return body, res.Header, nil
}

// 接口请求不跟随重定向：token/openId 是自定义头，Go 会原样带到新地址。
func noRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

// call 调用 base+path，返回响应的 data。以 /v2 结尾的接口使用加密信封。
func (c *Client) call(ctx context.Context, base, path string, params any) (json.RawMessage, error) {
	payload, err := json.Marshal(params)
	if err != nil {
		return nil, fmt.Errorf("%s: 请求编码失败", path)
	}
	var s session
	encrypted := strings.HasSuffix(path, "/v2")
	if encrypted {
		var env string
		if env, s, err = seal(c.pub, payload); err != nil {
			return nil, fmt.Errorf("%s: 加密失败: %w", path, err)
		}
		payload, _ = json.Marshal(map[string]string{"jvq_param": env})
	}

	ctx, cancel := context.WithTimeout(ctx, apiTimeout)
	defer cancel()
	var body []byte
	for retried := false; ; retried = true {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(base, "/")+path, bytes.NewReader(payload))
		if err != nil {
			return nil, fmt.Errorf("%s: 接口地址无效", path)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("token", c.token)
		req.Header.Set("openId", c.openID)
		req.Header.Set("source", "1")
		req.Header.Set("version", webVersion)
		body, _, err = c.send(req, path, maxAPIResponse, noRedirect)
		if err == nil {
			break
		}
		// 服务端会随时关掉空闲连接。只有不改数据的接口可以放心重发。
		if retried || !readOnlyPaths[path] || !(errors.Is(err, io.EOF) || errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.Errno(10054))) {
			return nil, err
		}
	}

	if encrypted {
		var wrapped struct {
			Response string `json:"jvq_response"`
		}
		if json.Unmarshal(body, &wrapped) != nil {
			return nil, fmt.Errorf("%s: 响应不是 JSON", path)
		}
		// 出错时服务端可能直接返回明文结构。
		if wrapped.Response != "" {
			if body, err = s.open(wrapped.Response); err != nil {
				return nil, fmt.Errorf("%s: %w", path, err)
			}
		}
	}
	return c.result(path, body)
}

// result 解析 {code, msg, data}。
func (c *Client) result(name string, body []byte) (json.RawMessage, error) {
	var r struct {
		Code json.RawMessage `json:"code"`
		Msg  json.RawMessage `json:"msg"`
		Data json.RawMessage `json:"data"`
	}
	if json.Unmarshal(body, &r) != nil {
		return nil, fmt.Errorf("%s: 响应不是 JSON", name)
	}
	code, err := rawInt(r.Code)
	if err != nil || len(r.Code) == 0 || string(r.Code) == "null" {
		return nil, fmt.Errorf("%s: %w", name, errFormat)
	}
	if code != 0 {
		return nil, &APIError{Path: name, Code: int(code), Msg: c.clean(r.Msg)}
	}
	return r.Data, nil
}

// clean 处理服务端的错误文字：去掉可能回显的凭证并限制长度。
func (c *Client) clean(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	msg := rawText(raw)
	for _, secret := range []string{c.token, c.openID} {
		if secret != "" {
			msg = strings.ReplaceAll(msg, secret, "***")
		}
	}
	if r := []rune(msg); len(r) > 100 {
		msg = string(r[:100])
	}
	return msg
}

func (c *Client) api(ctx context.Context, path string, params any) (json.RawMessage, error) {
	return c.call(ctx, c.BaseURL, path, params)
}

// UpdateCount 返回账号当前的同步序号。
func (c *Client) UpdateCount(ctx context.Context) (int64, error) {
	const path = "/sync/getSyncState"
	data, err := c.api(ctx, path, map[string]any{"type": 0})
	if err != nil {
		return 0, err
	}
	r := struct {
		UpdateCount int64 `json:"updateCount"`
	}{-1}
	if err := decodeObj(data, &r); err != nil || r.UpdateCount < 0 {
		return 0, fmt.Errorf("%s: %w", path, errFormat)
	}
	return r.UpdateCount, nil
}

// SyncChunk 拉取 afterUSN 之后的一页改动；maxEntries <= 0 时取 200。
func (c *Client) SyncChunk(ctx context.Context, afterUSN int64, maxEntries int) (*SyncChunk, error) {
	const path = "/sync/getSyncChunk/v2"
	if maxEntries <= 0 {
		maxEntries = 200
	}
	data, err := c.api(ctx, path, map[string]any{"type": 0, "afterUsn": afterUSN, "maxEntries": maxEntries, "syncProtocolVersion": 200})
	if err != nil {
		return nil, err
	}
	chunk, err := decodeSyncChunk(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return chunk, nil
}

// GetContent 返回笔记正文 HTML。
func (c *Client) GetContent(ctx context.Context, noteGUID string) (string, error) {
	const path = "/note/getContent/v2"
	data, err := c.api(ctx, path, map[string]any{"guid": noteGUID})
	if err != nil {
		return "", err
	}
	var content string // data 为 null 时保持空串
	if json.Unmarshal(data, &content) != nil {
		return "", fmt.Errorf("%s: %w", path, errFormat)
	}
	return content, nil
}

// Push 用一次 combineSync 提交改动。ChangeSet 全空时返回 ErrEmptyChangeSet，不发请求。
// 任何情况下 delete 数组都为空；移入回收站走 deleteSync.remove。
func (c *Client) Push(ctx context.Context, lastUpdateCount int64, cs ChangeSet) (*PushResult, error) {
	const path = "/sync/combineSync/v2"
	if len(cs.CreateNotes)+len(cs.UpdateNotes)+len(cs.CreateResources)+len(cs.TrashNotes) == 0 {
		return nil, ErrEmptyChangeSet
	}
	for _, list := range [][]NotePatch{cs.CreateNotes, cs.UpdateNotes} {
		for _, n := range list {
			if v, ok := n["deleted"]; ok && fmt.Sprint(v) == "-1" {
				return nil, ErrExpunge
			}
		}
	}
	resources := append([]Resource{}, cs.CreateResources...)
	for i := range resources {
		switch resources[i].Deleted {
		case DeletedExpunged:
			return nil, ErrExpunge
		case DeletedTrash: // 零值：新建资源应为正常状态
			resources[i].Deleted = DeletedNormal
		}
	}

	// 所有数组都要编码成 [] 而不是 null。
	wrap := func(notes []NotePatch, res []Resource) map[string]any {
		return map[string]any{
			"type": 0, "lastUpdateCount": lastUpdateCount,
			"noteBooks": []any{}, "notes": append([]NotePatch{}, notes...),
			"tags": []any{}, "resources": append([]Resource{}, res...),
		}
	}
	req := map[string]any{"type": 0, "lastUpdateCount": lastUpdateCount}
	if len(cs.CreateNotes)+len(resources) > 0 {
		req["createSync"] = wrap(cs.CreateNotes, resources)
	}
	if len(cs.UpdateNotes) > 0 {
		req["updateSync"] = wrap(cs.UpdateNotes, nil)
	}
	if len(cs.TrashNotes) > 0 {
		group := func(notes []string) map[string]any {
			return map[string]any{"noteBooks": []any{}, "notes": append([]string{}, notes...), "tags": []any{}, "resources": []any{}}
		}
		req["deleteSync"] = map[string]any{
			"type": 0, "lastUpdateCount": lastUpdateCount,
			"delete": group(nil), "remove": group(cs.TrashNotes),
		}
	}
	data, err := c.api(ctx, path, req)
	if err != nil {
		return nil, err
	}
	res, err := decodePushResult(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return res, nil
}

func decodePushResult(data []byte) (*PushResult, error) {
	var w wireGroup
	var head struct {
		UpdateCount int64 `json:"updateCount"`
	}
	if json.Unmarshal(data, &w) != nil {
		return nil, errFormat
	}
	if err := decodeObj(data, &head); err != nil {
		return nil, err
	}
	type item struct {
		GUID string `json:"guid"`
		USN  int64  `json:"updateSequenceNum"`
	}
	out := &PushResult{UpdateCount: head.UpdateCount, USN: map[string]int64{}}
	for _, raws := range [][]json.RawMessage{w.NoteBooks, w.Notes, w.Resources} {
		items, err := decodeList[item](raws)
		if err != nil {
			return nil, err
		}
		for _, it := range items {
			out.USN[it.GUID] = it.USN
		}
	}
	return out, nil
}

// MoveNotes 把笔记移到 noteBookGUID（"0" = 未分类）。guids 为空时什么都不做。
func (c *Client) MoveNotes(ctx context.Context, lastUpdateCount int64, noteBookGUID string, guids []string) error {
	if len(guids) == 0 {
		return nil
	}
	now := time.Now().UnixMilli()
	items := make([]map[string]any, len(guids))
	for i, g := range guids {
		items[i] = map[string]any{"guid": g, "noteBookGuid": noteBookGUID, "attrUpdateTime": now}
	}
	_, err := c.api(ctx, "/note/update/v2", map[string]any{"lastUpdateCount": lastUpdateCount, "syncUp": items})
	return err
}

// RestoreNotes 从回收站恢复笔记。guids 为空时什么都不做。
func (c *Client) RestoreNotes(ctx context.Context, lastUpdateCount int64, guids []string) error {
	if len(guids) == 0 {
		return nil
	}
	_, err := c.api(ctx, "/service/recover", map[string]any{"type": 0, "lastUpdateCount": lastUpdateCount, "notes": guids, "documents": []any{}})
	return err
}

// RecentlyDeleted 返回回收站的一页。
func (c *Client) RecentlyDeleted(ctx context.Context, beforeUSN int64, maxEntries int) ([]Note, error) {
	const path = "/service/getRecentlyDeleted/v2"
	data, err := c.api(ctx, path, map[string]any{"type": 0, "beforeUsn": beforeUSN, "maxEntries": maxEntries})
	if err != nil {
		return nil, err
	}
	var w *wireGroup
	if json.Unmarshal(data, &w) != nil || w == nil {
		return nil, fmt.Errorf("%s: %w", path, errFormat)
	}
	notes, err := decodeList[Note](w.Notes)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return notes, nil
}

// NoteBooks 返回全部笔记本。
func (c *Client) NoteBooks(ctx context.Context) ([]NoteBook, error) {
	const path = "/noteBook/getList"
	data, err := c.api(ctx, path, map[string]any{"maxEntries": 100000})
	if err != nil {
		return nil, err
	}
	var raws []json.RawMessage
	if json.Unmarshal(data, &raws) != nil {
		return nil, fmt.Errorf("%s: %w", path, errFormat)
	}
	books, err := decodeList[NoteBook](raws)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return books, nil
}

// CreateNoteBook 新建一个笔记本。
func (c *Client) CreateNoteBook(ctx context.Context, lastUpdateCount int64, b NoteBook) error {
	_, err := c.api(ctx, "/noteBook/create", map[string]any{"lastUpdateCount": lastUpdateCount, "syncUp": []any{map[string]any{
		"guid": b.GUID, "name": b.Name, "nameNew": b.NameNew, "createTime": b.CreateTime, "updateTime": b.UpdateTime,
		"iconColor": b.IconColor, "parentGuid": b.ParentGUID, "sort": b.Sort, "deleted": DeletedNormal,
	}}})
	return err
}

// RenameNoteBooks 一次提交多个笔记本的新名称。books 为空时什么都不做。
func (c *Client) RenameNoteBooks(ctx context.Context, lastUpdateCount int64, books []NoteBook) error {
	if len(books) == 0 {
		return nil
	}
	items := make([]map[string]any, len(books))
	for i, b := range books {
		items[i] = map[string]any{"guid": b.GUID, "name": b.Name, "nameNew": b.NameNew, "updateTime": b.UpdateTime}
	}
	_, err := c.api(ctx, "/noteBook/update", map[string]any{"lastUpdateCount": lastUpdateCount, "syncUp": items})
	return err
}

// DeleteNoteBooks 删除笔记本并保留笔记。本程序不使用会连同笔记删除的 expungeCascade。guids 为空时什么都不做。
func (c *Client) DeleteNoteBooks(ctx context.Context, lastUpdateCount int64, guids []string, moveTo string) error {
	if len(guids) == 0 {
		return nil
	}
	_, err := c.api(ctx, "/noteBook/expungeNoCascade", map[string]any{"lastUpdateCount": lastUpdateCount, "list": guids, "moveToGuid": moveTo})
	return err
}
