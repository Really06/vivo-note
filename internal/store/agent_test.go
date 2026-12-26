package store

import (
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"vivonote/internal/vivo"
)

func dump(t *testing.T, db *sql.DB, table string) (out []string) {
	t.Helper()
	rows, err := db.Query("SELECT * FROM " + table)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	cols, _ := rows.Columns()
	for rows.Next() {
		v := make([]any, len(cols))
		p := make([]any, len(cols))
		for i := range v {
			p[i] = &v[i]
		}
		if err := rows.Scan(p...); err != nil {
			t.Fatal(err)
		}
		out = append(out, fmt.Sprintf("%#v", v))
	}
	return out
}

func TestMigrateFromV1(t *testing.T) {
	dir := t.TempDir()
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(filepath.Join(dir, "notes.db")))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(schemaV1 + `
		INSERT INTO meta VALUES('lastUSN','12');
		INSERT INTO notebooks VALUES('b',3,'书','-1','c',16.5);
		INSERT INTO notes(` + strings.TrimSuffix(noteCols, ",base_bg") + `) VALUES('n','题','<p>改</p>','b',1,5,1,'题','<p>原</p>','b',1,1,9,9,'题','原',0,'','',1,2,1,0,'101','0',1,3,2,4,0,'改','改','');
		INSERT INTO backups VALUES('n','题','<p>原</p>',7);`); err != nil {
		t.Fatal(err)
	}
	tables := []string{"meta", "notebooks", "notes", "resources", "backups"}
	before := map[string][]string{}
	for _, tb := range tables {
		before[tb] = dump(t, db, tb)
	}
	db.Close()
	for range 2 { // 第二次打开不应再迁移
		s, err := Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		var v int
		if err := s.db.QueryRow("PRAGMA user_version").Scan(&v); err != nil || v != len(migrations) {
			t.Fatal("版本", v, err)
		}
		for _, tb := range tables {
			got := dump(t, s.db, tb)
			if tb == "notes" { // 只多出 base_bg，值等于原来的底色
				for i := range got {
					if !strings.HasSuffix(got[i], `, "101"}`) {
						t.Error("base_bg", got[i])
					}
					got[i] = strings.TrimSuffix(got[i], `, "101"}`) + "}"
				}
			}
			if !reflect.DeepEqual(got, before[tb]) {
				t.Errorf("%s 被改动：\n%v\n%v", tb, before[tb], got)
			}
		}
		if len(dump(t, s.db, "agent_backups")) != 0 {
			t.Error("agent_backups 应为空")
		}
		s.Close()
	}
	s, _ := Open(dir)
	s.db.Exec("PRAGMA user_version=99")
	s.Close()
	if _, err := Open(dir); err == nil {
		t.Error("更高版本的库应拒绝打开")
	}
}

