package syncer

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf16"

	"vivonote/internal/store"
	"vivonote/internal/vivo"
)

// 笔记本的新建、改名、删除：界面同步等待，在同步协程中与各轮同步串行执行，先改云端再拉取到本地。

const (
	maxBookDepth = 3
	maxBookName  = 56 // 与官方一致，按 UTF-16 计
	bookColor    = "yellow"
)

// opError 是可以直接显示给用户的操作失败原因。
type opError string

func (o opError) Error() string { return string(o) }

const (
	errNotLoggedIn = opError("尚未登录，请先登录")
	errLoginLost   = opError("登录已失效，请重新登录")
	errStopped     = opError("程序正在退出，操作未完成")
	errBusy        = opError("正在同步，请稍后再试")
	errUnknown     = opError("网络中断，无法确认操作是否完成，请联网同步后查看")
	errNotApplied  = opError("网络或服务异常，操作未完成，请稍后再试")
	errNotPulled   = opError("已在云端完成，但本机尚未更新，稍后会自动同步")
	errNoBook      = opError("笔记本不存在或已被删除")
)

// op 是交给同步协程执行的界面操作。
type op struct {
	deadline time.Time
	fn       func(context.Context, vivo.API) error
	done     chan error
}

// do 让同步协程执行 fn 并等待结果，返回的错误可直接显示。
func (e *Engine) do(fn func(context.Context, vivo.API) error) error {
	e.mu.Lock()
	var err error
	switch {
	case e.state.NeedLogin:
		err = errLoginLost
	case e.api == nil:
		err = errNotLoggedIn
	case !e.started:
		err = errStopped
	}
	e.mu.Unlock()
	if err != nil {
		return err
	}
	select {
	case <-e.stop: // 已停止时不与下面的 e.ops 竞争
		return errStopped
	default:
	}
	o := &op{time.Now().Add(e.t.op), fn, make(chan error, 1)}
	select {
	case e.ops <- o: // 收下即开始执行，并保证给出结果
		return opText(<-o.done)
	case <-time.After(e.t.op):
		return errBusy
	case <-e.stop:
	case <-e.done:
	}
	return errStopped
}

func (e *Engine) runOp(parent context.Context, o *op) {
	ctx, cancel := context.WithDeadline(parent, o.deadline)
	defer cancel()
	s := e.begin(ctx)
	if s == nil {
		o.done <- errNotLoggedIn
		return
	}
	e.setSyncing()
	err := o.fn(s.ctx, s.api)
	e.end(parent, s, err, false)
	o.done <- err
}

func opText(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.As(err, new(opError)), isLocal(err):
		return err
	case errors.Is(err, context.DeadlineExceeded):
		return opError("操作超时，请稍后再试")
	case errors.Is(err, context.Canceled):
		return opError("操作已中断")
	case isNetwork(err):
		return opError("网络连接失败，请联网后再试")
	}
	switch apiCode(err) {
	case vivo.CodeUnauthorized:
		return errLoginLost
	case vivo.CodeConflict:
		return opError("云端数据变化频繁，请稍后再试")
	case vivo.CodeDuplicate:
		return opError("云端已有同名笔记本")
	case 0:
		return opError("云端服务暂时不可用，请稍后再试")
	}
	return opError(userText(err))
}

// bookTree 是当前全部笔记本。上级不存在的视为顶层，与官方一致。
type bookTree map[string]store.Notebook

func (t bookTree) parent(guid string) string {
	if p := t[guid].Parent; p != "" {
		if _, ok := t[p]; ok {
			return p
		}
	}
	return vivo.TopParent
}

// path 返回从顶层到 guid 的各级名称。
func (t bookTree) path(guid string) (names []string) {
	for seen := map[string]bool{}; guid != vivo.TopParent && !seen[guid]; guid = t.parent(guid) {
		seen[guid] = true
		names = append(names, t[guid].Name)
	}
	slices.Reverse(names)
	return
}

// subtree 返回 guid 及其全部子孙，上级在前。
func (t bookTree) subtree(guid string) []string {
	out := []string{guid}
	for i := 0; i < len(out); i++ {
		for g := range t {
			if t.parent(g) == out[i] && !slices.Contains(out, g) {
				out = append(out, g)
			}
		}
	}
	return out
}

// hasSibling 检查 parent 下除 self 外是否已有该名称。
func (t bookTree) hasSibling(parent, name, self string) bool {
	for g, b := range t {
		if g != self && t.parent(g) == parent && strings.TrimSpace(b.Name) == name {
			return true
		}
	}
	return false
}

// fullName 是服务端 name 字段的写法：顶层为本名，子级为“本名(祖先/…/本名)”。
func fullName(path []string) string {
	name := path[len(path)-1]
	if len(path) == 1 {
		return name
	}
	return name + "(" + strings.Join(path, "/") + ")"
}

func bookName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", opError("笔记本名称不能为空")
	}
	if len(utf16.Encode([]rune(name))) > maxBookName {
		return "", opError("笔记本名称不能超过 56 个字符")
	}
	return name, nil
}

func (e *Engine) pullBooks(ctx context.Context, api vivo.API) (bookTree, error) {
	if _, err := e.pullChunks(ctx, api); err != nil {
		return nil, err
	}
	books, _, _, _, err := e.st.Notebooks()
	if err != nil {
		return nil, local(err)
	}
	t := bookTree{}
	for _, b := range books {
		t[b.GUID] = b
	}
	return t, nil
}

