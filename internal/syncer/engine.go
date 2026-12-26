// Package syncer 是同步引擎：拉取远端变更、推送本地改动、处理冲突。
package syncer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/url"
	"sync"
	"time"

	"vivonote/internal/store"
	"vivonote/internal/vivo"
)

type Progress struct {
	Done  int `json:"done"`
	Total int `json:"total"`
}

// State 是推送给界面的同步状态。
type State struct {
	LoggedIn  bool      `json:"loggedIn"`
	NeedLogin bool      `json:"needLogin"`
	Syncing   bool      `json:"syncing"`
	Online    bool      `json:"online"`
	Pending   int       `json:"pending"`
	LastSync  int64     `json:"lastSync"`
	Error     string    `json:"error"`
	FirstSync *Progress `json:"firstSync,omitempty"`
}

// 时间参数，测试时会改小。
type timing struct {
	debounce, debounceMax   time.Duration // 本地改动后的等待；连续编辑时最多拖延多久
	pollOpen, pollClosed    time.Duration
	backoffMin, backoffMax  time.Duration
	flush                   time.Duration // 退出前推送的最长时间
	noteRetryMin, noteRetry time.Duration // 单条笔记被服务端拒绝后的重试间隔
	op, opWrite             time.Duration // 界面等待的操作：总时限，以及其中单次写入的时限（留出时间核对结果）
}

var defaultTiming = timing{
	debounce: 3 * time.Second, debounceMax: 15 * time.Second,
	pollOpen: 15 * time.Second, pollClosed: 5 * time.Minute,
	backoffMin: 5 * time.Second, backoffMax: 5 * time.Minute,
	flush:        5 * time.Second,
	noteRetryMin: 30 * time.Second, noteRetry: 30 * time.Minute,
	op: 30 * time.Second, opWrite: 12 * time.Second,
}

// retry 记录单条笔记的失败，避免反复请求。
type retry struct {
	at  time.Time
	n   int
	ver int64 // 失败时的版本，版本变了就立即重试
}

type Engine struct {
	st *store.Store
	t  timing

	onState func(State)
	onNotes func([]string)

	stateMu sync.Mutex // 保证状态事件按顺序送出

	mu      sync.Mutex
	api     vivo.API
	gen     int // 每次 SetClient 加一，用来忽略旧客户端的结果
	cancel  context.CancelFunc
	state   State // Pending 除外
	open    bool
	next    time.Time // 下一轮时间，零值表示不安排
	edited  time.Time // 本批改动中最早一次的时间
	fails   int
	force   bool // 用户要求立即同步：忽略单条笔记的重试间隔
	started bool
	wake    chan struct{}
	stop    chan struct{}
	stopped sync.Once
	done    chan struct{}
	ops     chan *op // 无缓冲：同步协程空闲时才收下

	// 以下只在同步协程中访问。
	contentRetry map[string]retry
	pushRetry    map[string]retry
	noteErr      string
	odd          int // 本轮不明原因的单条失败次数
	changed      map[string]bool
	changedAll   bool
	flushed      time.Time
	backfillAt   time.Time // 补拉失败后，此时间之前不再尝试
	leaving      bool      // 正在退出：历史版本不等编辑停下就上报
}

// New 创建引擎。SetClient 之前只提供离线状态。
func New(st *store.Store) *Engine {
	last, _ := st.MetaInt("lastSync")
	return &Engine{
		st: st, t: defaultTiming,
		onState: func(State) {}, onNotes: func([]string) {},
		state: State{Online: true, LastSync: last},
		wake:  make(chan struct{}, 1), stop: make(chan struct{}), done: make(chan struct{}),
		ops:          make(chan *op),
		contentRetry: map[string]retry{}, pushRetry: map[string]retry{}, changed: map[string]bool{},
	}
}

// SetHooks 设置事件回调，须在 Start 之前调用。onNotes 的空切片表示整体刷新。
func (e *Engine) SetHooks(onState func(State), onNotes func([]string)) {
	e.onState, e.onNotes = onState, onNotes
}

