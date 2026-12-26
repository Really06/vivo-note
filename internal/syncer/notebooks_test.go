package syncer

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"vivonote/internal/store"
	"vivonote/internal/syncer/fakevivo"
	"vivonote/internal/vivo"
)

// serve 代替后台协程执行接下来的 n 个操作，不启动轮询。
func (v *env) serve(n int) {
	v.eng.started = true
	go func() {
		for range n {
			v.eng.runOp(context.Background(), <-v.eng.ops)
		}
	}()
}

func (v *env) create(name, parent string) *store.Notebook {
	v.t.Helper()
	v.serve(1)
	b, err := v.eng.CreateNotebook(name, parent)
	v.check(err)
	return b
}

func (v *env) books() map[string]store.Notebook {
	v.t.Helper()
	l, _, _, _, err := v.st.Notebooks()
	v.check(err)
	out := map[string]store.Notebook{}
	for _, b := range l {
		out[b.GUID] = b
	}
	return out
}

func (v *env) wantErr(err error, part string) {
	v.t.Helper()
	if err == nil || !strings.Contains(err.Error(), part) {
		v.t.Fatalf("错误 %v，应包含 %q", err, part)
	}
}

// tree 建立 甲900 / 乙901 / 丙902，以及另一个顶层 丁903。
func (v *env) tree() {
	v.srv.PutChildBook(g(900), "甲", "甲", "-1", 16.5)
	v.srv.PutChildBook(g(901), "乙", "乙(甲/乙)", g(900), 1)
	v.srv.PutChildBook(g(902), "丙", "丙(甲/乙/丙)", g(901), 1)
	v.srv.PutChildBook(g(903), "丁", "丁", "-1", 18.5)
}

func TestCreateNotebook(t *testing.T) {
	v := newEnv(t)
	v.tree() // 本地尚未拉取，操作应先拉取
	b := v.create("  新本 ", "")
	r, ok := v.srv.Book(b.GUID)
	if !ok || r.Name != "新本" || r.NameNew != "新本" || r.ParentGUID != "-1" || r.Sort != 19.5 || r.IconColor != "yellow" || r.CreateTime == 0 || r.UpdateTime == 0 {
		t.Errorf("服务端 %+v %v", r, ok)
	}
	if b.Name != "新本" || b.Sort != 19.5 || b.Parent != "-1" || v.books()[b.GUID] != *b || v.books()[g(900)].Sort != 16.5 {
		t.Errorf("本地 %+v", b)
	}
	c := v.create("子", g(901))
	if r, _ := v.srv.Book(c.GUID); r.Name != "子(甲/乙/子)" || r.NameNew != "子" || r.ParentGUID != g(901) || r.Sort != 2 {
		t.Errorf("%+v", r)
	}
	v.create("乙", "") // 不同级可以重名
	v.create(strings.Repeat("长", 56), "")

	before := v.srv.CallCount("bookCreate")
	for _, x := range []struct{ name, parent, want string }{
		{"  ", "", "不能为空"}, {strings.Repeat("长", 57), "", "56"}, {"深", g(902), "3 级"},
		{"甲", "", "同名"}, {" 丙", g(901), "同名"}, {"x", g(999), "上级笔记本不存在"},
	} {
		v.serve(1)
		_, err := v.eng.CreateNotebook(x.name, x.parent)
		v.wantErr(err, x.want)
		if x.want == "不能为空" || x.want == "56" { // 不需要同步协程，放走等待者
			v.check(v.eng.do(func(context.Context, vivo.API) error { return nil }))
		}
	}
	if v.srv.CallCount("bookCreate") != before {
		t.Error("不合规则时不应发出请求")
	}
	if s := v.eng.State(); s.Error != "" || !s.Online || s.Syncing {
		t.Errorf("操作的错误不应影响同步状态 %+v", s)
	}
	v.sync()
	v.settled()
}

