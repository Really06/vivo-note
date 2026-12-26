package agent

import (
	"context"
	"slices"
	"strings"
	"time"

	"vivonote/internal/bridge"
	"vivonote/internal/store"
)

// kind 是工具的操作类别；edit、move、trash 三类在“基础操作”下需要逐条笔记确认。
type kind string

const (
	kindRead  kind = "read"
	kindAdd   kind = "add"
	kindEdit  kind = "edit"
	kindMove  kind = "move"
	kindTrash kind = "trash"
)

type grantKey struct {
	guid string
	kind kind
}

// Detail 是确认框里的一处改动。
type Detail struct {
	Label  string `json:"label"`
	Before string `json:"before"`
	After  string `json:"after"`
}

// Confirm 是一个等待用户答复的确认框。
type Confirm struct {
	ID       string   `json:"id"`
	Client   string   `json:"client"`
	Action   string   `json:"action"`
	NoteGUID string   `json:"noteGuid"`
	Title    string   `json:"title"`
	Detail   []Detail `json:"detail"`
	Deadline int64    `json:"deadline"`
}

type outcome int

const (
	outcomeDenied outcome = iota
	outcomeAllowed
	outcomeTimeout
	outcomeChanged // 权限已变，由写入前的再次判定给出结果
)

// confirm 合并了同一笔记同一类操作的全部并发请求，全部请求方都离开后撤销。
type confirm struct {
	key      grantKey
	id       string
	title    string
	deadline time.Time
	timer    *time.Timer
	waiters  []*waiter
	done     chan struct{}
	outcome  outcome // done 关闭后可读
}

type waiter struct {
	client string
	detail []Detail
}

// authorize 按当前配置判定一次操作。ask 表示还需要用户确认。guid 为空表示新建或尚未确定笔记。
func (a *Agent) authorize(k kind, guid string) (ask bool, e *bridge.Error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	switch {
	case !a.cfg.Enabled || !a.started:
		return false, ErrDisabled()
	case k == kindRead:
		return false, nil
	case a.cfg.Level == levelRead:
		return false, fail(bridge.CodeReadOnly, "当前权限是“只读”，不能修改笔记，未执行。如确有需要，请让用户在「设置 → MCP」中提高权限等级。")
	case a.cfg.Level == levelFull || k == kindAdd || guid == "":
		return false, nil
	}
	return !a.created[guid] && !a.grants[grantKey{guid, k}], nil
}

func (a *Agent) filter() *store.BookFilter {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg.filter()
}

func (a *Agent) currentEpoch() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.epoch
}

// markCreated 记下外部程序新建的笔记；epoch 是调用开始时的值，期间授权已失效则不记。
func (a *Agent) markCreated(guid string, epoch int) {
	a.mu.Lock()
	ok := a.epoch == epoch && a.cfg.Level == levelBasic
	if ok {
		a.created[guid] = true
	}
	a.mu.Unlock()
	if ok {
		a.emitStatus()
	}
}

func (a *Agent) clearGrantsLocked() {
	a.epoch++
	clear(a.grants)
	clear(a.created)
}

// resetGrants 清除授权并收起全部确认框，用于切换权限、关闭总开关和退出。
func (a *Agent) resetGrants() {
	a.mu.Lock()
	a.clearGrantsLocked()
	any := len(a.confirms) > 0
	for len(a.confirms) > 0 {
		a.closeLocked(0, outcomeChanged)
	}
	a.mu.Unlock()
	if any {
		a.opt.Emit("agent-confirm", nil)
	}
}

// closeLocked 结束第 i 个确认框。调用方须持有 mu，并在释放后发 agent-confirm。
func (a *Agent) closeLocked(i int, o outcome) {
	c := a.confirms[i]
	a.confirms = slices.Delete(a.confirms, i, i+1)
	c.timer.Stop()
	c.outcome = o
	if o == outcomeAllowed {
		a.grants[c.key] = true
	}
	close(c.done)
}

// resolve 结束一个确认框；已经结束的返回 false。
func (a *Agent) resolve(id string, o outcome) bool {
	a.mu.Lock()
	i := slices.IndexFunc(a.confirms, func(c *confirm) bool { return c.id == id })
	if i >= 0 {
		a.closeLocked(i, o)
	}
	a.mu.Unlock()
	if i < 0 {
		return false
	}
	a.opt.Emit("agent-confirm", nil)
	if o == outcomeAllowed {
		a.emitStatus()
	}
	return true
}

// ask 等待用户确认。返回 nil 表示可以继续，但写入前仍须重新判定权限。
func (a *Agent) ask(ctx context.Context, key grantKey, client, title string, detail []Detail, progress func(string)) *bridge.Error {
	w := &waiter{client, detail}
	a.mu.Lock()
	if a.grants[key] || a.created[key.guid] || a.cfg.Level != levelBasic || !a.cfg.Enabled || !a.started {
		a.mu.Unlock()
		return nil // 判定之后情况又变了，交给写入前的再次判定
	}
	i := slices.IndexFunc(a.confirms, func(c *confirm) bool { return c.key == key })
	isNew := i < 0
	var c *confirm
	if isNew {
		c = &confirm{key: key, id: store.NewGUID(), title: title, deadline: time.Now().Add(a.confirmTimeout), done: make(chan struct{})}
		id := c.id
		c.timer = time.AfterFunc(a.confirmTimeout, func() { a.resolve(id, outcomeTimeout) })
		a.confirms = append(a.confirms, c)
	} else {
		c = a.confirms[i]
	}
	c.waiters = append(c.waiters, w)
	a.mu.Unlock()
	a.opt.Emit("agent-confirm", nil)
	if isNew {
		go a.opt.ShowWindow()
	}

	const waiting = "正在等待用户在原子笔记窗口中确认，请勿重复提交"
	progress(waiting)
	tick := time.NewTicker(a.progressEvery)
	defer tick.Stop()
	for {
		select {
		case <-tick.C:
			progress(waiting)
			continue
		case <-c.done:
		case <-ctx.Done():
			a.leave(c, w)
			return cancelled()
		}
		switch c.outcome {
		case outcomeDenied:
			return fail(bridge.CodeDenied, "用户拒绝了这次操作，未执行。请不要重复提交，先询问用户的想法。")
		case outcomeTimeout:
			e := fail(bridge.CodeConfirmTimeout, "用户没有在限定时间内确认，未执行。请先告诉用户需要在原子笔记窗口中点“允许”，再重试。")
			e.Retryable = true
			return e
		}
		return nil
	}
}

// leave 在请求方取消后移除它；没有其他请求方时撤销确认框。
func (a *Agent) leave(c *confirm, w *waiter) {
	a.mu.Lock()
	c.waiters = slices.DeleteFunc(c.waiters, func(x *waiter) bool { return x == w })
	if i := slices.Index(a.confirms, c); i >= 0 && len(c.waiters) == 0 {
		a.closeLocked(i, outcomeChanged)
	}
	a.mu.Unlock()
	a.opt.Emit("agent-confirm", nil)
}

func (a *Agent) pendingConfirms() []Confirm {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := []Confirm{}
	for _, c := range a.confirms {
		v := Confirm{ID: c.id, Action: string(c.key.kind), NoteGUID: c.key.guid, Title: c.title, Detail: []Detail{}, Deadline: c.deadline.UnixMilli()}
		var names []string
		for _, w := range c.waiters {
			if !slices.Contains(names, w.client) {
				names = append(names, w.client)
			}
			v.Detail = append(v.Detail, w.detail...)
		}
		v.Client = strings.Join(names, "、")
		out = append(out, v)
	}
	return out
}
