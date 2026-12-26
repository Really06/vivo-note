package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"vivonote/internal/bridge"
	"vivonote/internal/noteedit"
	"vivonote/internal/store"
	"vivonote/internal/vivo"
)

// lastCall 返回最近一条调用记录。
func (e *env) lastCall() CallRecord {
	e.t.Helper()
	p, err := e.Panel.ListCalls(0, 1)
	if err != nil || len(p.Items) != 1 {
		e.t.Fatal(p, err)
	}
	return p.Items[0]
}

func TestWritesAndUndoByteExact(t *testing.T) {
	e := newEnv(t, levelFull, scopeAll)
	orig := e.note("na")
	if orig.Content != body {
		t.Fatal("测试数据不对")
	}
	type step struct {
		tool  string
		args  J
		check func(n *store.Note) bool
	}
	has := func(s string) func(*store.Note) bool {
		return func(n *store.Note) bool { return strings.Contains(n.Content, s) }
	}
	steps := []step{
		{"append_to_note", J{"content": "## 小标题\n\n**粗** 文 <vnote-image filename=\"x\">"}, func(n *store.Note) bool {
			return strings.HasPrefix(n.Content, body) && !strings.Contains(n.Content, `<vnote-image filename="x"`)
		}},
		{"add_todos", J{"items": []string{"甲 <b>", "乙"}}, func(n *store.Note) bool { return len(noteedit.Todos(n.Content)) == 4 }},
		{"set_todo_done", J{"todo_id": "na:0", "text": "买牛奶", "done": true}, func(n *store.Note) bool { return noteedit.Todos(n.Content)[0].Done }},
		{"edit_note", J{"title": "新题", "replacements": []J{{"old": "红字", "new": "<i>蓝字"}, {"old": "正文甲", "new": ""}}}, has(`<span vcolor="red">&lt;i&gt;蓝字</span>`)},
		{"organize_note", J{"action": "move", "notebook_guid": "b"}, func(n *store.Note) bool { return n.Book == "b" }},
		{"organize_note", J{"action": "pin"}, func(n *store.Note) bool { return n.Stick && n.StickTime > 0 }},
		{"organize_note", J{"action": "trash"}, func(n *store.Note) bool { return n.Deleted == 0 }},
	}
	type state struct {
		id   string
		note store.Note
	}
	var done []state
	rev := e.must("get_note", J{"guid": "na"})["revision"]
	for _, s := range steps {
		if s.tool != "set_todo_done" {
			s.args["guid"] = "na"
		}
		s.args["revision"] = rev
		before := *e.note("na")
		res := e.must(s.tool, s.args)
		n := e.note("na")
		if !s.check(n) || res["changed"] != true || res["revision"] != e.rev("na") {
			t.Fatalf("%s 结果不对: %v\n%s", s.tool, res, n.Content)
		}
		rev = res["revision"]
		c := e.lastCall()
		if c.Result != "ok" || !c.Undoable || c.Title != before.Title {
			t.Errorf("%s 记录不对: %+v", s.tool, c)
		}
		done = append(done, state{c.ID, before})
	}
	if err := e.Panel.UndoCall(done[0].id); err == nil {
		t.Error("后面还有改动时不能撤销")
	}
	for _, s := range slices.Backward(done) {
		if err := e.Panel.UndoCall(s.id); err != nil {
			t.Fatal(err)
		}
		n := e.note("na")
		if n.Title != s.note.Title || n.Content != s.note.Content || n.Book != s.note.Book || n.Stick != s.note.Stick || n.Deleted != s.note.Deleted {
			t.Fatalf("撤销后与原文不一致\n%q\n%q", s.note.Content, n.Content)
		}
	}
	if n := e.note("na"); n.Content != body || n.Dirty != 0 {
		t.Error("全部撤销后应与云端一致")
	}
	if c := e.lastCall(); !c.Undone || c.Undoable {
		t.Error("应标为已撤销", c)
	}
	if err := e.Panel.UndoCall(done[0].id); err == nil {
		t.Error("不能重复撤销")
	}

	g := e.must("create_note", J{"title": "新", "content": "- [ ] 一\n- [x] 二", "notebook_guid": "b"})["guid"].(string)
	if n := e.note(g); n.Book != "b" || len(noteedit.Todos(n.Content)) != 2 {
		t.Error(n.Content)
	}
	if err := e.Panel.UndoCall(e.lastCall().ID); err != nil || e.note(g).Deleted != 0 {
		t.Error("撤销新建应移入最近删除", err)
	}
}

