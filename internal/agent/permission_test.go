package agent

import (
	"context"
	"os"
	"testing"
	"time"

	"vivonote/internal/bridge"
	"vivonote/internal/vivo"
)

// allTools 给出每个工具对笔记 guid 的一次有效调用。
func (e *env) allTools(guid string) []struct {
	name string
	kind kind
	args J
} {
	rev := e.rev(guid)
	return []struct {
		name string
		kind kind
		args J
	}{
		{"search_notes", kindRead, J{"query": "正文"}},
		{"list_notebooks", kindRead, J{}},
		{"get_note", kindRead, J{"guid": guid}},
		{"list_todos", kindRead, J{"note_guid": guid}},
		{"create_note", kindAdd, J{"title": "新"}},
		{"append_to_note", kindAdd, J{"guid": guid, "revision": rev, "content": "加一段"}},
		{"add_todos", kindAdd, J{"guid": guid, "revision": rev, "items": []string{"新待办"}}},
		{"set_todo_done", kindAdd, J{"todo_id": guid + ":0", "text": "买牛奶", "done": true, "revision": rev}},
		{"edit_note", kindEdit, J{"guid": guid, "revision": rev, "title": "改"}},
		{"organize_note", kindMove, J{"guid": guid, "revision": rev, "action": "move", "notebook_guid": "c"}},
		{"organize_note", kindMove, J{"guid": guid, "revision": rev, "action": "pin"}},
		{"organize_note", kindTrash, J{"guid": guid, "revision": rev, "action": "trash"}},
	}
}

func TestPermissionMatrix(t *testing.T) {
	covered := map[string]bool{}
	for _, level := range []string{levelRead, levelBasic, levelFull, "off"} {
		for i := range 12 {
			e := newEnv(t, map[bool]string{true: levelFull, false: level}[level == "off"], scopeAll)
			if level == "off" {
				if _, err := e.Panel.SaveConfig(Config{false, levelFull, scopeAll, nil}); err != nil {
					t.Fatal(err)
				}
			}
			c := e.allTools("na")[i]
			covered["vnote_"+c.name] = true
			switch {
			case level == "off":
				e.want(bridge.CodeDisabled, c.name, c.args)
			case c.kind == kindRead:
				e.noAsk(c.name, c.args)
			case level == levelRead:
				e.want(bridge.CodeReadOnly, c.name, c.args)
			case level == levelFull || c.kind == kindAdd:
				e.noAsk(c.name, c.args)
				if e.changes.Load() != 1 || e.events["notes-changed"] != 1 || len(e.Panel.PendingConfirms()) != 0 {
					t.Error(c.name, "写入后应通知一次", e.changes.Load())
				}
			default:
				before := e.snapshot()
				if got := e.answered(false, c.name, c.args); got != bridge.CodeDenied || e.snapshot() != before {
					t.Error(c.name, "拒绝后不应执行", got)
				}
				if got := e.answered(true, c.name, c.args); got != "" || e.snapshot() == before {
					t.Error(c.name, "允许后应执行", got)
				}
			}
		}
	}
	if len(covered) != 10 || len(tools) != 10 {
		t.Error("应覆盖全部 10 个工具", covered)
	}
}