// Start 启动后台同步。ctx 取消会立即中断（不做退出前推送），正常退出应调用 Stop。
func (e *Engine) Start(ctx context.Context) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.started {
		return
	}
	e.started = true
	ctx, cancel := context.WithCancel(ctx)
	go func() {
		defer close(e.done)
		defer cancel()
		e.loop(ctx)
	}()
	go func() { // 停止信号到达后，进行中的一轮和最后一次推送合计最多再给 flush 时间
		select {
		case <-e.stop:
			select {
			case <-time.After(e.t.flush):
				cancel()
			case <-e.done:
			}
		case <-e.done:
		}
	}()
}

// Stop 停止引擎，返回前尽量推完本地改动（最多约 5 秒）。推不完的下次启动继续。
func (e *Engine) Stop() {
	e.stopped.Do(func() { close(e.stop) })
	e.mu.Lock()
	started := e.started
	e.mu.Unlock()
	if !started {
		return
	}
	select {
	case <-e.done:
	case <-time.After(e.t.flush + 2*time.Second):
	}
}

// SetClient 设置（登录后）或清除（nil，退出登录）接口客户端，并立即开始同步。
func (e *Engine) SetClient(api vivo.API) {
	e.mu.Lock()
	e.api = api
	e.gen++
	if e.cancel != nil {
		e.cancel()
	}
	e.state.LoggedIn = api != nil
	e.state.NeedLogin = false
	e.state.Error = ""
	e.state.FirstSync = nil
	e.fails = 0
	e.force = true
	e.next = time.Now()
	e.mu.Unlock()
	e.poke()
	e.emitState()
}

// Client 返回当前客户端，未登录时为 nil。
func (e *Engine) Client() vivo.API {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.api
}

// SyncNow 立即同步一次。
func (e *Engine) SyncNow() {
	e.mu.Lock()
	e.fails = 0
	e.force = true
	e.next = time.Now()
	e.mu.Unlock()
	e.poke()
}

// LocalChanged 通知有新的本地改动，约 3 秒后推送。
func (e *Engine) LocalChanged() {
	e.mu.Lock()
	now := time.Now()
	if e.edited.IsZero() {
		e.edited = now
	}
	t := now.Add(e.t.debounce)
	if limit := e.edited.Add(e.t.debounceMax); t.After(limit) {
		t = limit
	}
	if e.fails == 0 || e.next.IsZero() { // 退避期间不提前重试
		e.next = t
	}
	e.mu.Unlock()
	e.poke()
	e.emitState()
}

// SetWindowOpen 切换轮询间隔；窗口打开时立即检查一次。
func (e *Engine) SetWindowOpen(open bool) {
	e.mu.Lock()
	was := e.open
	e.open = open
	e.mu.Unlock()
	if open && !was {
		e.SyncNow()
	}
}

// State 返回当前状态。
func (e *Engine) State() State {
	n, err := e.st.PendingCount()
	if err != nil {
		log.Println("统计待同步笔记失败:", err)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	s := e.state
	s.Pending = n
	if s.FirstSync != nil {
		p := *s.FirstSync
		s.FirstSync = &p
	}
	return s
}

func (e *Engine) emitState() {
	e.stateMu.Lock()
	defer e.stateMu.Unlock()
	e.onState(e.State())
}

func (e *Engine) poke() {
	select {
	case e.wake <- struct{}{}:
	default:
	}
}

func (e *Engine) loop(ctx context.Context) {
	for {
		e.mu.Lock()
		var timer <-chan time.Time
		if e.api != nil && !e.state.NeedLogin && !e.next.IsZero() {
			timer = time.After(time.Until(e.next))
		}
		e.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-e.stop:
			n, err := e.st.PendingCount()
			h, _ := e.st.DueHistory(time.Now(), true, 1)
			if err != nil || n > 0 || len(h) > 0 {
				e.leaving = true
				e.run(ctx)
			}
			return
		case o := <-e.ops:
			e.runOp(ctx, o)
		case <-e.wake:
		case <-timer:
			e.run(ctx)
		}
	}
}

