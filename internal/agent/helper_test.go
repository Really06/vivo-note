package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"vivonote/internal/bridge"
	"vivonote/internal/store"
	"vivonote/internal/vivo"
)

type J = map[string]any

var pipeSeq atomic.Int64

// body 含需要逐字节保留的内容：非标准写法、不认识的标签、颜色、图片。
const body = `<p  style='text-align:left;' >开头 <span vcolor="red">红字</span>&nbsp;尾</p >` + "\r\n" +
	`<vnote-image filename="IMG_1.png"></vnote-image><vnote-unknown a=1>x</vnote-unknown>` +
	`<vnote-todo><todo-item done="false">买牛奶</todo-item><todo-item done="true">交电费</todo-item></vnote-todo><p>正文甲</p>`

type env struct {
	*Agent
	t       *testing.T
	st      *store.Store
	dir     string
	shows   atomic.Int32
	changes atomic.Int32 // LocalChanged 次数
	window  atomic.Bool
	mu      sync.Mutex
	events  map[string]int
	onFlush func(id, guid string)
}

// newEnv 建好笔记本 a、a/b、c 和笔记 na、nb、nc、n0（未分类），均视为已与云端一致。
func newEnv(t *testing.T, level, scope string, notebooks ...string) *env {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	e := &env{t: t, st: st, dir: dir, events: map[string]int{}}
	e.books(vivo.NoteBook{GUID: "a", Name: "甲", ParentGUID: "-1"}, vivo.NoteBook{GUID: "b", Name: "乙", ParentGUID: "a"}, vivo.NoteBook{GUID: "c", Name: "丙", ParentGUID: "-1"})
	for g, b := range map[string]string{"na": "a", "nb": "b", "nc": "c", "n0": "0"} {
		e.remote(vivo.Note{GUID: g, Title: "题" + g, NoteBookGUID: b}, body)
	}
	e.start(Config{Enabled: true, Level: level, Scope: scope, Notebooks: notebooks})
	return e
}

func (e *env) start(c Config) {
	e.t.Helper()
	if err := c.validate(); err != nil {
		e.t.Fatal(err)
	}
	if err := saveConfig(e.dir, c); err != nil {
		e.t.Fatal(err)
	}
	e.Agent = New(Options{Store: e.st, DataDir: e.dir, Exe: `C:\程序 A&B\VivoNote.exe`, Version: "t",
		LocalChanged: func() { e.changes.Add(1) },
		ShowWindow:   func() { e.shows.Add(1) },
		WindowOpen:   e.window.Load,
		Emit: func(name string, data any) {
			e.mu.Lock()
			e.events[name]++
			e.mu.Unlock()
			if v, ok := data.(map[string]string); ok && name == "agent-flush" && e.onFlush != nil {
				go e.onFlush(v["id"], v["guid"])
			}
		}})
	e.opt.Pipe = fmt.Sprintf(`\\.\pipe\VivoNote-test-agent-%d-%d-%d`, os.Getpid(), time.Now().UnixNano(), pipeSeq.Add(1))
	e.Start()
	if s := e.Panel.GetStatus(); s.Running != c.Enabled || s.Error != "" {
		e.t.Fatal("启动状态", s)
	}
	a := e.Agent
	e.t.Cleanup(func() { a.Close(); e.st.Close() })
}

func (e *env) usn() int64 {
	u, _ := e.st.LastUSN()
	return u
}

func (e *env) books(l ...vivo.NoteBook) {
	e.t.Helper()
	for i := range l {
		l[i].USN, l[i].NameNew, l[i].Deleted = e.usn()+1, l[i].Name, 1
	}
	if _, err := e.st.ApplyChunk(e.usn(), e.usn()+1, &vivo.SyncChunk{NoteBooks: l}); err != nil {
		e.t.Fatal(err)
	}
}

// remote 模拟同步拉到一条笔记；content 为 "-" 时不下载正文。
func (e *env) remote(n vivo.Note, content string) {
	e.t.Helper()
	n.USN = e.usn() + 1
	if n.Type == 0 {
		n.Type = 1
	}
	n.Deleted, n.CreateTime, n.UpdateTime = 1, 1000, n.USN*1000
	if _, err := e.st.ApplyChunk(e.usn(), n.USN, &vivo.SyncChunk{Notes: []vivo.Note{n}}); err != nil {
		e.t.Fatal(err)
	}
	if content != "-" && n.EncryptType == 0 {
		if _, err := e.st.Resolve(store.ContentTask{GUID: n.GUID, USN: n.USN}, content); err != nil {
			e.t.Fatal(err)
		}
	}
}