func TestScopes(t *testing.T) {
	for _, c := range []struct {
		scope string
		books []string
		open  string // 开放的笔记
	}{
		{scopeAll, []string{"a"}, "na nb nc n0"},
		{scopeOnly, []string{"a"}, "na"}, // 上级不包含子笔记本
		{scopeOnly, []string{"b", "0"}, "nb n0"},
		{scopeOnly, nil, ""},
		{scopeExcept, []string{"a"}, "nb nc n0"},
		{scopeExcept, []string{"0"}, "na nb nc"},
	} {
		e := newEnv(t, levelFull, c.scope, c.books...)
		is := func(g string) bool { return e.cfg.filter().Allows(g, g) }
		found := map[string]bool{}
		for _, v := range e.must("search_notes", J{"query": "正文"})["notes"].([]any) {
			found[v.(J)["guid"].(string)] = true
		}
		names := e.must("list_notebooks", J{})["notebooks"].([]any)
		listed := map[string]J{}
		for _, v := range names {
			listed[v.(J)["guid"].(string)] = v.(J)
		}
		todoNotes := map[string]bool{}
		for _, v := range e.must("list_todos", J{})["todos"].([]any) {
			todoNotes[v.(J)["note_guid"].(string)] = true
		}
		for _, x := range [][2]string{{"na", "a"}, {"nb", "b"}, {"nc", "c"}, {"n0", "0"}} {
			note, book := x[0], x[1]
			open := is(book)
			if open != contains(c.open, note) || found[note] != open || (listed[book] != nil) != open || todoNotes[note] != open {
				t.Errorf("%s %v 笔记 %s 的可见性不对", c.scope, c.books, note)
			}
			if open {
				if listed[book]["note_count"] != 1.0 {
					t.Error("数量", listed[book])
				}
				e.must("get_note", J{"guid": note})
				continue
			}
			for _, tc := range e.allTools(note) {
				if tc.args["guid"] == note || tc.args["note_guid"] == note || tc.args["todo_id"] != nil {
					e.want(bridge.CodeNotFound, tc.name, tc.args)
				}
			}
			for _, tool := range []string{"search_notes", "list_todos"} {
				e.want(bridge.CodeNotFound, tool, J{"notebook_guid": book})
			}
			e.want(bridge.CodeNotFound, "create_note", J{"title": "x", "notebook_guid": book})
			if book == "0" {
				e.want(bridge.CodeNotFound, "create_note", J{"title": "x"})
			}
			for _, from := range []string{"na", "nb", "nc", "n0"} {
				if contains(c.open, from) {
					e.want(bridge.CodeNotFound, "organize_note", J{"guid": from, "revision": e.rev(from), "action": "move", "notebook_guid": book})
				}
			}
		}
		if c.scope == scopeExcept && c.books[0] == "a" {
			if b := listed["b"]; b["path"] != "乙" || b["parent_guid"] != "" {
				t.Error("不应透露不开放的上级", b)
			}
		}
		if c.scope == scopeAll && listed["b"]["path"] != "甲 / 乙" {
			t.Error(listed["b"])
		}
		// 范围外与不存在的提示必须一致
		if c.open == "na" {
			_, e1 := e.callCtx(context.Background(), "", "get_note", J{"guid": "nb"})
			_, e2 := e.callCtx(context.Background(), "", "get_note", J{"guid": "没有这条"})
			_, e3 := e.callCtx(context.Background(), "", "create_note", J{"title": "x", "notebook_guid": "b"})
			_, e4 := e.callCtx(context.Background(), "", "create_note", J{"title": "x", "notebook_guid": "没有"})
			if *e1 != *e2 || *e3 != *e4 {
				t.Error("泄露了存在性", e1, e2, e3, e4)
			}
		}
	}
}

func contains(list, g string) bool {
	for i := 0; i+2 <= len(list); i += 3 {
		if list[i:i+2] == g {
			return true
		}
	}
	return false
}

func TestHiddenNotes(t *testing.T) {
	e := newEnv(t, levelFull, scopeAll)
	e.remote(vivo.Note{GUID: "enc", Title: "加密正文题", EncryptType: 1}, "")
	e.remote(vivo.Note{GUID: "late", Title: "正文未到"}, "-")
	e.remote(vivo.Note{GUID: "hand", Title: "手写", Type: 100}, "<p>正文手写</p>")
	if err := e.st.Trash("nc"); err != nil {
		t.Fatal(err)
	}
	for _, g := range []string{"enc", "nc"} {
		e.want(bridge.CodeNotFound, "get_note", J{"guid": g})
		e.want(bridge.CodeNotFound, "append_to_note", J{"guid": g, "revision": "x", "content": "x"})
		e.want(bridge.CodeNotFound, "list_todos", J{"note_guid": g})
	}
	for _, v := range e.must("search_notes", J{"query": "正文"})["notes"].([]any) {
		if g := v.(J)["guid"]; g == "enc" || g == "nc" {
			t.Error("不应搜到", g)
		}
	}
	for _, v := range e.must("list_notebooks", J{})["notebooks"].([]any) {
		if b := v.(J); b["guid"] == "0" && b["note_count"] != 3.0 { // n0 late hand，不含加密
			t.Error("数量泄露了加密笔记", b)
		}
	}
	e.want(bridge.CodeNotReady, "get_note", J{"guid": "late"})
	e.want(bridge.CodeNotReady, "append_to_note", J{"guid": "late", "revision": e.rev("late"), "content": "x"})
	if r := e.must("get_note", J{"guid": "hand"}); r["editable"] != false {
		t.Error("手写笔记不可编辑")
	}
	e.want(bridge.CodeInvalidArgument, "edit_note", J{"guid": "hand", "revision": e.rev("hand"), "title": "x"})
	// 云端有新版本、正文尚未下载完
	e.remote(vivo.Note{GUID: "na", Title: "题na", NoteBookGUID: "a"}, "-")
	e.want(bridge.CodeNotReady, "append_to_note", J{"guid": "na", "revision": e.rev("na"), "content": "x"})
}