// session 是同步协程的一次工作：一轮同步或一个界面操作。
type session struct {
	ctx    context.Context
	cancel context.CancelFunc
	api    vivo.API
	gen    int
}

// begin 开始一次工作，未登录时返回 nil。
func (e *Engine) begin(parent context.Context) *session {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.api == nil || e.state.NeedLogin {
		return nil
	}
	ctx, cancel := context.WithCancel(parent)
	e.cancel = cancel
	e.next, e.edited = time.Time{}, time.Time{}
	return &session{ctx, cancel, e.api, e.gen}
}

// run 执行一轮同步，更新状态并安排下一轮。
func (e *Engine) run(parent context.Context) {
	s := e.begin(parent)
	if s == nil {
		return
	}
	e.mu.Lock()
	force := e.force
	e.force = false
	e.mu.Unlock()
	if force {
		clear(e.contentRetry)
		clear(e.pushRetry)
	}

	e.odd = 0
	err := e.round(s.ctx, s.api)
	if err == nil {
		e.reportHistory(s.ctx, s.api)
	}
	e.end(parent, s, err, true)
}

// end 结束一次工作：更新状态并安排下一轮。full 表示是完整的一轮同步。
func (e *Engine) end(parent context.Context, s *session, err error, full bool) {
	stopped := s.ctx.Err() != nil
	s.cancel()
	e.flushNotes()

	now := time.Now()
	e.mu.Lock()
	e.cancel = nil
	e.state.Syncing = false
	switch {
	case s.gen != e.gen: // 已换客户端，SetClient 已安排好下一轮
	case parent.Err() != nil: // 正在退出
	case !full && apiCode(err) != vivo.CodeUnauthorized && !isNetwork(err):
		e.next = now // 操作的错误由界面显示；随即完整同步一轮，补正文并推送本地改动
	case err == nil:
		e.fails = 0
		e.state.Online = true
		e.state.LastSync = now.UnixMilli()
		e.state.FirstSync = nil
		if len(e.contentRetry)+len(e.pushRetry) == 0 {
			e.noteErr = ""
		}
		e.state.Error = e.noteErr
		poll := e.t.pollClosed
		if e.open {
			poll = e.t.pollOpen
		}
		if e.next.IsZero() || e.next.After(now.Add(poll)) {
			e.next = now.Add(poll)
		}
	case apiCode(err) == vivo.CodeUnauthorized:
		e.state.NeedLogin = true
		e.state.LoggedIn = false
		e.state.Error = "登录已失效，请重新登录"
		e.next = time.Time{}
	default:
		e.state.Online = !isNetwork(err)
		e.state.Error = userText(err)
		d := e.t.backoffMin << min(e.fails, 10)
		e.fails++
		e.next = now.Add(min(d, e.t.backoffMax))
	}
	e.mu.Unlock()
	if err == nil && full {
		if err := e.st.SetMetaInt("lastSync", now.UnixMilli()); err != nil {
			log.Println("保存同步时间失败:", err)
		}
	} else if err != nil && !stopped {
		what := "同步失败:"
		if !full {
			what = "笔记本操作未完成:"
		}
		log.Println(what, logText(err))
	}
	e.emitState()
}

func (e *Engine) setSyncing() {
	e.mu.Lock()
	was := e.state.Syncing
	e.state.Syncing = true
	e.mu.Unlock()
	if !was {
		e.emitState()
	}
}

func (e *Engine) setProgress(done, total int) {
	e.mu.Lock()
	e.state.FirstSync = &Progress{done, total}
	e.mu.Unlock()
	e.emitState()
}

// noteChanges 累积界面变更，至多每 500 毫秒通知一次。
func (e *Engine) noteChanges(c store.Changes) {
	e.changedAll = e.changedAll || c.All
	for _, g := range c.Notes {
		e.changed[g] = true
	}
	if time.Since(e.flushed) > 500*time.Millisecond {
		e.flushNotes()
	}
}

