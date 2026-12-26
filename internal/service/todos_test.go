package service

import (
	"fmt"
	"strings"
	"sync"
	"testing"

	"vivonote/internal/store"
	"vivonote/internal/syncer"
	"vivonote/internal/syncer/fakevivo"
	"vivonote/internal/vivo"
)

const (
	n2 = "00000000000000000000000000000002"
	n3 = "00000000000000000000000000000003"
	b1 = "000000000000000000000000000000b1"
	b2 = "000000000000000000000000000000b2"
)

func todoHTML(items ...string) string {
	var sb strings.Builder
	for _, s := range items {
		text, done := strings.CutPrefix(s, "x ")
		fmt.Fprintf(&sb, `<todo-item style="text-align: left;" done="%v">%s</todo-item>`, done, text)
	}
	return "<vnote-todo>" + sb.String() + "</vnote-todo>"
}

// show 把结果写成“标题[未完成/完成]: 0甲 1x乙”便于比较。
func show(t *testing.T, s *Service, q TodoQuery) string {
	t.Helper()
	l, err := s.ListTodos(q)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, g := range l {
		line := fmt.Sprintf("%s[%d/%d]:", g.Note.Title, g.Open, g.Done)
		for _, it := range g.Items {
			mark := ""
			if it.Done {
				mark = "x"
			}
			line += fmt.Sprintf(" %d%s%s", it.Index, mark, it.Text)
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

func TestListTodos(t *testing.T) {
	srv := fakevivo.New()
	srv.PutChildBook(b1, "生活", "生活", "-1", 1)
	srv.PutChildBook(b2, "菜谱", "生活-菜谱", b1, 1)
	srv.Put(n1, "甲", "<p>x</p>"+todoHTML("Milk", "x 蛋", "", "面包"))
	srv.Put(n2, "乙 milk", todoHTML("一", "x 二"))
	srv.Edit(n2, func(n *vivo.Note, _ *string) { n.NoteBookGUID = b2 })
	srv.Put(n3, "丙", todoHTML("x 全部完成"))
	srv.Edit(n3, func(n *vivo.Note, _ *string) { n.StickTop = 1 })
	hidden := func(i int, fn func(n *vivo.Note)) {
		g := fmt.Sprintf("%032d", 10+i)
		srv.Put(g, "不显示", todoHTML("不显示"))
		srv.Edit(g, func(n *vivo.Note, _ *string) { fn(n) })
	}
	hidden(0, func(n *vivo.Note) { n.Deleted = vivo.DeletedTrash })
	hidden(1, func(n *vivo.Note) { n.EncryptType = 1 })
	hand := fmt.Sprintf("%032d", 20)
	srv.Put(hand, "手写", todoHTML("只读项"))
	srv.Edit(hand, func(n *vivo.Note, _ *string) { n.Type = 100 })
	s, _ := setup(t, srv)

	for _, c := range []struct {
		q    TodoQuery
		want string
	}{
		{TodoQuery{Filter: "open"}, "手写[1/0]: 0只读项\n乙 milk[1/1]: 0一\n甲[2/1]: 0Milk 3面包"},
		{TodoQuery{Filter: "done"}, "丙[0/1]: 0x全部完成\n乙 milk[1/1]: 1x二\n甲[2/1]: 1x蛋"},
		{TodoQuery{Filter: "all", NotebookGUID: "0", Query: "面"}, "甲[2/1]: 3面包"},
		{TodoQuery{Filter: "open", Query: " MILK "}, "乙 milk[1/1]: 0一\n甲[2/1]: 0Milk"},
		{TodoQuery{Filter: "all", NotebookGUID: b2}, "乙 milk[1/1]: 0一 1x二"},
		{TodoQuery{Filter: "all", NotebookGUID: b1}, ""},
	} {
		if got := show(t, s, c.q); got != c.want {
			t.Errorf("%+v:\n%s\n应为\n%s", c.q, got, c.want)
		}
	}
	if _, err := s.ListTodos(TodoQuery{}); err == nil {
		t.Error("应拒绝未知的筛选")
	}
	l, _ := s.ListTodos(TodoQuery{Filter: "open"})
	if l[0].Editable || !l[1].Editable || l[1].Notebook != "生活 / 菜谱" || l[2].Notebook != "未分类" {
		t.Errorf("%+v", l)
	}
	if nb, err := s.ListNotebooks(); err != nil || nb.Todos != 4 {
		t.Errorf("%+v %v", nb, err)
	}
	if err := s.SetTodoDone(hand, 0, "只读项", true); err != store.ErrReadOnly {
		t.Error(err)
	}
	if err := s.SetTodoDone(fmt.Sprintf("%032d", 10), 0, "不显示", true); err != store.ErrNotFound {
		t.Error("回收站里的不能改:", err)
	}
}

// 没有标题的笔记按首行匹配；首行就是待办时不因此带出整条笔记。
func TestTodoTitleFallback(t *testing.T) {
	srv := fakevivo.New()
	s, _ := setup(t, srv)
	for _, html := range []string{"<p>采购</p>" + todoHTML("米", "油"), todoHTML("采购票", "其它")} {
		n, err := s.CreateNote("")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.SaveNote(SaveRequest{GUID: n.GUID, Content: p(html)}); err != nil {
			t.Fatal(err)
		}
	}
	got := strings.Split(show(t, s, TodoQuery{Filter: "all", Query: "采购"}), "\n")
	if len(got) != 2 || !strings.Contains(strings.Join(got, "|"), "0米 1油") || strings.Contains(strings.Join(got, "|"), "其它") {
		t.Errorf("%q", got)
	}
}

func TestSetTodoDone(t *testing.T) {
	srv := fakevivo.New()
	html := "<p>前</p>" + todoHTML("甲", "x 乙", "甲") + "<vnote-xyz a='1'>后</vnote-xyz>"
	srv.Put(n1, "题", html)
	s, wait := setup(t, srv)
	var mu sync.Mutex
	var events []string
	s.hooks.Emit = func(name string, data any) {
		mu.Lock()
		defer mu.Unlock()
		if c, ok := data.(NotesChanged); ok {
			events = append(events, c.GUIDs...)
		}
	}
	before, _ := s.st.Note(n1)
	for _, c := range []struct {
		index int
		text  string
	}{{0, "乙"}, {-1, "甲"}, {3, "甲"}} {
		if err := s.SetTodoDone(n1, c.index, c.text, true); err != errTodoChanged {
			t.Errorf("%+v: %v", c, err)
		}
	}
	if err := s.SetTodoDone(n1, 1, "乙", true); err != nil {
		t.Error(err)
	}
	if n, _ := s.st.Note(n1); n.Content != html || n.Rev != before.Rev || n.Pending() || len(events) != 0 {
		t.Error("核对失败或状态未变时不应写入")
	}
	if err := s.SetTodoDone(n1, 2, "甲", true); err != nil {
		t.Fatal(err)
	}
	want := "<p>前</p>" + todoHTML("甲", "x 乙", "x 甲") + "<vnote-xyz a='1'>后</vnote-xyz>"
	n, _ := s.st.Note(n1)
	if n.Content != want || !n.Pending() || n.UpdateTime <= before.UpdateTime || len(events) != 1 || events[0] != n1 {
		t.Errorf("%q %v", n.Content, events)
	}
	s.SyncNow()
	wait("推送", func() bool { _, c, _ := srv.Get(n1); return c == want })
}

func TestAddTodo(t *testing.T) {
	srv := fakevivo.New()
	srv.Put(n1, "", "<p>文字</p>")
	s, _ := setup(t, srv)
	for _, bad := range []string{"", " \u00a0", "\x01", strings.Repeat("长", 1001)} {
		if err := s.AddTodo(n1, bad); err == nil {
			t.Errorf("应拒绝 %q", bad[:min(len(bad), 5)])
		}
	}
	for _, text := range []string{"a <b> & c", "第二\n行"} {
		if err := s.AddTodo(n1, text); err != nil {
			t.Fatal(err)
		}
	}
	if got := show(t, s, TodoQuery{Filter: "open"}); got != "[2/0]: 0a <b> & c 1第二 行" {
		t.Error(got)
	}
	big := "<p>" + strings.Repeat("字", maxPlain) + "</p>"
	d, _ := s.GetNote(n1)
	if _, err := s.SaveNote(SaveRequest{GUID: n1, RemoteRev: d.RemoteRev, Content: &big}); err != nil {
		t.Fatal(err)
	}
	if err := s.AddTodo(n1, "多一项"); err == nil || !strings.Contains(err.Error(), "上限") {
		t.Error(err)
	}
}

// 编辑器在勾选之前载入、勾选之后才保存：旧内容另存为副本，勾选结果保留。
func TestTodoThenStaleEditor(t *testing.T) {
	srv := fakevivo.New()
	srv.Put(n1, "题", todoHTML("甲", "乙"))
	s, _ := setup(t, srv)
	d, _ := s.GetNote(n1)
	// 编辑器先存过一次，版本号不变
	if _, err := s.SaveNote(SaveRequest{GUID: n1, RemoteRev: d.RemoteRev, Content: p(todoHTML("甲", "乙", "丙"))}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetTodoDone(n1, 0, "甲", true); err != nil {
		t.Fatal(err)
	}
	r, err := s.SaveNote(SaveRequest{GUID: n1, RemoteRev: d.RemoteRev, Content: p(todoHTML("甲", "乙", "丙", "丁"))})
	if err != nil || r.ConflictGUID == "" {
		t.Fatalf("应另存副本: %+v %v", r, err)
	}
	if c, _ := s.st.Note(n1); c.Content != todoHTML("x 甲", "乙", "丙") {
		t.Errorf("勾选结果被覆盖: %q", c.Content)
	}
	if c, _ := s.st.Note(r.ConflictGUID); c.Content != todoHTML("甲", "乙", "丙", "丁") {
		t.Errorf("编辑器内容丢失: %q", c.Content)
	}
	// 重新载入后可正常保存
	d, _ = s.GetNote(n1)
	if r, err = s.SaveNote(SaveRequest{GUID: n1, RemoteRev: d.RemoteRev, Content: p(todoHTML("x 甲", "x 乙", "丙"))}); err != nil || r.ConflictGUID != "" {
		t.Errorf("%+v %v", r, err)
	}
}

// 勾选与编辑器保存、其它勾选同时发生，谁也不丢。
func TestTodoConcurrent(t *testing.T) {
	srv := fakevivo.New()
	var items []string
	for i := range 30 {
		items = append(items, fmt.Sprintf("第%d项", i))
	}
	srv.Put(n1, "题", todoHTML(items...))
	s, _ := setup(t, srv)
	var wg sync.WaitGroup
	for i, text := range items {
		wg.Go(func() {
			if err := s.SetTodoDone(n1, i, text, true); err != nil {
				t.Error(err)
			}
		})
		wg.Go(func() {
			if i%3 == 0 {
				if err := s.AddTodo(n1, fmt.Sprintf("新%d", i)); err != nil {
					t.Error(err)
				}
			}
			title := fmt.Sprintf("题%d", i)
			d, err := s.GetNote(n1)
			if err == nil {
				_, err = s.SaveNote(SaveRequest{GUID: n1, RemoteRev: d.RemoteRev, Title: &title})
			}
			if err != nil {
				t.Error(err)
			}
			if _, err := s.ListNotebooks(); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	l, err := s.ListTodos(TodoQuery{Filter: "all", Query: "项"})
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range l {
		if g.Note.GUID == n1 && (g.Open != 10 || g.Done != 30) {
			t.Errorf("未完成 %d，已完成 %d", g.Open, g.Done)
		}
	}
}

// 云端有新正文还没下载完时不写；下载后按新内容核对。
func TestTodoRemoteChange(t *testing.T) {
	srv := fakevivo.New()
	srv.Put(n1, "题", todoHTML("甲", "乙"))
	s, wait := setup(t, srv)
	block := make(chan struct{})
	srv.Hook = func(op, _ string) error {
		if op == "content" {
			<-block
		}
		return nil
	}
	srv.Put(n1, "题", todoHTML("新", "甲", "乙"))
	s.SyncNow()
	wait("拉取", func() bool { n, _ := s.st.Note(n1); return n.NeedContent() })
	if err := s.SetTodoDone(n1, 0, "甲", true); err != store.ErrUpdating {
		t.Error(err)
	}
	close(block)
	wait("下载", func() bool { n, _ := s.st.Note(n1); return !n.NeedContent() })
	if err := s.SetTodoDone(n1, 0, "甲", true); err != errTodoChanged {
		t.Error(err)
	}
	if err := s.SetTodoDone(n1, 1, "甲", true); err != nil {
		t.Error(err)
	}
	if got := show(t, s, TodoQuery{Filter: "all"}); got != "题[2/1]: 0新 1x甲 2乙" {
		t.Error(got)
	}
}

func TestTodoCache(t *testing.T) {
	srv := fakevivo.New()
	srv.Put(n1, "一", todoHTML("甲"))
	srv.Put(n2, "二", todoHTML("乙"))
	s, _ := setup(t, srv)
	expect := func(what string, todos, parsed, size int) {
		t.Helper()
		l, err := s.ListNotebooks()
		if err != nil || l.Todos != todos || s.todos.parsed != parsed || len(s.todos.notes) != size {
			t.Errorf("%s: %d 项，解析 %d 次，缓存 %d 条，%v", what, l.Todos, s.todos.parsed, len(s.todos.notes), err)
		}
	}
	s.todos = todoCache{}
	expect("首次", 2, 2, 2)
	expect("未变", 2, 2, 2)
	s.SetStickTop(n1, true)
	show(t, s, TodoQuery{Filter: "open"})
	expect("只改属性", 2, 2, 2)
	s.SetTodoDone(n1, 0, "甲", true)
	expect("勾选后", 1, 3, 2)
	s.TrashNote(n2)
	expect("删除后", 0, 3, 1)
}

func BenchmarkListNotebooks(b *testing.B) {
	st, err := store.Open(b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	defer st.Close()
	s := New(st, syncer.New(st), Hooks{})
	for i := range 260 {
		n, _ := s.CreateNote("")
		html := "<p>" + strings.Repeat("普通笔记的文字。", 300) + "</p>"
		if i%12 == 0 {
			items := make([]string, 120)
			for k := range items {
				items[k] = fmt.Sprintf("第 %d 项待办的文字，长短差不多就这样", k)
			}
			html = todoHTML(items...)
		}
		if _, err := s.SaveNote(SaveRequest{GUID: n.GUID, Content: &html}); err != nil {
			b.Fatal(err)
		}
	}
	for b.Loop() {
		if l, err := s.ListNotebooks(); err != nil || l.Todos != 22*120 {
			b.Fatal(l.Todos, err)
		}
	}
}
