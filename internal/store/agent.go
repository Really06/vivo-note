package store

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"vivonote/internal/vivo"
)

// 本文件是外部程序（MCP）用到的查询、写入和撤销。权限与范围由调用方判定。

const agentKeep = 20 // 每条笔记保留的外部写入备份份数

var (
	ErrNoBook    = errors.New("笔记本不存在")
	ErrNoBackup  = errors.New("没有可用的备份，无法撤销（每条笔记只保留最近 20 次写入的备份）")
	ErrChanged   = errors.New("笔记在这次写入之后又有改动，不能撤销，以免丢失后来的内容")
	ErrUndoGone  = errors.New("笔记已被永久删除或加密，无法撤销")
	ErrUndoLater = errors.New("笔记正在与云端同步，请稍后再撤销")
)

// Revision 是标题与正文的散列，外部写入时用来确认笔记没有变过。
func Revision(title, content string) string { return hash(title, content)[:16] }

func hash(parts ...string) string {
	h := sha256.New()
	for _, p := range parts {
		fmt.Fprintf(h, "%d:%s", len(p), p)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func stateHash(n *Note) string {
	return hash(n.Title, n.Content, n.Book, fmt.Sprint(n.Stick, n.Deleted))
}

// BookFilter 限定可见的笔记本。Except 为 false 时只开放 Books，否则开放 Books 以外的。
type BookFilter struct {
	Except bool
	Books  []string
}

// Allows 判断笔记本是否可见。raw 是库中记录的值，shown 是显示用的值（笔记本不存在时为未分类）。
// 排除时两个值都看：笔记本信息晚到或刚被删除时，不能因为暂时显示为“未分类”而泄露。
func (f *BookFilter) Allows(raw, shown string) bool {
	if f == nil {
		return true
	}
	in := func(g string) bool {
		for _, b := range f.Books {
			if b == g {
				return true
			}
		}
		return false
	}
	if f.Except {
		return !in(raw) && !in(shown)
	}
	return in(shown)
}

func (f *BookFilter) where() (string, []any) {
	if f == nil {
		return "", nil
	}
	b, _ := json.Marshal(append([]string{}, f.Books...))
	list := "(SELECT value FROM json_each(?))"
	if f.Except {
		return " AND book NOT IN " + list + " AND " + shownBook + " NOT IN " + list, []any{string(b), string(b)}
	}
	return " AND " + shownBook + " IN " + list, []any{string(b)}
}

// AgentQuery 查询正常且未加密的笔记。
type AgentQuery struct {
	Filter        *BookFilter
	Book, Note    string   // 为空表示不限
	Terms         []string // 标题或正文须包含全部关键词
	After, Before int64    // 修改时间，含 After 不含 Before，0 表示不限
	TodosOnly     bool     // 只要含待办的笔记
	WithContent   bool     // 填上 Content
	Limit, Offset int      // Limit 为 0 表示不限
}

// AgentList 按修改时间从新到旧返回笔记（填 Plain）及总数。
func (s *Store) AgentList(q AgentQuery) (out []*Note, total int, err error) {
	where := normalCond + " AND encrypt=0"
	w, args := q.Filter.where()
	where += w
	add := func(cond string, v ...any) { where, args = where+" AND "+cond, append(args, v...) }
	if q.Book != "" {
		add(shownBook+"=?", q.Book)
	}
	if q.Note != "" {
		add("guid=?", q.Note)
	}
	for _, t := range q.Terms {
		p := "%" + likeEscaper.Replace(t) + "%"
		add(`(title LIKE ? ESCAPE '\' OR plain LIKE ? ESCAPE '\')`, p, p)
	}
	if q.After != 0 {
		add("update_time>=?", q.After)
	}
	if q.Before != 0 {
		add("update_time<?", q.Before)
	}
	if q.TodosOnly {
		add("ready AND content LIKE '%<todo-item%'")
	}
	if err = s.db.QueryRow("SELECT count(*) FROM notes WHERE "+where, args...).Scan(&total); err != nil {
		return
	}
	cols := lightCols + ",plain"
	if q.WithContent {
		cols += ",content"
	}
	query := "SELECT " + cols + " FROM notes WHERE " + where + " ORDER BY update_time DESC,guid"
	if q.Limit > 0 {
		query += " LIMIT ? OFFSET ?"
		args = append(args, q.Limit, q.Offset)
	}
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	for rows.Next() {
		n := &Note{}
		dest := append(n.fields(), &n.Plain)
		if q.WithContent {
			dest = append(dest, &n.Content)
		}
		if err := rows.Scan(dest...); err != nil {
			return nil, 0, err
		}
		out = append(out, n)
	}
	return out, total, rows.Err()
}

// AgentCounts 返回范围内各笔记本（含未分类 "0"）的笔记数，不计加密笔记。
func (s *Store) AgentCounts(f *BookFilter) (map[string]int, error) {
	w, args := f.where()
	rows, err := s.db.Query("SELECT "+shownBook+" AS b,count(*) FROM notes WHERE "+normalCond+" AND encrypt=0"+w+" GROUP BY b", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var g string
		var n int
		if err := rows.Scan(&g, &n); err != nil {
			return nil, err
		}
		out[g] = n
	}
	return out, rows.Err()
}

// AgentCreate 新建一条带内容的笔记，id 是调用编号。check 在事务内执行，返回错误则不写入。
func (s *Store) AgentCreate(id, book, title, content string, check func() error) (*Note, error) {
	n := newNote(book)
	err := s.tx(func(tx *sql.Tx) error {
		if ok, err := bookExists(tx, book); err != nil {
			return err
		} else if !ok {
			return ErrNoBook
		}
		if err := check(); err != nil {
			return err
		}
		n.Title = title
		var err error
		if n.Content, err = adoptResources(tx, n.GUID, n.GUID, content); err != nil {
			return err
		}
		n.Rev++
		if err := putNote(tx, n); err != nil {
			return err
		}
		return agentBackup(tx, id, &Note{GUID: n.GUID}, n, true)
	})
	return n, err
}

// AgentUpdate 在一个事务里完成：读取最新的笔记 → fn 核对并修改 → 备份 → 写入。
// fn 只应修改标题、正文、笔记本、置顶、删除状态；shown 是显示用的笔记本。fn 返回错误则什么都不写，且不得调用 Store 的其它方法。
// 标题或正文有变化时 RemoteRev 加一，使编辑器里未保存的旧内容之后走冲突副本。没有实际改动时 changed 为 false。
func (s *Store) AgentUpdate(id, guid string, fn func(n *Note, shown string) error) (n *Note, changed bool, err error) {
	err = s.tx(func(tx *sql.Tx) error {
		if n, err = getNote(tx, guid); err != nil {
			return err
		}
		shown := n.Book
		if ok, err := bookExists(tx, n.Book); err != nil {
			return err
		} else if !ok {
			shown = Unfiled
		}
		before := *n
		if err := fn(n, shown); err != nil {
			return err
		}
		if stateHash(n) == stateHash(&before) {
			return nil
		}
		changed = true
		if n.Book != before.Book {
			if ok, err := bookExists(tx, n.Book); err != nil {
				return err
			} else if !ok {
				return ErrNoBook
			}
		}
		if n.Content != before.Content {
			if n.Content, err = adoptResources(tx, guid, guid, n.Content); err != nil {
				return err
			}
		}
		if n.Title != before.Title || n.Content != before.Content {
			if err := backup(tx, &before); err != nil {
				return err
			}
			n.UpdateTime = now()
		}
		if n.Stick != before.Stick {
			n.StickTime = 0
			if n.Stick {
				n.StickTime = now()
			}
		}
		n.Rev++
		if err := putRemote(tx, n, before); err != nil {
			return err
		}
		return agentBackup(tx, id, &before, n, false)
	})
	if err != nil {
		return nil, false, err
	}
	return n, changed, nil
}

func agentBackup(tx *sql.Tx, id string, b, after *Note, created bool) error {
	if _, err := tx.Exec(`INSERT INTO agent_backups(id,note_guid,time,created,title,content,book,stick,stick_time,deleted,update_time,after)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`, id, b.GUID, now(), created, b.Title, b.Content, b.Book, b.Stick, b.StickTime, b.Deleted,
		b.UpdateTime, stateHash(after)); err != nil {
		return err
	}
	_, err := tx.Exec(`DELETE FROM agent_backups WHERE note_guid=? AND seq NOT IN
		(SELECT seq FROM agent_backups WHERE note_guid=? ORDER BY seq DESC LIMIT ?)`, b.GUID, b.GUID, agentKeep)
	return err
}

// AgentBackupNote 返回一次调用所写的笔记 guid；没有备份时返回 ErrNoBackup。
func (s *Store) AgentBackupNote(id string) (guid string, err error) {
	err = s.db.QueryRow("SELECT note_guid FROM agent_backups WHERE id=?", id).Scan(&guid)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNoBackup
	}
	return
}

// AgentBackupIDs 返回 ids 中仍有备份的部分。
func (s *Store) AgentBackupIDs(ids []string) (map[string]bool, error) {
	out := map[string]bool{}
	if len(ids) == 0 {
		return out, nil
	}
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	have, err := queryStrings(s.db, "SELECT id FROM agent_backups WHERE id IN (?"+strings.Repeat(",?", len(ids)-1)+")", args...)
	for _, id := range have {
		out[id] = true
	}
	return out, err
}

// AgentUndo 撤销一次外部写入，仅当笔记自那以后没有变化。新建的笔记移入最近删除，其余恢复为写入前的值。
func (s *Store) AgentUndo(id string) error {
	return s.tx(func(tx *sql.Tx) error {
		var b Note
		var created bool
		var after string
		err := tx.QueryRow(`SELECT note_guid,created,title,content,book,stick,stick_time,deleted,update_time,after FROM agent_backups WHERE id=?`, id).
			Scan(&b.GUID, &created, &b.Title, &b.Content, &b.Book, &b.Stick, &b.StickTime, &b.Deleted, &b.UpdateTime, &after)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNoBackup
		}
		if err != nil {
			return err
		}
		n, err := getNote(tx, b.GUID)
		if errors.Is(err, ErrNotFound) || err == nil && (n.Deleted == vivo.DeletedExpunged || n.Encrypt != 0) {
			return ErrUndoGone
		}
		if err != nil {
			return err
		}
		if stateHash(n) != after {
			return ErrChanged
		}
		before := *n
		if created {
			n.Deleted = vivo.DeletedTrash
		} else {
			text := n.Title != b.Title || n.Content != b.Content
			if text && (!n.Ready || n.NeedContent()) {
				return ErrUndoLater
			}
			if n.Book != b.Book {
				ok, err := bookExists(tx, b.Book)
				if err != nil {
					return err
				}
				if !ok {
					b.Book = Unfiled
				}
			}
			n.Title, n.Content, n.Book, n.Stick, n.StickTime, n.Deleted = b.Title, b.Content, b.Book, b.Stick, b.StickTime, b.Deleted
			if text {
				n.UpdateTime = now()
				if n.diff()&DirtyText == 0 { // 从未上传过那次写入，等于没改过
					n.UpdateTime = b.UpdateTime
				}
			}
		}
		n.Rev++
		if err := putRemote(tx, n, before); err != nil {
			return err
		}
		_, err = tx.Exec("DELETE FROM agent_backups WHERE id=?", id)
		return err
	})
}
