package store

import (
	"database/sql"
	"errors"
	"testing"

	"vivonote/internal/vivo"
)

func TestEditContent(t *testing.T) {
	s := open(t)
	put := func(guid, content string, fn func(n *Note)) {
		n := &Note{GUID: guid, Title: "题", BaseTitle: "题", Content: content, BaseContent: content, Book: Unfiled, BaseBook: Unfiled, Type: 1, Ready: true,
			USN: 5, BaseUSN: 5, Deleted: vivo.DeletedNormal, BaseDeleted: vivo.DeletedNormal, UpdateTime: 100}
		if fn != nil {
			fn(n)
		}
		if err := s.tx(func(tx *sql.Tx) error { return putNote(tx, n) }); err != nil {
			t.Fatal(err)
		}
	}
	to := func(v string) func(string) (string, error) { return func(string) (string, error) { return v, nil } }
	put("n", "原", nil)

	boom := errors.New("x")
	if changed, err := s.EditContent("n", func(c string) (string, error) { return c + "改", boom }); changed || err != boom {
		t.Error(changed, err)
	}
	if changed, err := s.EditContent("n", to("原")); changed || err != nil {
		t.Error(changed, err)
	}
	if n, _ := s.Note("n"); n.Rev != 0 || n.RemoteRev != 0 || n.UpdateTime != 100 || n.Content != "原" {
		t.Errorf("未改动却写入: %+v", n)
	}
	for _, v := range []string{"一", "二"} {
		if changed, err := s.EditContent("n", to(v)); !changed || err != nil {
			t.Fatal(changed, err)
		}
	}
	n, _ := s.Note("n")
	if n.Content != "二" || n.RemoteRev != 2 || n.Rev != 2 || n.Dirty != DirtyContent || n.UpdateTime == 100 || n.Plain != "二" {
		t.Errorf("%+v", n)
	}
	var kept string
	if err := s.db.QueryRow("SELECT content FROM backups WHERE guid='n'").Scan(&kept); err != nil || kept != "原" {
		t.Errorf("首次改动前应备份原文: %q %v", kept, err)
	}

	for guid, c := range map[string]struct {
		set  func(n *Note)
		want error
	}{
		"trash":   {func(n *Note) { n.Deleted = vivo.DeletedTrash }, ErrNotFound},
		"type":    {func(n *Note) { n.Type = 100 }, ErrReadOnly},
		"encrypt": {func(n *Note) { n.Encrypt = 1 }, ErrReadOnly},
		"wait":    {func(n *Note) { n.Ready = false }, ErrNotReady},
		"newer":   {func(n *Note) { n.USN = 6 }, ErrUpdating},
	} {
		put(guid, "原", c.set)
		if changed, err := s.EditContent(guid, to("改")); changed || err != c.want {
			t.Errorf("%s: %v %v", guid, changed, err)
		}
	}
}