func TestRenameNotebook(t *testing.T) {
	v := newEnv(t)
	v.tree()
	v.serve(3)
	v.check(v.eng.RenameNotebook(g(900), " 新甲"))
	for i, want := range map[int]string{900: "新甲", 901: "乙(新甲/乙)", 902: "丙(新甲/乙/丙)", 903: "丁"} {
		if b, _ := v.srv.Book(g(i)); b.Name != want {
			t.Errorf("完整名 %q，应为 %q", b.Name, want)
		}
	}
	if b := v.books(); b[g(900)].Name != "新甲" || b[g(902)].Name != "丙" || b[g(900)].Sort != 16.5 {
		t.Errorf("%+v", b)
	}
	if n := v.srv.CallCount("bookRename"); n != 1 {
		t.Errorf("应一次提交，实际 %d", n)
	}
	v.wantErr(v.eng.RenameNotebook(g(903), "新甲"), "同名")
	v.wantErr(v.eng.RenameNotebook(g(999), "x"), "不存在")
	v.sync()
	v.settled()
}

func TestDeleteNotebook(t *testing.T) {
	v := newEnv(t)
	v.tree()
	put := func(i int, book string, deleted int) {
		v.srv.Put(g(i), fmt.Sprint(i), "<p>x</p>")
		v.srv.Edit(g(i), func(n *vivo.Note, _ *string) { n.NoteBookGUID, n.Deleted = book, deleted })
	}
	put(1, g(901), 1)
	put(2, g(902), 1)
	put(3, g(902), 0) // 回收站
	put(4, "0", 1)
	put(5, g(903), 1)
	v.sync()
	v.save(g(1), nil, p("<p>电脑</p>"))
	v.check(v.st.Move(g(4), g(902))) // 尚未推送的移动
	v.check(v.st.Move(g(2), g(903))) // 移出
	fresh, err := v.st.Create(g(901))
	v.check(err)
	v.save(fresh.GUID, p("新"), nil)

	v.serve(1)
	v.check(v.eng.DeleteNotebook(g(901)))
	if b := v.books(); len(b) != 2 {
		t.Errorf("子孙应一并删除 %+v", b)
	}
	for guid, want := range map[string]string{g(1): g(900), g(2): g(903), g(3): g(900), g(4): g(900), g(5): g(903), fresh.GUID: g(900)} {
		if n := v.note(guid); n.Book != want {
			t.Errorf("笔记 %s 在 %s，应在 %s", n.Title, n.Book, want)
		}
	}
	v.sync()
	for guid, want := range map[string]string{g(1): g(900), g(2): g(903), g(3): g(900), g(4): g(900), fresh.GUID: g(900)} {
		if n, _, ok := v.srv.Get(guid); !ok || n.NoteBookGUID != want {
			t.Errorf("服务端笔记 %q 在 %s，应在 %s", n.Title, n.NoteBookGUID, want)
		}
	}
	v.remote(g(1), "1", "<p>电脑</p>")
	v.noCopy()
	v.settled()

	// 顶层 → 未分类；回收站里的笔记随后可恢复
	v.serve(2)
	v.check(v.eng.DeleteNotebook(g(900)))
	if n := v.note(g(1)); n.Book != store.Unfiled {
		t.Errorf("应为未分类: %s", n.Book)
	}
	v.wantErr(v.eng.DeleteNotebook(g(900)), "不存在")
	v.check(v.st.Restore(g(3)))
	v.sync()
	if n, _, _ := v.srv.Get(g(3)); n.Deleted != 1 || n.NoteBookGUID != "0" || v.note(g(3)).Book != "0" {
		t.Errorf("恢复 %+v", n)
	}
	v.settled()
}

// 手机删除笔记本时，本地未推送的移动同样落到上级。
func TestRemoteDeleteNotebook(t *testing.T) {
	v := newEnv(t)
	v.tree()
	v.srv.Put(g(1), "", "<p>x</p>")
	v.sync()
	v.check(v.st.Move(g(1), g(902)))
	usn, _ := v.srv.UpdateCount(context.Background())
	v.check(v.srv.DeleteNoteBooks(context.Background(), usn, []string{g(902), g(901)}, g(900)))
	v.sync()
	if n, _, _ := v.srv.Get(g(1)); n.NoteBookGUID != g(900) || v.note(g(1)).Book != g(900) {
		t.Errorf("%+v", n)
	}
	v.settled()
}