func TestNoopWritesNothing(t *testing.T) {
	e := newEnv(t, levelBasic, scopeAll)
	before, rev := e.snapshot(), e.rev("na")
	for _, c := range []struct {
		tool string
		args J
	}{
		{"set_todo_done", J{"todo_id": "na:1", "text": "交电费", "done": true, "revision": rev}},
		{"edit_note", J{"guid": "na", "title": "题na", "revision": rev}},
		{"organize_note", J{"guid": "na", "action": "unpin", "revision": rev}},
		{"organize_note", J{"guid": "na", "action": "move", "notebook_guid": "a", "revision": rev}},
	} {
		if r := e.noAsk(c.tool, c.args); r["changed"] != false || r["revision"] != rev || r["notebook"] != "甲" {
			t.Error(c.tool, r)
		}
		if e.lastCall().Undoable {
			t.Error("没有写入就没有可撤销的")
		}
	}
	if e.snapshot() != before || e.changes.Load() != 0 {
		t.Error("不应写入")
	}
}

func TestConflictAndEditor(t *testing.T) {
	e := newEnv(t, levelFull, scopeAll)
	rev := e.rev("na")
	for _, c := range e.allTools("na") {
		if c.args["revision"] != nil {
			c.args["revision"] = "旧的"
			e.want(bridge.CodeConflict, c.name, c.args)
			delete(c.args, "revision")
			e.want(bridge.CodeInvalidArgument, c.name, c.args)
		}
	}

	// 编辑器有没保存的输入：先让它保存，revision 随之变化 → CONFLICT
	typed := body + "<p>用户刚输入的</p>"
	e.window.Store(true)
	e.onFlush = func(id, guid string) {
		if _, _, _, err := e.st.Save(guid, e.note(guid).RemoteRev, nil, &typed); err != nil {
			t.Error(err)
		}
		e.Panel.FlushDone(id)
	}
	start := time.Now()
	if _, code := e.call("append_to_note", J{"guid": "na", "revision": rev, "content": "AI"}); code != bridge.CodeConflict {
		t.Error(code)
	}
	if time.Since(start) > time.Second || e.note("na").Content != typed {
		t.Error("应保留用户输入", time.Since(start))
	}

	// 界面没有答复：照常写入；随后编辑器用旧的 remoteRev 保存 → 冲突副本
	e.onFlush, e.flushTimeout = nil, 50*time.Millisecond
	old := e.note("na")
	e.must("append_to_note", J{"guid": "na", "revision": e.rev("na"), "content": "AI 追加"})
	stale := typed + "<p>还没保存的</p>"
	n, conflict, _, err := e.st.Save("na", old.RemoteRev, nil, &stale)
	if err != nil || conflict == nil || conflict.Content != stale || !strings.Contains(n.Content, "AI 追加") || strings.Contains(n.Content, "还没保存的") {
		t.Error("两边内容都应保留", conflict, err)
	}
	// 撤销前编辑器又有输入：不撤销
	id := e.lastCall().ID
	e.onFlush = func(fid, guid string) {
		more := e.note(guid).Content + "<p>又输入</p>"
		if _, _, _, err := e.st.Save(guid, e.note(guid).RemoteRev, nil, &more); err != nil {
			t.Error(err)
		}
		e.Panel.FlushDone(fid)
	}
	e.flushTimeout = 5 * time.Second
	if err := e.Panel.UndoCall(id); err == nil || !strings.Contains(e.note("na").Content, "又输入") {
		t.Error("撤销不应丢掉后来的输入", err)
	}
}