func (e *env) note(guid string) *store.Note {
	e.t.Helper()
	n, err := e.st.Note(guid)
	if err != nil {
		e.t.Fatal(guid, err)
	}
	return n
}

func (e *env) rev(guid string) string {
	n := e.note(guid)
	return store.Revision(n.Title, n.Content)
}

// call 直接调用工具，返回解码后的结果和错误码。
func (e *env) call(tool string, args J) (J, string) {
	res, err := e.callCtx(context.Background(), "测试", tool, args)
	return res, errCode(err)
}

func errCode(e *bridge.Error) string {
	if e == nil {
		return ""
	}
	return e.Code
}

func (e *env) callCtx(ctx context.Context, client, tool string, args J) (J, *bridge.Error) {
	raw, _ := json.Marshal(args)
	v, err := e.handle(ctx, bridge.Call{Client: client, Tool: "vnote_" + tool, Args: raw, Progress: func(string) {}})
	if err != nil {
		return nil, err
	}
	b, _ := json.Marshal(v)
	out := J{}
	if e := json.Unmarshal(b, &out); e != nil {
		panic(e)
	}
	return out, nil
}

// must 要求调用成功。
func (e *env) must(tool string, args J) J {
	e.t.Helper()
	res, code := e.call(tool, args)
	if code != "" {
		e.t.Fatalf("%s %v: %s", tool, args, code)
	}
	return res
}

// want 要求返回指定错误码，且笔记库没有变化。
func (e *env) want(code, tool string, args J) {
	e.t.Helper()
	before := e.snapshot()
	if _, got := e.call(tool, args); got != code {
		e.t.Errorf("%s %v: 得到 %q，应为 %q", tool, args, got, code)
	}
	if e.snapshot() != before {
		e.t.Errorf("%s %v 失败了却改动了笔记", tool, args)
	}
}

func (e *env) snapshot() string {
	s := ""
	for _, scope := range []string{"all", "trash"} {
		l, err := e.st.List(store.Query{Scope: scope})
		if err != nil {
			e.t.Fatal(err)
		}
		for _, n := range l {
			full := e.note(n.GUID)
			s += fmt.Sprintf("%+v\n", *full)
		}
	}
	return s
}

func (e *env) set(level, scope string, notebooks ...string) {
	e.t.Helper()
	if _, err := e.Panel.SaveConfig(Config{true, level, scope, notebooks}); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) waitConfirms(n int) []Confirm {
	e.t.Helper()
	for range 500 {
		if l := e.Panel.PendingConfirms(); len(l) == n {
			return l
		}
		time.Sleep(5 * time.Millisecond)
	}
	e.t.Fatalf("确认框数量不是 %d: %+v", n, e.Panel.PendingConfirms())
	return nil
}

type reply struct {
	res J
	err *bridge.Error
}

// async 在后台调用，用于需要确认的操作。
func (e *env) async(ctx context.Context, client, tool string, args J) <-chan reply {
	ch := make(chan reply, 1)
	go func() {
		res, err := e.callCtx(ctx, client, tool, args)
		ch <- reply{res, err}
	}()
	return ch
}

// answered 发起需要确认的调用并答复，返回错误码。
func (e *env) answered(allow bool, tool string, args J) string {
	e.t.Helper()
	ch := e.async(context.Background(), "测试", tool, args)
	c := e.waitConfirms(1)[0]
	if err := e.Panel.AnswerConfirm(c.ID, allow); err != nil {
		e.t.Fatal(err)
	}
	r := <-ch
	return errCode(r.err)
}

// noAsk 要求不经确认直接成功。
func (e *env) noAsk(tool string, args J) J {
	e.t.Helper()
	ch := e.async(context.Background(), "测试", tool, args)
	select {
	case r := <-ch:
		if r.err != nil {
			e.t.Fatalf("%s %v: %v", tool, args, r.err)
		}
		return r.res
	case <-time.After(5 * time.Second):
		e.t.Fatalf("%s %v 不应等待确认", tool, args)
	}
	return nil
}