// 基线过期：重新拉取并重算。手机恰好在此时新建了子笔记本，也要一起改名、删除。
func TestNotebookConflictRetry(t *testing.T) {
	v := newEnv(t)
	v.tree()
	left, next := 1, 910
	v.srv.Hook = func(op, _ string) error {
		if strings.HasPrefix(op, "book") && op != "books" && left > 0 {
			left--
			next++
			v.srv.PutChildBook(g(next), fmt.Sprint("手机", next), "旧", g(900), 5)
		}
		return nil
	}
	v.serve(4)
	v.check(v.eng.RenameNotebook(g(900), "新甲"))
	if b, _ := v.srv.Book(g(911)); b.Name != "手机911(新甲/手机911)" {
		t.Errorf("漏改 %+v", b)
	}
	left = 2
	v.check(v.eng.DeleteNotebook(g(900)))
	if n := len(v.books()); n != 1 {
		t.Errorf("剩余 %d 个", n)
	}
	left = 1 << 30
	next = 950
	v.srv.PutChildBook(g(900), "甲", "甲", "-1", 1)
	before := v.srv.CallCount("bookCreate")
	_, err := v.eng.CreateNotebook("新", "")
	v.wantErr(err, "变化频繁")
	if d := v.srv.CallCount("bookCreate") - before; d != 3 {
		t.Errorf("尝试 %d 次", d)
	}
	// 重试期间出现同名：不再创建
	left = 1
	next = 960
	v.srv.PutChildBook(g(961), "占位", "占位", "-1", 1)
	v.srv.Hook = func(op, _ string) error {
		if op == "bookCreate" && left > 0 {
			left--
			v.srv.PutBook(g(970), "同名")
		}
		return nil
	}
	_, err = v.eng.CreateNotebook("同名", "")
	v.wantErr(err, "同名")
}

func TestNotebookUnknownResult(t *testing.T) {
	v := newEnv(t)
	v.tree()
	// 已写入但响应丢失：核对后视为成功，不重发
	v.srv.After = func(string, string) error { return fakevivo.NetErr }
	v.serve(3)
	b, err := v.eng.CreateNotebook("新", "")
	v.check(err)
	if _, ok := v.srv.Book(b.GUID); !ok || v.srv.CallCount("bookCreate") != 1 {
		t.Error("不应重发")
	}
	v.check(v.eng.RenameNotebook(b.GUID, "新2"))
	v.check(v.eng.DeleteNotebook(b.GUID))
	v.srv.After = nil

	// 没有写入：报错，不重发
	v.srv.Hook = func(op, _ string) error {
		if op == "bookCreate" {
			return errors.New("HTTP 502")
		}
		return nil
	}
	before := v.srv.CallCount("bookCreate")
	v.serve(2)
	_, err = v.eng.CreateNotebook("没写入", "")
	v.wantErr(err, "未完成")
	if v.srv.CallCount("bookCreate")-before != 1 {
		t.Error("不应重发")
	}

	// 写入后彻底断网：说明结果不明；联网后同步到本地
	down := false
	v.srv.Hook = func(string, string) error {
		if down {
			return fakevivo.NetErr
		}
		return nil
	}
	v.srv.After = func(string, string) error { down = true; return fakevivo.NetErr }
	_, err = v.eng.CreateNotebook("断网", "")
	v.wantErr(err, "无法确认")
	down, v.srv.After = false, nil
	v.sync()
	if len(v.books()) != 5 {
		t.Error("联网后应同步到本地")
	}
	v.settled()
}

func TestNotebookUnavailable(t *testing.T) {
	v := newEnv(t)
	v.tree()
	v.wantErr(v.eng.RenameNotebook(g(900), "x"), "退出") // 引擎未运行
	v.srv.Hook = func(string, string) error { return fakevivo.NetErr }
	v.serve(3)
	v.wantErr(v.eng.RenameNotebook(g(900), "x"), "网络连接失败")
	if v.eng.State().Online {
		t.Error("应为离线")
	}
	v.srv.Hook = func(op, _ string) error { return &vivo.APIError{Path: "fake", Code: 20000, Msg: "SECRET"} }
	if err := v.eng.RenameNotebook(g(900), "x"); err == nil || strings.Contains(err.Error(), "SECRET") {
		t.Error("不应带服务端文字", err)
	}
	v.srv.Hook = func(op, _ string) error {
		if op == "bookRename" {
			return fakevivo.Unauthorized()
		}
		return nil
	}
	v.wantErr(v.eng.RenameNotebook(g(900), "x"), "重新登录")
	if s := v.eng.State(); !s.NeedLogin || s.LoggedIn {
		t.Errorf("%+v", s)
	}
	v.wantErr(v.eng.DeleteNotebook(g(900)), "重新登录")
	v.eng.SetClient(nil)
	v.wantErr(v.eng.DeleteNotebook(g(900)), "尚未登录")
}