func (e *env) edit(guid, title string) (string, J) {
	return "edit_note", J{"guid": guid, "revision": e.rev(guid), "title": title}
}

func TestConfirmOnce(t *testing.T) {
	e := newEnv(t, levelBasic, scopeAll)
	ask := func(when string, tool string, args J) {
		t.Helper()
		if got := e.answered(true, tool, args); got != "" {
			t.Fatal(when, got)
		}
	}
	tool, args := e.edit("na", "1")
	ask("首次", tool, args)
	if e.shows.Load() != 1 {
		t.Error("应唤起窗口", e.shows.Load())
	}
	tool, args = e.edit("na", "2")
	e.noAsk(tool, args)
	e.noAsk("edit_note", J{"guid": "na", "revision": e.rev("na"), "replacements": []J{{"old": "正文甲", "new": "正文乙"}}})
	ask("换成移动仍要询问", "organize_note", J{"guid": "na", "revision": e.rev("na"), "action": "move", "notebook_guid": "c"})
	e.noAsk("organize_note", J{"guid": "na", "revision": e.rev("na"), "action": "pin"}) // 置顶与移动同类
	tool, args = e.edit("nb", "1")
	ask("换一条笔记仍要询问", tool, args)
	if g := e.Panel.GetStatus().Grants; g != 3 {
		t.Error("已确认数量", g)
	}

	// 失效时机
	for name, reset := range map[string]func(){
		"清除已确认": func() { e.Panel.ClearGrants() },
		"切换等级":  func() { e.set(levelFull, scopeAll); e.set(levelBasic, scopeAll) },
		"关闭总开关": func() {
			if _, err := e.Panel.SaveConfig(Config{false, levelBasic, scopeAll, nil}); err != nil {
				t.Fatal(err)
			}
			e.set(levelBasic, scopeAll)
		},
		"重启": func() {
			e.Close()
			e.start(Config{Enabled: true, Level: levelBasic, Scope: scopeAll})
		},
	} {
		reset()
		if g := e.Panel.GetStatus().Grants; g != 0 {
			t.Error(name, "后应清空", g)
		}
		tool, args = e.edit("na", name)
		ask(name, tool, args)
	}
	// 只改范围不影响已确认
	e.set(levelBasic, scopeExcept, "b")
	tool, args = e.edit("na", "范围")
	e.noAsk(tool, args)

	// 拒绝不记住
	if got := e.answered(false, "organize_note", J{"guid": "na", "revision": e.rev("na"), "action": "trash"}); got != bridge.CodeDenied {
		t.Error(got)
	}
	ask("拒绝后仍要询问", "organize_note", J{"guid": "na", "revision": e.rev("na"), "action": "trash"})
}