// send 以 base 为基线发出一次写入。
type send func(ctx context.Context, base int64) error

// editBooks 完成一次笔记本修改，返回修改后的笔记本。plan 根据最新数据检查并给出请求，返回 nil 表示无需修改；
// applied 判断修改是否已生效。基线过期时重新拉取、重新计算；结果不明时不重发，拉取后按 applied 判断。
func (e *Engine) editBooks(ctx context.Context, api vivo.API, plan func(bookTree) (send, error), applied func(bookTree) bool) (bookTree, error) {
	for try := 1; ; try++ {
		t, err := e.pullBooks(ctx, api)
		if err != nil {
			return nil, err
		}
		write, err := plan(t)
		if err != nil || write == nil {
			return t, err
		}
		base, err := e.st.LastUSN()
		if err != nil {
			return nil, local(err)
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		wctx, cancel := context.WithTimeout(ctx, e.t.opWrite)
		err = write(wctx, base)
		cancel()
		switch code := apiCode(err); {
		case err == nil:
			t, err := e.pullBooks(ctx, api)
			if apiCode(err) == vivo.CodeUnauthorized {
				return nil, err
			}
			if err != nil || !applied(t) {
				return nil, errNotPulled
			}
			return t, nil
		case code == vivo.CodeConflict && try < maxConflicts:
		case code != 0: // 服务端明确拒绝
			return nil, err
		default:
			t, err := e.pullBooks(ctx, api)
			switch {
			case apiCode(err) == vivo.CodeUnauthorized:
				return nil, err
			case err != nil:
				return nil, errUnknown
			case !applied(t):
				return nil, errNotApplied
			}
			return t, nil
		}
	}
}

// CreateNotebook 新建笔记本，parent 为空表示顶层。
func (e *Engine) CreateNotebook(name, parent string) (*store.Notebook, error) {
	name, err := bookName(name)
	if err != nil {
		return nil, err
	}
	if parent == "" {
		parent = vivo.TopParent
	}
	guid := store.NewGUID()
	var out store.Notebook
	err = e.do(func(ctx context.Context, api vivo.API) error {
		t, err := e.editBooks(ctx, api, func(t bookTree) (send, error) {
			if _, ok := t[parent]; !ok && parent != vivo.TopParent {
				return nil, opError("上级笔记本不存在或已被删除")
			}
			path := append(t.path(parent), name)
			if len(path) > maxBookDepth {
				return nil, opError("笔记本最多 3 级")
			}
			if t.hasSibling(parent, name, "") {
				return nil, opError("同一级已有同名笔记本")
			}
			// 官方按 sort 从大到小排列，新建的排在同级最前
			sort := 0.0
			for g, b := range t {
				if t.parent(g) == parent {
					sort = max(sort, b.Sort)
				}
			}
			now := time.Now().UnixMilli()
			b := vivo.NoteBook{GUID: guid, Name: fullName(path), NameNew: name, IconColor: bookColor, ParentGUID: parent, Sort: sort + 1,
				CreateTime: now, UpdateTime: now}
			return func(ctx context.Context, base int64) error { return api.CreateNoteBook(ctx, base, b) }, nil
		}, func(t bookTree) bool { _, ok := t[guid]; return ok })
		out = t[guid]
		return err
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// RenameNotebook 改名，并一次提交全部子孙的完整名。
func (e *Engine) RenameNotebook(guid, name string) error {
	name, err := bookName(name)
	if err != nil {
		return err
	}
	return e.do(func(ctx context.Context, api vivo.API) error {
		_, err := e.editBooks(ctx, api, func(t bookTree) (send, error) {
			b, ok := t[guid]
			if !ok {
				return nil, errNoBook
			}
			if b.Name == name {
				return nil, nil
			}
			if t.hasSibling(t.parent(guid), name, guid) {
				return nil, opError("同一级已有同名笔记本")
			}
			b.Name = name
			t[guid] = b
			now := time.Now().UnixMilli()
			var books []vivo.NoteBook
			for _, g := range t.subtree(guid) {
				books = append(books, vivo.NoteBook{GUID: g, Name: fullName(t.path(g)), NameNew: t[g].Name, UpdateTime: now})
			}
			return func(ctx context.Context, base int64) error { return api.RenameNoteBooks(ctx, base, books) }, nil
		}, func(t bookTree) bool { return t[guid].Name == name })
		return err
	})
}

// DeleteNotebook 删除笔记本及其全部子孙，笔记移到上级（顶层则为未分类）。
// 本地尚未推送的“移动到这些笔记本”不先推送，而是在拉取到删除时改为移到上级（见 store.applyBooks）。
func (e *Engine) DeleteNotebook(guid string) error {
	var list []string
	return e.do(func(ctx context.Context, api vivo.API) error {
		_, err := e.editBooks(ctx, api, func(t bookTree) (send, error) {
			if _, ok := t[guid]; !ok {
				return nil, errNoBook
			}
			to := t.parent(guid)
			if to == vivo.TopParent {
				to = store.Unfiled
			}
			list = t.subtree(guid)
			return func(ctx context.Context, base int64) error { return api.DeleteNoteBooks(ctx, base, list, to) }, nil
		}, func(t bookTree) bool {
			return !slices.ContainsFunc(list, func(g string) bool { _, ok := t[g]; return ok })
		})
		return err
	})
}