// remoteNote 写入一条来自服务端的笔记。
func remoteNote(t *testing.T, s *Store, guid, title, content string) {
	t.Helper()
	last, _ := s.LastUSN()
	if _, err := s.ApplyChunk(last, last+1, &vivo.SyncChunk{Notes: []vivo.Note{{GUID: guid, USN: last + 1, Title: title, Type: 1, Deleted: 1, UpdateTime: 100}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Resolve(ContentTask{guid, last + 1}, content); err != nil {
		t.Fatal(err)
	}
}

func set(title, content string) func(*Note, string) error {
	return func(n *Note, _ string) error { n.Title, n.Content = title, content; return nil }
}

func TestAgentUpdateUndo(t *testing.T) {
	s := open(t)
	odd := `<p  style='x' >原<br>文&nbsp;</p >` + "\r\n<vnote-x a=1></vnote-x>"
	remoteNote(t, s, "n", "题", odd)
	n0, _ := s.Note("n")

	n, changed, err := s.AgentUpdate("c1", "n", set("新题", odd+"<p>一</p>"))
	if err != nil || !changed || n.RemoteRev != n0.RemoteRev+1 || n.Dirty != DirtyText || n.UpdateTime == 100 {
		t.Fatal(n, changed, err)
	}
	if _, changed, err = s.AgentUpdate("c1b", "n", set(n.Title, n.Content)); err != nil || changed {
		t.Fatal("没有变化不应写入", err)
	}
	if n, _, err = s.AgentUpdate("c2", "n", func(n *Note, _ string) error { n.Stick, n.Deleted = true, 0; return nil }); err != nil || n.RemoteRev != n0.RemoteRev+1 {
		t.Fatal("只改属性不应递增 RemoteRev", err)
	}
	// 编辑器里的旧内容另存为副本，不覆盖。
	if _, _, err := s.AgentUpdate("c3", "n", func(n *Note, _ string) error { n.Deleted = 1; return nil }); err != nil {
		t.Fatal(err)
	}
	old := "<p>编辑器里没保存的</p>"
	cur, conflict, _, err := s.Save("n", n0.RemoteRev, nil, &old)
	if err != nil || conflict == nil || conflict.Content != old || cur.Content != odd+"<p>一</p>" {
		t.Fatal("应产生冲突副本", conflict, err)
	}

	if err := s.AgentUndo("c1"); !errors.Is(err, ErrChanged) {
		t.Fatal("后面还有改动时不能撤销", err)
	}
	for _, id := range []string{"c3", "c2", "c1"} {
		if err := s.AgentUndo(id); err != nil {
			t.Fatal(id, err)
		}
	}
	n, _ = s.Note("n")
	if n.Title != "题" || n.Content != odd || n.Dirty != 0 || n.Stick || n.Deleted != 1 || n.UpdateTime != 100 {
		t.Errorf("撤销后应与原文一致: %+v", n)
	}
	if n.RemoteRev <= n0.RemoteRev+1 {
		t.Error("撤销正文后编辑器也要能察觉")
	}
	if err := s.AgentUndo("c1"); !errors.Is(err, ErrNoBackup) {
		t.Error("不能重复撤销", err)
	}
	boom := errors.New("x")
	if _, _, err := s.AgentUpdate("c4", "n", func(n *Note, _ string) error { n.Title = "坏"; return boom }); err != boom {
		t.Error(err)
	}
	if _, _, err := s.AgentUpdate("c5", "n", func(n *Note, _ string) error { n.Title, n.Book = "坏", "没有"; return nil }); err != ErrNoBook {
		t.Error(err)
	}
	if n, _ = s.Note("n"); n.Title != "题" {
		t.Error("出错时不应写入")
	}
}

func TestAgentBackupLimitAndEncrypt(t *testing.T) {
	s := open(t)
	remoteNote(t, s, "n", "0", "<p>x</p>")
	remoteNote(t, s, "other", "o", "<p>x</p>")
	if _, _, err := s.AgentUpdate("keep", "other", set("p", "<p>x</p>")); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for i := range 25 {
		id := fmt.Sprint("c", i)
		ids = append(ids, id)
		if _, _, err := s.AgentUpdate(id, "n", set(fmt.Sprint(i+1), "<p>x</p>")); err != nil {
			t.Fatal(err)
		}
	}
	have, err := s.AgentBackupIDs(append(ids, "keep"))
	if err != nil || len(have) != agentKeep+1 || have["c4"] || !have["c5"] || !have["keep"] {
		t.Error(len(have), have, err)
	}
	last, _ := s.LastUSN()
	if _, err := s.ApplyChunk(last, last+1, &vivo.SyncChunk{Notes: []vivo.Note{{GUID: "n", USN: last + 1, Title: "密", Type: 1, Deleted: 1, EncryptType: 1}}}); err != nil {
		t.Fatal(err)
	}
	if have, _ = s.AgentBackupIDs(append(ids, "keep")); len(have) != 1 {
		t.Error("加密后本地不应留有明文备份", have)
	}
}

func TestAgentCreateUndoAndFilter(t *testing.T) {
	s := open(t)
	if _, err := s.db.Exec("INSERT INTO notebooks VALUES('a',1,'甲','-1','',1),('b',1,'乙','a','',2)"); err != nil {
		t.Fatal(err)
	}
	ok := func() error { return nil }
	mk := func(id, book, title, content string) *Note {
		n, err := s.AgentCreate(id, book, title, content, ok)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	na, nb, n0 := mk("1", "a", "甲", "<p>100% 牛奶</p>"), mk("2", "b", "乙", "<p>牛奶</p><vnote-todo><todo-item>x</todo-item></vnote-todo>"), mk("3", "0", "", "<p>散</p>")
	if _, err := s.AgentCreate("4", "x", "", "", ok); err != ErrNoBook {
		t.Error(err)
	}
	// 笔记本还没同步到本地的笔记：界面归入未分类，但排除时按原值也要挡住。
	if _, err := s.db.Exec("UPDATE notes SET book='late' WHERE guid=?", n0.GUID); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		q    AgentQuery
		want []string
	}{
		{AgentQuery{}, []string{na.GUID, nb.GUID, n0.GUID}},
		{AgentQuery{Filter: &BookFilter{Books: []string{"a"}}}, []string{na.GUID}},
		{AgentQuery{Filter: &BookFilter{}}, nil},
		{AgentQuery{Filter: &BookFilter{Books: []string{"0"}}}, []string{n0.GUID}},
		{AgentQuery{Filter: &BookFilter{Except: true}}, []string{na.GUID, nb.GUID, n0.GUID}},
		{AgentQuery{Filter: &BookFilter{Except: true, Books: []string{"a", "late"}}}, []string{nb.GUID}},
		{AgentQuery{Filter: &BookFilter{Except: true, Books: []string{"0"}}}, []string{na.GUID, nb.GUID}},
		{AgentQuery{Terms: []string{"牛奶", "0%"}}, []string{na.GUID}},
		{AgentQuery{Terms: []string{"牛奶"}, Book: "b"}, []string{nb.GUID}},
		{AgentQuery{TodosOnly: true, WithContent: true}, []string{nb.GUID}},
		{AgentQuery{Before: 1}, nil},
	} {
		l, total, err := s.AgentList(c.q)
		if err != nil || total != len(c.want) || len(l) != total {
			t.Errorf("%+v: %d %v", c.q, total, err)
			continue
		}
		got := map[string]bool{}
		for _, n := range l {
			got[n.GUID] = true
			if c.q.Filter != nil {
				raw, _ := s.Note(n.GUID)
				if !c.q.Filter.Allows(raw.Book, n.Book) {
					t.Error("Allows 与查询条件不一致", c.q.Filter, raw.Book)
				}
			}
		}
		for _, g := range c.want {
			if !got[g] {
				t.Errorf("%+v 缺少 %s", c.q, g)
			}
		}
	}
	if m, err := s.AgentCounts(nil); err != nil || m["a"] != 1 || m["b"] != 1 || m["0"] != 1 {
		t.Error(m, err)
	}
	if err := s.AgentUndo("1"); err != nil {
		t.Fatal(err)
	}
	if n, _ := s.Note(na.GUID); n.Deleted != 0 || n.Title != "甲" {
		t.Error("撤销新建应移入最近删除", n)
	}
}