func TestCreatedNoteSkipsConfirm(t *testing.T) {
	e := newEnv(t, levelBasic, scopeAll)
	g := e.must("create_note", J{"title": "AI 建的", "content": "内容"})["guid"].(string)
	e.noAsk("edit_note", J{"guid": g, "revision": e.rev(g), "title": "改"})
	e.noAsk("organize_note", J{"guid": g, "revision": e.rev(g), "action": "move", "notebook_guid": "a"})
	// 未上传的笔记删除后无法恢复，要等同步完成
	e.want(bridge.CodeNotReady, "organize_note", J{"guid": g, "revision": e.rev(g), "action": "trash"})
	n := e.note(g)
	if _, err := e.st.FinishPush(n, n.Dirty, &vivo.PushResult{UpdateCount: e.usn() + 1, USN: map[string]int64{g: e.usn() + 1}}); err != nil {
		t.Fatal(err)
	}
	e.noAsk("organize_note", J{"guid": g, "revision": e.rev(g), "action": "trash"})

	g = e.must("create_note", J{"title": "另一条"})["guid"].(string)
	e.Panel.ClearGrants()
	if got := e.answered(true, "edit_note", J{"guid": g, "revision": e.rev(g), "title": "改"}); got != "" {
		t.Error(got)
	}
}