func TestArguments(t *testing.T) {
	e := newEnv(t, levelFull, scopeAll)
	for _, c := range e.allTools("na") {
		c.args["secret_extra"] = 1
		e.want(bridge.CodeInvalidArgument, c.name, c.args)
	}
	rev := e.rev("na")
	long := strings.Repeat("字", maxWrite+1)
	for _, c := range []struct {
		tool string
		args J
	}{
		{"get_note", J{}},
		{"get_note", J{"GUID": "na"}},
		{"get_note", J{"guid": 1}},
		{"get_note", J{"guid": "na", "limit": 0}},
		{"get_note", J{"guid": "na", "limit": maxChars + 1}},
		{"get_note", J{"guid": "na", "offset": -1}},
		{"search_notes", J{"limit": 101}},
		{"search_notes", J{"updated_after": "昨天"}},
		{"search_notes", J{"query": strings.Repeat("长", 201)}},
		{"create_note", J{}},
		{"create_note", J{"title": " ", "content": "\n"}},
		{"create_note", J{"title": strings.Repeat("长", 201)}},
		{"create_note", J{"title": "a\nb"}},
		{"create_note", J{"content": long}},
		{"create_note", J{"content": strings.Repeat("字", maxPlain+1)}},
		{"append_to_note", J{"guid": "na", "revision": rev, "content": " \n"}},
		{"append_to_note", J{"guid": "na", "revision": rev, "content": long}},
		{"append_to_note", J{"guid": "na", "revision": rev, "content": strings.Repeat("字", maxPlain)}},
		{"add_todos", J{"guid": "na", "revision": rev, "items": []string{}}},
		{"add_todos", J{"guid": "na", "revision": rev, "items": []string{"a", "b\nc"}}},
		{"set_todo_done", J{"todo_id": "na", "text": "买牛奶", "done": true, "revision": rev}},
		{"set_todo_done", J{"todo_id": "na:0", "text": "买牛奶", "revision": rev}},
		{"edit_note", J{"guid": "na", "revision": rev}},
		{"edit_note", J{"guid": "na", "revision": rev, "replacements": []J{{"old": "没有", "new": "x"}}}},
		{"edit_note", J{"guid": "na", "revision": rev, "replacements": []J{{"old": "", "new": "x"}}}},
		{"edit_note", J{"guid": "na", "revision": rev, "replacements": []J{{"old": "正文甲", "new": "x\ny"}}}},
		{"edit_note", J{"guid": "na", "revision": rev, "replacements": []J{{"old": "正文甲", "new": "x", "all": true}}}},
		{"edit_note", J{"guid": "na", "revision": rev, "title": "x", "replacements": []J{{"old": "红字", "new": "x"}, {"old": "没有", "new": "x"}}}}, // 部分成功也不写入
		{"organize_note", J{"guid": "na", "revision": rev, "action": "delete"}},
		{"organize_note", J{"guid": "na", "revision": rev, "action": "move"}},
		{"organize_note", J{"guid": "na", "revision": rev, "action": "pin", "notebook_guid": "a"}},
		{"not_a_tool", J{}},
	} {
		e.want(bridge.CodeInvalidArgument, c.tool, c.args)
	}
	e.want(bridge.CodeConflict, "set_todo_done", J{"todo_id": "na:0", "text": "别的", "done": true, "revision": rev})
	e.want(bridge.CodeConflict, "set_todo_done", J{"todo_id": "na:9", "text": "买牛奶", "done": true, "revision": rev})

	// 原本就超过官方上限的笔记仍可以改短
	e.remote(vivo.Note{GUID: "big", Title: "长"}, "<p>开头很长很长</p><p>"+strings.Repeat("字", maxPlain+10)+"</p>")
	e.must("edit_note", J{"guid": "big", "revision": e.rev("big"), "replacements": []J{{"old": "开头很长很长", "new": "短"}}})
	e.want(bridge.CodeInvalidArgument, "append_to_note", J{"guid": "big", "revision": e.rev("big"), "content": "再加"})
}

