package store

import (
	"database/sql"
	"errors"
	"strings"
	"unicode/utf8"

	"vivonote/internal/vivo"
)

const conflictSuffix = "（电脑冲突副本）"

type Notebook struct {
	GUID, Name, Parent, Color string
	Sort                      float64
	Count                     int
}

// 笔记本已不存在的笔记归入“未分类”。
const (
	normalCond  = "deleted=1"
	unfiledCond = "deleted=1 AND book NOT IN (SELECT guid FROM notebooks)"
)

// Notebooks 返回全部笔记本及 全部/未分类/回收站 的数量。
func (s *Store) Notebooks() (books []Notebook, all, unfiled, trash int, err error) {
	err = s.db.QueryRow(`SELECT (SELECT count(*) FROM notes WHERE `+normalCond+`),
		(SELECT count(*) FROM notes WHERE `+unfiledCond+`), (SELECT count(*) FROM notes WHERE deleted=0)`).Scan(&all, &unfiled, &trash)
	if err != nil {
		return
	}
	rows, err := s.db.Query(`SELECT guid,name,parent,color,sort,
		(SELECT count(*) FROM notes WHERE book=b.guid AND deleted=1) FROM notebooks b ORDER BY sort,name`)
	if err != nil {
		return
	}
	defer rows.Close()
	for rows.Next() {
		var b Notebook
		if err = rows.Scan(&b.GUID, &b.Name, &b.Parent, &b.Color, &b.Sort, &b.Count); err != nil {
			return
		}
		books = append(books, b)
	}
	err = rows.Err()
	return
}

type Query struct {
	Scope    string // all unfiled trash book
	Book     string
	Text     string
	ByCreate bool
}