func TestConfirmMergeAndDetail(t *testing.T) {
	e := newEnv(t, levelBasic, scopeAll)
	rev := e.rev("na")
	c1 := e.async(context.Background(), "甲", "edit_note", J{"guid": "na", "revision": rev, "title": "新题", "replacements": []J{{"old": "正文甲", "new": "正文乙"}}})
	e.waitConfirms(1)
	c2 := e.async(context.Background(), "乙", "edit_note", J{"guid": "na", "revision": rev, "title": "另一题"})
	var v Confirm
	for range 500 {
		if v = e.waitConfirms(1)[0]; len(v.Detail) == 3 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if len(v.Detail) != 3 || v.Client != "甲、乙" || v.Action != "edit" || v.NoteGUID != "na" || v.Title != "题na" ||
		v.Detail[0] != (Detail{"标题", "题na", "新题"}) || v.Detail[1] != (Detail{"文字", "正文甲", "正文乙"}) || v.Deadline < time.Now().UnixMilli() {
		t.Fatalf("%+v", v)
	}
	c3 := e.async(context.Background(), "甲", "organize_note", J{"guid": "na", "revision": rev, "action": "move", "notebook_guid": "b"})
	l := e.waitConfirms(2) // 类别不同不合并
	if l[1].Detail[0] != (Detail{"笔记本", "甲", "甲 / 乙"}) {
		t.Error(l[1])
	}
	if e.shows.Load() != 2 {
		t.Error("合并的请求不应再次唤起窗口", e.shows.Load())
	}
	if err := e.Panel.AnswerConfirm(l[0].ID, true); err != nil {
		t.Fatal(err)
	}
	r1, r2 := <-c1, <-c2
	codes := errCode(r1.err) + errCode(r2.err)
	if codes != bridge.CodeConflict { // 先写入的成功，另一个的 revision 随之过期
		t.Error(r1.err, r2.err)
	}
	if err := e.Panel.AnswerConfirm(l[0].ID, true); err == nil {
		t.Error("重复答复应报已失效")
	}
	// 移动的确认期间正文已被改动 → 冲突
	if err := e.Panel.AnswerConfirm(l[1].ID, true); err != nil {
		t.Fatal(err)
	}
	if r := <-c3; errCode(r.err) != bridge.CodeConflict || e.note("na").Book != "a" {
		t.Error(r.err)
	}
}

func TestConfirmTimeoutAndCancel(t *testing.T) {
	e := newEnv(t, levelBasic, scopeAll)
	before := e.snapshot()
	e.confirmTimeout, e.progressEvery = 150*time.Millisecond, 20*time.Millisecond
	steps := 0
	_, err := e.handle(context.Background(), bridge.Call{Tool: "vnote_edit_note", Args: []byte(`{"guid":"na","revision":"` + e.rev("na") + `","title":"x"}`),
		Progress: func(string) { steps++ }})
	if errCode(err) != bridge.CodeConfirmTimeout || !err.SafeToRetry || steps < 3 {
		t.Error("超时", err, steps)
	}
	e.waitConfirms(0)

	e.confirmTimeout = time.Minute
	tool, args := e.edit("na", "x")
	ctx1, cancel1 := context.WithCancel(context.Background())
	ctx2, cancel2 := context.WithCancel(context.Background())
	c1 := e.async(ctx1, "甲", tool, args)
	e.waitConfirms(1)
	args2 := J{"guid": "na", "revision": args["revision"], "title": "y"}
	c2 := e.async(ctx2, "乙", tool, args2)
	for len(e.waitConfirms(1)[0].Detail) != 2 {
		time.Sleep(5 * time.Millisecond)
	}
	cancel1()
	if r := <-c1; errCode(r.err) != bridge.CodeCancelled {
		t.Error(r.err)
	}
	if v := e.waitConfirms(1)[0]; v.Client != "乙" || len(v.Detail) != 1 {
		t.Error("另一个请求还在等，确认框应保留", v)
	}
	cancel2()
	<-c2
	e.waitConfirms(0)

	// 等待期间切换到只读、关闭总开关：收起确认框且不执行；升为完全访问则继续
	c := e.async(context.Background(), "甲", tool, args)
	e.waitConfirms(1)
	e.set(levelRead, scopeAll)
	if r := <-c; errCode(r.err) != bridge.CodeReadOnly {
		t.Error(r.err)
	}
	e.set(levelBasic, scopeAll)
	c = e.async(context.Background(), "甲", tool, args)
	e.waitConfirms(1)
	if _, err := e.Panel.SaveConfig(Config{false, levelBasic, scopeAll, nil}); err != nil {
		t.Fatal(err)
	}
	if r := <-c; errCode(r.err) != bridge.CodeDisabled {
		t.Error(r.err)
	}
	e.set(levelBasic, scopeAll)
	c = e.async(context.Background(), "甲", tool, args)
	id := e.waitConfirms(1)[0].ID
	e.set(levelBasic, scopeExcept, "a") // 确认期间笔记被划到范围外
	if err := e.Panel.AnswerConfirm(id, true); err != nil {
		t.Fatal(err)
	}
	if r := <-c; errCode(r.err) != bridge.CodeNotFound {
		t.Error(r.err)
	}
	if e.snapshot() != before {
		t.Error("以上都不应写入")
	}
	e.set(levelRead, scopeAll) // 清掉刚才的授权
	e.set(levelBasic, scopeAll)
	c = e.async(context.Background(), "甲", tool, args)
	e.waitConfirms(1)
	e.set(levelFull, scopeAll)
	if r := <-c; r.err != nil {
		t.Error("升为完全访问后应继续", r.err)
	}
}

func TestConfigFile(t *testing.T) {
	dir := t.TempDir()
	if c, err := loadConfig(dir); err != nil || c.Enabled || c.Level != levelRead || c.Scope != scopeAll || Enabled(dir) {
		t.Error("默认应关闭且只读", c, err)
	}
	for _, s := range []string{"{", `{"enabled":true,"level":"root","scope":"all"}`, `{"enabled":true,"level":"full","scope":"x"}`, `{"enabled":true}`, ""} {
		if err := os.WriteFile(configPath(dir), []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
		if c, err := loadConfig(dir); err == nil || c.Enabled || c.Level != levelRead {
			t.Errorf("损坏的配置 %q 应按关闭处理: %+v", s, c)
		}
	}
	e := newEnv(t, levelFull, scopeAll)
	if _, err := e.Panel.SaveConfig(Config{true, "root", scopeAll, nil}); err == nil {
		t.Error("应拒绝未知等级")
	}
	if e.cfg.Level != levelFull {
		t.Error("出错时不应改动")
	}
	s, err := e.Panel.SaveConfig(Config{true, levelBasic, scopeOnly, []string{"a", "a", ""}})
	if err != nil || len(s.Config.Notebooks) != 1 || !Enabled(e.dir) {
		t.Error(s, err)
	}
	// 存不了盘时，关闭仍要立即生效
	if err := os.Remove(configPath(e.dir)); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(configPath(e.dir), 0o700); err != nil {
		t.Fatal(err)
	}
	if s, err := e.Panel.SaveConfig(Config{true, levelFull, scopeAll, nil}); err == nil || s.Config.Level != levelBasic {
		t.Error("存盘失败时不应提升权限", s, err)
	}
	if s, err := e.Panel.SaveConfig(Config{false, levelBasic, scopeAll, nil}); err == nil || s.Config.Enabled || s.Running {
		t.Error("存盘失败时也要关闭", s, err)
	}
	e.want(bridge.CodeDisabled, "list_notebooks", J{})
}