// 使用真正的后台协程：操作等当前一轮结束才执行；等不到则超时且之后不再执行；停止后立即报错。
func TestNotebookSerialized(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	srv := fakevivo.New()
	srv.Put(g(1), "", "<p>一</p>")
	block := make(chan struct{})
	entered := make(chan struct{}, 9)
	var busy atomic.Bool
	srv.Hook = func(op, _ string) error {
		switch op {
		case "content":
			busy.Store(true)
			entered <- struct{}{}
			<-block
			busy.Store(false)
		case "bookCreate":
			if busy.Load() {
				t.Error("与同步并发")
			}
		}
		return nil
	}
	e := New(st)
	fast(e)
	e.t.op, e.t.opWrite = 50*time.Millisecond, 50*time.Millisecond
	e.SetWindowOpen(true)
	e.SetClient(srv)
	e.Start(context.Background())
	<-entered
	if _, err := e.CreateNotebook("超时", ""); err == nil || !strings.Contains(err.Error(), "正在同步") {
		t.Error(err)
	}
	e.t.op, e.t.opWrite = 5*time.Second, 5*time.Second
	res := make(chan error, 5)
	for i := range 5 {
		go func() { _, err := e.CreateNotebook(fmt.Sprint("本", i), ""); res <- err }()
	}
	time.Sleep(20 * time.Millisecond)
	if srv.CallCount("bookCreate") != 0 {
		t.Error("同步未结束时不应执行")
	}
	close(block)
	for range 5 {
		if err := <-res; err != nil {
			t.Error(err)
		}
	}
	if books, _, _, _, _ := st.Notebooks(); len(books) != 5 {
		t.Errorf("%+v", books)
	}
	// 操作进行中退出登录：中断并报错
	hold := make(chan struct{})
	srv.Hook = func(op, _ string) error {
		if op == "bookCreate" {
			e.SetClient(nil)
			close(hold)
		}
		return nil
	}
	if _, err := e.CreateNotebook("退出", ""); err == nil {
		t.Error("应报错")
	}
	<-hold
	srv.Hook = nil
	e.SetClient(srv)
	e.Stop()
	if err := e.DeleteNotebook(g(1)); err == nil || !strings.Contains(err.Error(), "退出") {
		t.Error(err)
	}
}

// 首次同步前就在回收站的笔记：分页补拉一次，正文照常下载，可恢复；已永久删除的不复活。
func TestTrashBackfill(t *testing.T) {
	v := newEnv(t)
	v.srv.ChunkSize = 3
	for i := 1; i <= 10; i++ {
		v.srv.Put(g(i), fmt.Sprint("题", i), fmt.Sprintf("<p>%d</p>", i))
	}
	for i := 1; i <= 8; i++ {
		v.srv.Edit(g(i), func(n *vivo.Note, _ *string) { n.Deleted = 0 })
	}
	v.srv.Edit(g(8), func(n *vivo.Note, _ *string) { n.Deleted = -1 })
	v.sync()
	trash := func() int {
		_, _, _, n, err := v.st.Notebooks()
		v.check(err)
		return n
	}
	if trash() != 7 || v.srv.CallCount("trash") != 4 {
		t.Errorf("回收站 %d 条，请求 %d 次", trash(), v.srv.CallCount("trash"))
	}
	if n := v.note(g(1)); n.Content != "<p>1</p>" || !n.Ready || n.Deleted != 0 || n.Dirty != 0 {
		t.Errorf("%+v", n)
	}
	v.settled()
	if v.srv.CallCount("trash") != 4 {
		t.Error("不应重复补拉")
	}
	v.check(v.st.Restore(g(1)))
	v.srv.Edit(g(2), func(n *vivo.Note, _ *string) { n.Deleted = 1 })  // 手机恢复
	v.srv.Edit(g(3), func(n *vivo.Note, _ *string) { n.Deleted = -1 }) // 到期清除
	v.sync()
	if n, _, _ := v.srv.Get(g(1)); n.Deleted != 1 || v.note(g(1)).Deleted != 1 || v.note(g(2)).Deleted != 1 {
		t.Error("应已恢复")
	}
	l, err := v.st.List(store.Query{Scope: "trash"})
	v.check(err)
	if trash() != 4 || len(l) != 4 || slices.ContainsFunc(l, func(n *store.Note) bool { return n.GUID == g(3) }) {
		t.Errorf("永久删除后不应再显示，回收站 %d 条", trash())
	}
	v.settled()

	// 即使再次补拉，本地已有的行（正常、有改动、已永久删除）也不受影响
	v.save(g(9), nil, p("<p>改</p>"))
	stale, err := v.st.AddTrash([]vivo.Note{{GUID: g(3), USN: 99, Title: "旧"}, {GUID: g(9), USN: 99}, {GUID: g(50), USN: 99, Deleted: -1}, {GUID: g(51), USN: 99, Deleted: 1}})
	if err != nil || len(stale.Notes) != 0 || trash() != 4 || v.note(g(9)).Content != "<p>改</p>" {
		t.Error("已有笔记被改动", stale, err)
	}
}