var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// List 返回笔记列表（不含正文），置顶在前。带关键词时填上 Plain，供 Snippet 取命中处的文字。
func (s *Store) List(q Query) ([]*Note, error) {
	var where string
	var args []any
	switch q.Scope {
	case "all":
		where = normalCond
	case "unfiled":
		where = unfiledCond
	case "trash":
		where = "deleted=0"
	case "book":
		where, args = normalCond+" AND book=?", []any{q.Book}
	default:
		return nil, errors.New("未知的列表范围")
	}
	cols := lightCols
	if t := strings.TrimSpace(q.Text); t != "" {
		cols += ",plain"
		p := "%" + likeEscaper.Replace(t) + "%"
		where += ` AND (title LIKE ? ESCAPE '\' OR plain LIKE ? ESCAPE '\')`
		args = append(args, p, p)
	}
	order := "update_time"
	if q.ByCreate {
		order = "create_time"
	}
	rows, err := s.db.Query("SELECT "+cols+" FROM notes WHERE "+where+" ORDER BY stick DESC,"+order+" DESC,guid", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Note
	for rows.Next() {
		n := &Note{}
		dest := n.fields()
		if cols != lightCols {
			dest = append(dest, &n.Plain)
		}
		if err := rows.Scan(dest...); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

const (
	snippetLen    = 60 // 摘录总字数
	snippetBefore = 10 // 命中处之前保留的字数，列表一行很短，太多会把关键词挤出去
	snippetSkip   = 40 // 命中在开头这么多字以内时，普通摘要里已经能看到
)

// Snippet 摘录 plain 中首个命中处前后的文字；没有命中或命中就在开头时返回空串。
func Snippet(plain, query string) string {
	query = strings.TrimSpace(query)
	if query == "" {
		return ""
	}
	at := strings.Index(asciiLower(plain), asciiLower(query))
	if at < 0 {
		return ""
	}
	r := []rune(plain)
	hit, end := utf8.RuneCountInString(plain[:at]), utf8.RuneCountInString(plain[:at+len(query)])
	if end <= snippetSkip {
		return ""
	}
	from := max(0, hit-snippetBefore)
	return strings.Join(strings.Fields(string(r[from:min(len(r), max(end, from+snippetLen))])), " ")
}

// asciiLower 只转换 ASCII 字母，与 SQLite 的 LIKE 一致，且不改变字节位置。
func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if 'A' <= c && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}

// PendingCount 是有待上传改动的笔记数。
func (s *Store) PendingCount() (n int, err error) {
	err = s.db.QueryRow("SELECT count(*) FROM notes WHERE dirty<>0 AND deleted>=0 AND NOT (usn=0 AND blank AND deleted=1)").Scan(&n)
	return
}

func bookExists(q querier, guid string) (ok bool, err error) {
	if guid == Unfiled {
		return true, nil
	}
	err = q.QueryRow("SELECT EXISTS(SELECT 1 FROM notebooks WHERE guid=?)", guid).Scan(&ok)
	return
}

// DisplayBook 返回界面显示用的笔记本 guid：笔记本不存在时归入“未分类”。
func (s *Store) DisplayBook(n *Note) (string, error) {
	if ok, err := bookExists(s.db, n.Book); err != nil || ok {
		return n.Book, err
	}
	return Unfiled, nil
}

func newNote(book string) *Note {
	t := now()
	return &Note{GUID: NewGUID(), Book: book, CreateTime: t, UpdateTime: t, Type: 1, BgColor: "101", Paper: "0", Ready: true,
		Deleted: vivo.DeletedNormal, BaseDeleted: vivo.DeletedNormal, BaseBook: Unfiled}
}

// Create 新建空白笔记，只写本地。
func (s *Store) Create(book string) (*Note, error) {
	if book == "" {
		book = Unfiled
	}
	n := newNote(book)
	return n, s.tx(func(tx *sql.Tx) error {
		if ok, err := bookExists(tx, book); err != nil {
			return err
		} else if !ok {
			return errors.New("笔记本不存在")
		}
		return putNote(tx, n)
	})
}

// Text 是一份标题和正文。
type Text struct{ Title, Content string }

// Save 保存标题和（或）正文，nil 表示不改；与库中相同则什么都不做。
// remoteRev 是界面载入时的 RemoteRev：与库中不符（编辑期间同步换成了远端版本），或笔记已被远端删除时，
// 不动原笔记，把提交内容另存为冲突副本 conflict。changed 表示是否真的写入。
func (s *Store) Save(guid string, remoteRev int64, title, content *string) (n, conflict *Note, changed bool, err error) {
	err = s.tx(func(tx *sql.Tx) error {
		if n, err = getNote(tx, guid); err != nil {
			return err
		}
		gone := !isNormal(n.Deleted) && !isNormal(n.BaseDeleted)
		stale := gone || remoteRev != n.RemoteRev
		if content != nil && !stale {
			c, err := adoptResources(tx, guid, guid, *content)
			if err != nil {
				return err
			}
			content = &c
		}
		t := Text{n.Title, n.Content}
		newTitle := title != nil && *title != n.Title
		newContent := content != nil && !sameHTML(*content, n.Content)
		if newTitle {
			t.Title = *title
		}
		if newContent {
			t.Content = *content
		}
		// 先于只读检查：编辑期间笔记被远端加密时，已输入的内容也要留住。
		if n.Type == 1 && stale && (newTitle || newContent) {
			changed = true
			conflict, err = copyAside(tx, n, t)
			return err
		}
		if n.Type != 1 || n.Encrypt != 0 {
			return ErrReadOnly
		}
		if !n.Ready {
			return ErrNotReady
		}
		if !newTitle && !newContent {
			return nil
		}
		changed = true
		if err := backup(tx, n); err != nil {
			return err
		}
		n.Title, n.Content = t.Title, t.Content
		n.UpdateTime = now()
		n.Rev++
		return putNote(tx, n)
	})
	if err != nil {
		return nil, nil, false, err
	}
	return n, conflict, changed, nil
}

func conflictTitle(t string) string {
	if strings.HasSuffix(t, conflictSuffix) {
		return t
	}
	return t + conflictSuffix
}

// copyAside 把 t 另存为一条新笔记，不改动 n。
func copyAside(tx *sql.Tx, n *Note, t Text) (*Note, error) {
	c := newNote(n.Book)
	c.BgColor, c.Paper = n.BgColor, n.Paper
	c.Title = conflictTitle(t.Title)
	var err error
	if c.Content, err = adoptResources(tx, c.GUID, n.GUID, t.Content); err != nil {
		return nil, err
	}
	if ok, err := bookExists(tx, c.Book); err != nil {
		return nil, err
	} else if !ok {
		c.Book = Unfiled
	}
	return c, putNote(tx, c)
}

// backup 在首次改动某笔记前保留原始内容。
func backup(tx *sql.Tx, n *Note) error {
	if n.IsNew() {
		return nil
	}
	_, err := tx.Exec("INSERT OR IGNORE INTO backups(guid,title,content,time) VALUES(?,?,?,?)", n.GUID, n.BaseTitle, n.BaseContent, now())
	return err
}

func (s *Store) edit(guid string, fn func(*sql.Tx, *Note) error) error {
	return s.tx(func(tx *sql.Tx) error {
		n, err := getNote(tx, guid)
		if err != nil {
			return err
		}
		if n.Deleted == vivo.DeletedExpunged {
			return ErrNotFound
		}
		if err := fn(tx, n); err != nil {
			return err
		}
		n.Rev++
		return putNote(tx, n)
	})
}

// Trash 移入回收站。从未上传过的笔记直接从本地删除。
func (s *Store) Trash(guid string) error {
	return s.tx(func(tx *sql.Tx) error {
		n, err := getNote(tx, guid)
		if err != nil {
			return err
		}
		if n.IsNew() && !n.Sent && n.Blank { // 有内容的照常进回收站，才能撤销
			return dropNote(tx, guid)
		}
		if n.Deleted == vivo.DeletedNormal {
			n.Deleted = vivo.DeletedTrash
			n.Rev++
		}
		return putNote(tx, n)
	})
}

func dropNote(tx *sql.Tx, guid string) error {
	if _, err := tx.Exec("DELETE FROM resources WHERE note_guid=? AND usn=0", guid); err != nil {
		return err
	}
	_, err := tx.Exec("DELETE FROM notes WHERE guid=?", guid)
	return err
}

func (s *Store) Restore(guid string) error {
	return s.edit(guid, func(_ *sql.Tx, n *Note) error {
		n.Deleted = vivo.DeletedNormal
		return nil
	})
}

func (s *Store) Move(guid, book string) error {
	if book == "" {
		book = Unfiled
	}
	return s.edit(guid, func(tx *sql.Tx, n *Note) error {
		if ok, err := bookExists(tx, book); err != nil {
			return err
		} else if !ok {
			return errors.New("笔记本不存在")
		}
		n.Book = book
		return nil
	})
}

// SetBgColor 更换笔记底色，color 为官方编号。
func (s *Store) SetBgColor(guid, color string) error {
	return s.edit(guid, func(_ *sql.Tx, n *Note) error {
		n.BgColor = color
		return nil
	})
}

func (s *Store) SetStick(guid string, on bool) error {
	return s.edit(guid, func(_ *sql.Tx, n *Note) error {
		if n.Stick != on {
			n.Stick, n.StickTime = on, 0
			if on {
				n.StickTime = now()
			}
		}
		return nil
	})
}