func TestReadPaging(t *testing.T) {
	e := newEnv(t, levelRead, scopeAll)
	var want strings.Builder
	for i := range 3000 {
		fmt.Fprintf(&want, "<p>第%d行文字😀</p>", i)
	}
	e.remote(vivo.Note{GUID: "long", Title: ""}, want.String())
	var got strings.Builder
	offset, pages := 0, 0
	var total float64
	for {
		r := e.must("get_note", J{"guid": "long", "offset": offset, "limit": 7001})
		got.WriteString(r["markdown"].(string))
		total = r["total_chars"].(float64)
		pages++
		if r["next_offset"] == nil {
			break
		}
		offset = int(r["next_offset"].(float64))
	}
	r := []rune(got.String())
	if len(r) != int(total) || pages != (len(r)+7000)/7001 || strings.Count(got.String(), "行文字😀") != 3000 || !strings.Contains(got.String(), "第2999行") {
		t.Error("分页读取不完整", len(r), total, pages)
	}
	if r := e.must("get_note", J{"guid": "long"}); len([]rune(r["markdown"].(string))) != defaultChars || r["title"] != "第0行文字😀" || r["has_title"] != false {
		t.Error("默认长度或标题", r["title"])
	}
	if r := e.must("get_note", J{"guid": "na"}); !strings.Contains(r["markdown"].(string), "IMG_1.png") || r["editable"] != true || r["notebook"] != "甲" {
		t.Error("附件应给出名称", r)
	}

	seen := map[string]bool{}
	for off := 0; ; off += 2 {
		r := e.must("search_notes", J{"limit": 2, "offset": off})
		for _, v := range r["notes"].([]any) {
			seen[v.(J)["guid"].(string)] = true
		}
		if r["total"] != 5.0 {
			t.Fatal(r["total"])
		}
		if r["has_more"] == false {
			break
		}
	}
	if len(seen) != 5 {
		t.Error(seen)
	}
	at := time.UnixMilli(e.note("nb").UpdateTime)
	for _, v := range e.must("search_notes", J{"updated_after": at.Format(time.RFC3339), "updated_before": at.Add(time.Second).Format(time.RFC3339)})["notes"].([]any) {
		if v.(J)["guid"] != "nb" {
			t.Error("时间筛选", v)
		}
	}
	if r := e.must("list_todos", J{}); r["total"] != 4.0 {
		t.Error("默认只列未完成", r["total"])
	}
	r2 := e.must("list_todos", J{"only_open": false, "notebook_guid": "a", "limit": 1, "offset": 1})
	item := r2["todos"].([]any)[0].(J)
	if r2["total"] != 2.0 || r2["has_more"] != false || item["todo_id"] != "na:1" || item["text"] != "交电费" || item["done"] != true || item["revision"] != e.rev("na") || item["note_title"] != "题na" {
		t.Error(r2)
	}
}

func TestCallLog(t *testing.T) {
	e := newEnv(t, levelFull, scopeAll)
	const secret = "绝密内容"
	e.must("search_notes", J{"query": secret})
	e.must("append_to_note", J{"guid": "na", "revision": e.rev("na"), "content": secret})
	e.must("add_todos", J{"guid": "na", "revision": e.rev("na"), "items": []string{secret}})
	e.call("edit_note", J{"guid": "na", "revision": e.rev("na"), "replacements": []J{{"old": secret + "?", "new": secret}}})
	e.call("set_todo_done", J{"todo_id": "na:0", "text": secret, "done": true, "revision": e.rev("na")})
	e.call("get_note", J{secret: 1})
	e.call(secret, J{})
	e.must("create_note", J{"content": secret}) // 无标题时不能拿正文首行当标题
	b, err := os.ReadFile(e.calls.path)
	if err != nil || strings.Contains(string(b), secret) || strings.Count(string(b), "\n") != 16 {
		t.Error("记录泄露了内容或条数不对", err, string(b))
	}
	p, err := e.Panel.ListCalls(0, 100)
	if err != nil || p.Total != 8 || p.Items[7].Summary != "搜索（关键词 4 字）" || p.Items[7].Undoable || !p.Items[0].Undoable || p.Items[4].Result != "error" || p.Items[0].Client != "测试" {
		t.Errorf("%+v %v", p, err)
	}
	if q, _ := e.Panel.ListCalls(6, 5); len(q.Items) != 2 || q.Items[1].ID != p.Items[7].ID {
		t.Error("分页", q)
	}

	// 重启：没有结果的标为 unknown，仍可凭备份撤销；半行不影响后续
	id := p.Items[0].ID
	e.Close()
	lines := strings.SplitAfter(string(b), "\n")
	if err := os.WriteFile(e.calls.path, []byte(strings.Join(lines[:15], "")+`{"op":"st`), 0o600); err != nil {
		t.Fatal(err)
	}
	e.start(Config{Enabled: true, Level: levelFull, Scope: scopeAll})
	if c := e.lastCall(); c.ID != id || c.Result != "unknown" || !c.Undoable {
		t.Error(c)
	}
	if err := e.Panel.UndoCall(id); err != nil {
		t.Error(err)
	}
	if l := openCallLog(e.dir); len(l.list) != 8 || !l.list[7].Undone || l.list[7].Result != "unknown" {
		t.Errorf("重新载入 %+v", l.list)
	}

	// 轮换：保留一份旧文件，较早的丢弃
	e.calls.limit = 1500
	for range 60 {
		e.must("list_notebooks", J{})
	}
	total := len(e.calls.list)
	if total >= 60 || total < 5 || len(openCallLog(e.dir).list) != total {
		t.Error("轮换后条数", total)
	}
	if err := e.Panel.ClearCalls(); err != nil {
		t.Fatal(err)
	}
	if p, _ := e.Panel.ListCalls(0, 10); p.Total != 0 || p.Items == nil {
		t.Error("清空", p)
	}
	if _, err := os.Stat(filepath.Join(e.dir, "mcp-calls.old.jsonl")); err == nil {
		t.Error("旧文件也要删除")
	}
}