func (e *Engine) flushNotes() {
	if !e.changedAll && len(e.changed) == 0 {
		return
	}
	guids := make([]string, 0, len(e.changed))
	for g := range e.changed {
		guids = append(guids, g)
	}
	all := e.changedAll
	e.changedAll = false
	clear(e.changed)
	e.flushed = time.Now()
	if all {
		e.onNotes([]string{})
	}
	if len(guids) > 0 { // 即使整体刷新也逐条告知，打开中的笔记据此重新载入
		e.onNotes(guids)
	}
}

// waiting 判断某条笔记是否还在重试间隔内。
func waiting(m map[string]retry, guid string, ver int64) bool {
	r, ok := m[guid]
	return ok && r.ver == ver && time.Now().Before(r.at)
}

func (e *Engine) noteFailed(m map[string]retry, guid string, ver int64, err error) {
	r := m[guid]
	if r.ver != ver {
		r = retry{ver: ver}
	}
	r.at = time.Now().Add(min(e.t.noteRetryMin<<min(r.n, 10), e.t.noteRetry))
	r.n++
	m[guid] = r
	e.noteErr = "部分笔记同步失败：" + userText(err)
	log.Printf("笔记 %s 同步失败: %s", guid, logText(err))
}

// localError 是本机原因（数据库、文件）造成的错误，与网络无关。
type localError struct{ error }

func (l localError) Unwrap() error { return l.error }

func local(err error) error {
	if err == nil {
		return nil
	}
	return localError{err}
}

// storeError 是推送途中的本地库错误，应中止整轮。
type storeError struct{ localError }

func dbErr(err error) error {
	if err == nil {
		return nil
	}
	return storeError{localError{err}}
}

func (s storeError) Unwrap() error { return s.localError }

func apiCode(err error) int {
	var a *vivo.APIError
	if errors.As(err, &a) {
		return a.Code
	}
	return 0
}

func isLocal(err error) bool {
	var l localError
	return errors.As(err, &l)
}

// isNetwork 判断是否连不上服务器。HTTP 5xx、响应格式不符等不算。
func isNetwork(err error) bool {
	var n net.Error
	return errors.As(err, &n) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)
}

// noteError 处理针对单条笔记的请求失败：登录失效、断网、取消返回 true，应中止本轮；
// 其余只跳过这条笔记，但一轮中不明原因的失败累计 3 次也中止，以免服务异常时逐条碰壁。
func (e *Engine) noteError(m map[string]retry, guid string, ver int64, err error) (fatal bool) {
	if apiCode(err) == vivo.CodeUnauthorized || isNetwork(err) || errors.Is(err, context.Canceled) {
		return true
	}
	e.noteFailed(m, guid, ver, err)
	if apiCode(err) == 0 && !isLocal(err) {
		e.odd++
	}
	return e.odd >= 3
}

func userText(err error) string {
	var a *vivo.APIError
	switch {
	case errors.As(err, &a) && a.Code == 23000:
		return "云空间不足"
	case errors.As(err, &a) && a.Code == vivo.CodeConflict:
		return "云端数据变化频繁，稍后自动重试"
	case errors.As(err, &a):
		return fmt.Sprintf("服务端错误 %d", a.Code)
	case isLocal(err):
		return err.Error()
	}
	if isNetwork(err) {
		return "网络连接失败，稍后自动重试"
	}
	return "云端服务暂时不可用，稍后自动重试"
}

// logText 去掉可能带凭证的网址和服务端返回的文字。
func logText(err error) string {
	var a *vivo.APIError
	var u *url.Error
	switch {
	case errors.As(err, &a):
		return fmt.Sprintf("%s: [%d]", a.Path, a.Code)
	case errors.As(err, &u):
		return "网络错误: " + u.Err.Error()
	}
	return err.Error()
}