// 取列表与下次拉取之间云端又有变化。
func TestTrashBackfillRace(t *testing.T) {
	v := newEnv(t)
	for i := 1; i <= 3; i++ {
		v.srv.Put(g(i), "", "<p>x</p>")
		v.srv.Edit(g(i), func(n *vivo.Note, _ *string) { n.Deleted = 0 })
	}
	done := false
	v.srv.Hook = func(op, _ string) error {
		if op == "content" && !done { // 列表已入库，正文尚未取
			done = true
			v.srv.Edit(g(1), func(n *vivo.Note, _ *string) { n.Deleted = -1 })
			v.srv.Edit(g(2), func(n *vivo.Note, _ *string) { n.Deleted = 1 })
		}
		return nil
	}
	v.eng.t.noteRetryMin = 0
	v.srv.ChunkSize = 1
	v.sync()
	v.srv.Hook = nil
	v.sync()
	if v.note(g(1)).Deleted != -1 || v.note(g(2)).Deleted != 1 || v.note(g(3)).Deleted != 0 {
		t.Error("补拉覆盖了之后的变更")
	}
	v.settled()
}

// 旧版本升级：已有数据的库首轮补拉一次并修正 sort；接口异常不影响正常同步，断网后重试。
func TestUpgradeBackfill(t *testing.T) {
	v := newEnv(t)
	v.srv.Put(g(1), "旧", "<p>x</p>")
	v.srv.Edit(g(1), func(n *vivo.Note, _ *string) { n.Deleted = 0 })
	v.srv.PutChildBook(g(900), "甲", "甲", "-1", 16.5)
	v.srv.Hook = func(op, _ string) error {
		if op == "books" {
			return &vivo.APIError{Path: "fake", Code: 20000}
		}
		return nil
	}
	v.sync() // 相当于旧版本：没有补拉
	if _, err := v.st.Note(g(1)); err != store.ErrNotFound {
		t.Fatal(err)
	}
	usn, _ := v.srv.UpdateCount(context.Background())
	_, err := v.st.FixSorts([]vivo.NoteBook{{GUID: g(900), USN: usn, Sort: 16}}) // 旧版本截掉了小数
	v.check(err)
	v.eng = New(v.st) // 重启
	v.eng.t.noteRetryMin = 0
	v.eng.SetClient(v.srv)
	v.srv.Hook = func(op, _ string) error {
		if op == "trash" {
			return fakevivo.NetErr
		}
		return nil
	}
	v.eng.run(context.Background())
	if v.eng.State().Online {
		t.Error("应为离线")
	}
	v.srv.Hook = nil
	v.sync()
	if v.note(g(1)).Content != "<p>x</p>" || v.books()[g(900)].Sort != 16.5 {
		t.Errorf("未补全 %+v", v.books())
	}
	n := v.srv.CallCount("trash") + v.srv.CallCount("books")
	v.sync()
	if v.srv.CallCount("trash")+v.srv.CallCount("books") != n {
		t.Error("不应重复补拉")
	}
}