func TestPanelSurface(t *testing.T) {
	want := []string{"AnswerConfirm", "ClearCalls", "ClearGrants", "ClientConfigs", "FlushDone", "GetStatus", "ListCalls", "PendingConfirms", "SaveConfig", "UndoCall"}
	var got []string
	ty := reflect.TypeOf(&Panel{})
	for i := range ty.NumMethod() {
		got = append(got, ty.Method(i).Name)
	}
	if !slices.Equal(got, want) || reflect.TypeOf(Panel{}).NumField() != 1 || reflect.TypeOf(Panel{}).Field(0).IsExported() {
		t.Error("界面可调用的方法有变化", got)
	}
}

func TestClientConfigs(t *testing.T) {
	e := newEnv(t, levelRead, scopeAll)
	const exe = `C:\程序 A&B\VivoNote.exe`
	l := e.Panel.ClientConfigs()
	if len(l) != 4 || l[0].Text != `claude mcp add --scope user vivonote -- "`+exe+`" mcp` {
		t.Fatal(l)
	}
	if want := "[mcp_servers.vivonote]\ncommand = \"C:\\\\程序 A&B\\\\VivoNote.exe\"\nargs = [\"mcp\"]\ntool_timeout_sec = 180"; l[1].Text != want {
		t.Error(l[1].Text)
	}
	type server struct {
		Command        string
		Args           []string
		TimeoutSeconds int
	}
	var ag struct{ McpServers map[string]server }
	var t3 server
	if json.Unmarshal([]byte(l[2].Text), &ag) != nil || ag.McpServers["vivonote"].Command != exe || ag.McpServers["vivonote"].TimeoutSeconds != 180 {
		t.Error(l[2].Text)
	}
	if json.Unmarshal([]byte(l[3].Text), &t3) != nil || t3.Command != exe || !slices.Equal(t3.Args, []string{"mcp"}) {
		t.Error(l[3].Text)
	}
}

// TestOverPipe 走真实管道：开关立即生效，等待确认时断开会撤销确认框。
func TestOverPipe(t *testing.T) {
	e := newEnv(t, levelBasic, scopeAll)
	c := bridge.NewClient(e.opt.Pipe, "t")
	defer c.Close()
	args, _ := json.Marshal(J{"guid": "na", "revision": e.rev("na"), "title": "x"})
	req := bridge.Request{Client: "甲", Tool: "vnote_edit_note", Args: args}
	done := make(chan error, 1)
	call := func() { _, err := c.Call(context.Background(), req); done <- err }
	go call()
	e.waitConfirms(1)
	if s := e.Panel.GetStatus(); len(s.Clients) != 1 || s.Clients[0].Name != "甲" {
		t.Error(s)
	}
	c.Close()
	e.waitConfirms(0)
	if err := <-done; err.(*bridge.Error).Code != bridge.CodeOutcomeUnknown {
		t.Error(err)
	}
	go call()
	e.waitConfirms(1)
	if s, err := e.Panel.SaveConfig(Config{false, levelBasic, scopeAll, nil}); err != nil || s.Running || len(s.Clients) != 0 {
		t.Error(s, err)
	}
	if err := <-done; err.(*bridge.Error).Code != bridge.CodeDisabled {
		t.Error("关闭总开关时等待中的调用应得到 DISABLED", err)
	}
	if _, err := c.Call(context.Background(), req); err != bridge.ErrNotRunning {
		t.Error("关闭后管道不应存在", err)
	}
	e.set(levelFull, scopeAll)
	if _, err := c.Call(context.Background(), req); err != nil || e.note("na").Title != "x" {
		t.Error(err)
	}
}
