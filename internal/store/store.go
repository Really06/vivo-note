// Package store 是本地笔记库（SQLite）以及附件缓存目录。
//
// 每条笔记同时保存当前值和 Base*（上次与服务端一致时的值），两者之差就是待推送的改动。
// 所有写操作都在一个互斥的立即事务里完成“读出整行 → 修改 → 写回”，界面与同步引擎可并发调用。
package store

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"

	"vivonote/internal/vivo"
)

var (
	ErrNotFound     = errors.New("笔记不存在")
	ErrReadOnly     = errors.New("该笔记只读，不能编辑")
	ErrNotReady     = errors.New("笔记正文尚未下载完成")
	ErrOtherAccount = errors.New("本地笔记属于另一个账号")
)

// Unfiled 是“未分类”的笔记本 guid。
const Unfiled = "0"

// Dirty 的各个位：哪些字段有未推送的改动。
const (
	DirtyTitle = 1 << iota
	DirtyContent
	DirtyBook
	DirtyStick
	DirtyDeleted
	DirtyNew // 服务端还没有这条笔记
	DirtyBg  // 底色

	DirtyText = DirtyTitle | DirtyContent
)

// migrations[i] 把库从版本 i 升到 i+1，全部在一个事务里执行。已发布的条目不能再改。
var migrations = []string{schemaInit, schemaAgent, schemaBg, schemaHistory}

const schemaInit = `
CREATE TABLE meta (key TEXT PRIMARY KEY, value TEXT NOT NULL);
CREATE TABLE notebooks (
	guid TEXT PRIMARY KEY, usn INTEGER NOT NULL, name TEXT NOT NULL, parent TEXT NOT NULL,
	color TEXT NOT NULL, sort INTEGER NOT NULL -- 服务端可能给小数，SQLite 会按 REAL 原样保存
);
CREATE TABLE notes (
	guid TEXT PRIMARY KEY,
	title TEXT NOT NULL, content TEXT NOT NULL, book TEXT NOT NULL,
	stick INTEGER NOT NULL, stick_time INTEGER NOT NULL, deleted INTEGER NOT NULL,
	base_title TEXT NOT NULL, base_content TEXT NOT NULL, base_book TEXT NOT NULL,
	base_stick INTEGER NOT NULL, base_deleted INTEGER NOT NULL,
	usn INTEGER NOT NULL,          -- 已知的服务端最新序号，0 = 从未上传
	base_usn INTEGER NOT NULL,     -- base_content 对应的序号，与 usn 不同表示正文待下载
	remote_title TEXT NOT NULL, remote_digest TEXT NOT NULL, -- 最近一次拉取到的值
	sent INTEGER NOT NULL, sent_title TEXT NOT NULL, sent_content TEXT NOT NULL, -- 已发出但结果未确认的推送
	create_time INTEGER NOT NULL, update_time INTEGER NOT NULL,
	type INTEGER NOT NULL, encrypt INTEGER NOT NULL, bg_color TEXT NOT NULL, paper TEXT NOT NULL,
	ready INTEGER NOT NULL, 
	remote_rev INTEGER NOT NULL,   -- 同步用远端版本替换本地标题或正文的次数

	dirty INTEGER NOT NULL, rev INTEGER NOT NULL, blank INTEGER NOT NULL,
	digest TEXT NOT NULL, plain TEXT NOT NULL, thumb TEXT NOT NULL
);
CREATE INDEX notes_book ON notes(book);
CREATE TABLE resources (
	guid TEXT PRIMARY KEY, note_guid TEXT NOT NULL, usn INTEGER NOT NULL, -- usn 0 = 从未提交
	name TEXT NOT NULL, mime TEXT NOT NULL, res_key TEXT NOT NULL, domain TEXT NOT NULL,
	size INTEGER NOT NULL, res_type INTEGER NOT NULL, category INTEGER NOT NULL, sort INTEGER NOT NULL,
	file_id TEXT NOT NULL, create_time INTEGER NOT NULL, update_time INTEGER NOT NULL, deleted INTEGER NOT NULL,
	blob TEXT NOT NULL,            -- 缓存文件名（冲突副本与原笔记共用文件）
	src TEXT NOT NULL              -- 冲突副本中：对应的原资源 guid
);
CREATE INDEX resources_note ON resources(note_guid);
CREATE TABLE backups (guid TEXT PRIMARY KEY, title TEXT NOT NULL, content TEXT NOT NULL, time INTEGER NOT NULL);
`

// agent_backups 是外部程序（MCP）每次写入前的原值，id 即调用编号；after 是写入后状态的散列，用于判断之后是否又有改动。
const schemaAgent = `
CREATE TABLE agent_backups (
	seq INTEGER PRIMARY KEY AUTOINCREMENT, id TEXT NOT NULL UNIQUE, note_guid TEXT NOT NULL, time INTEGER NOT NULL,
	created INTEGER NOT NULL, -- 1 = 该次调用新建了笔记，其余原值无意义
	title TEXT NOT NULL, content TEXT NOT NULL, book TEXT NOT NULL,
	stick INTEGER NOT NULL, stick_time INTEGER NOT NULL, deleted INTEGER NOT NULL, update_time INTEGER NOT NULL,
	after TEXT NOT NULL
);
CREATE INDEX agent_backups_note ON agent_backups(note_guid, seq);
`

// 底色可在本机修改，需要记录服务端的原值。
const schemaBg = `
ALTER TABLE notes ADD COLUMN base_bg TEXT NOT NULL DEFAULT '';
UPDATE notes SET base_bg=bg_color;
`

// Note 是 notes 表的一行。
type Note struct {
	GUID                      string
	Title, Content, Book      string
	Stick                     bool
	StickTime                 int64
	Deleted                   int
	BaseTitle, BaseContent    string
	BaseBook                  string
	BaseStick                 bool
	BaseDeleted               int
	USN, BaseUSN              int64
	RemoteTitle, RemoteDigest string
	Sent                      bool
	SentTitle, SentContent    string
	CreateTime, UpdateTime    int64
	Type, Encrypt             int
	BgColor, Paper            string
	Ready                     bool
	RemoteRev                 int64
	Dirty                     int
	Rev                       int64
	Blank                     bool
	Digest, Plain, Thumb      string
	BaseBg                    string
}

const noteCols = `guid,title,content,book,stick,stick_time,deleted,
	base_title,base_content,base_book,base_stick,base_deleted,usn,base_usn,remote_title,remote_digest,
	sent,sent_title,sent_content,create_time,update_time,type,encrypt,bg_color,paper,ready,remote_rev,
	dirty,rev,blank,digest,plain,thumb,base_bg`

// 列表用：不读出正文等大字段。
var lightCols = strings.NewReplacer("title,content,book,", "title,'',"+shownBook+",", "base_content,", "'',", "sent_content,", "'',", "plain,", "'',").Replace(noteCols)

// shownBook 是显示用的笔记本：笔记本不存在时归入“未分类”。
const shownBook = "CASE WHEN book IN (SELECT guid FROM notebooks) THEN book ELSE '0' END"

func (n *Note) fields() []any {
	return []any{&n.GUID, &n.Title, &n.Content, &n.Book, &n.Stick, &n.StickTime, &n.Deleted,
		&n.BaseTitle, &n.BaseContent, &n.BaseBook, &n.BaseStick, &n.BaseDeleted, &n.USN, &n.BaseUSN, &n.RemoteTitle, &n.RemoteDigest,
		&n.Sent, &n.SentTitle, &n.SentContent, &n.CreateTime, &n.UpdateTime, &n.Type, &n.Encrypt, &n.BgColor, &n.Paper, &n.Ready, &n.RemoteRev,
		&n.Dirty, &n.Rev, &n.Blank, &n.Digest, &n.Plain, &n.Thumb, &n.BaseBg}
}

// IsNew 表示服务端还没有这条笔记。
func (n *Note) IsNew() bool { return n.USN == 0 }

// NeedContent 表示服务端有更新的正文尚未下载。
func (n *Note) NeedContent() bool { return n.USN != n.BaseUSN }

// Pending 表示有需要上传的改动；空白的新笔记不算。
func (n *Note) Pending() bool { return n.Dirty != 0 && !(n.IsNew() && n.Blank) }

func (n *Note) diff() int {
	d := 0
	set := func(b bool, bit int) {
		if b {
			d |= bit
		}
	}
	set(n.Title != n.BaseTitle, DirtyTitle)
	set(!sameHTML(n.Content, n.BaseContent), DirtyContent)
	set(n.Book != n.BaseBook, DirtyBook)
	set(n.Stick != n.BaseStick, DirtyStick)
	set(n.Deleted != n.BaseDeleted, DirtyDeleted)
	set(n.IsNew(), DirtyNew)
	set(n.BgColor != n.BaseBg, DirtyBg)
	return d
}

type Store struct {
	db     *sql.DB
	resDir string
	mu     sync.Mutex // 写事务互斥
}

// Open 打开（必要时创建）dir 下的 notes.db 与 res/。
func Open(dir string) (*Store, error) {
	resDir := filepath.Join(dir, "res")
	if err := os.MkdirAll(resDir, 0o700); err != nil {
		return nil, err
	}
	p := strings.NewReplacer("%", "%25", "#", "%23", "?", "%3f").Replace(filepath.ToSlash(filepath.Join(dir, "notes.db")))
	db, err := sql.Open("sqlite", "file:"+p+"?_txlock=immediate&_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(4)
	s := &Store{db: db, resDir: resDir}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) migrate() error {
	return s.tx(func(tx *sql.Tx) error {
		var v int
		if err := tx.QueryRow("PRAGMA user_version").Scan(&v); err != nil {
			return err
		}
		if v < 0 || v > len(migrations) {
			return fmt.Errorf("本地库版本 %d 不受支持，请升级程序", v)
		}
		for ; v < len(migrations); v++ {
			if _, err := tx.Exec(migrations[v] + fmt.Sprintf("PRAGMA user_version=%d;", v+1)); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) tx(fn func(*sql.Tx) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// querier 由 *sql.DB 和 *sql.Tx 实现。
type querier interface {
	Query(string, ...any) (*sql.Rows, error)
	QueryRow(string, ...any) *sql.Row
}

func getMeta(q querier, key string) (string, error) {
	var v string
	err := q.QueryRow("SELECT value FROM meta WHERE key=?", key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return v, err
}

func setMeta(tx *sql.Tx, key, v string) error {
	_, err := tx.Exec("INSERT OR REPLACE INTO meta(key,value) VALUES(?,?)", key, v)
	return err
}

func getMetaInt(q querier, key string) (int64, error) {
	v, err := getMeta(q, key)
	if err != nil || v == "" {
		return 0, err
	}
	return strconv.ParseInt(v, 10, 64)
}

// MetaInt 读取整数型元数据，不存在时为 0。
func (s *Store) MetaInt(key string) (int64, error) { return getMetaInt(s.db, key) }

func (s *Store) SetMetaInt(key string, v int64) error {
	return s.tx(func(tx *sql.Tx) error { return setMeta(tx, key, strconv.FormatInt(v, 10)) })
}

// LastUSN 是已完整拉取到的服务端序号。
func (s *Store) LastUSN() (int64, error) { return s.MetaInt("lastUSN") }

// BindAccount 把本地库与账号绑定（只存散列）。库已属于另一个账号时返回 ErrOtherAccount，此时不得用该库同步。
func (s *Store) BindAccount(id string) error {
	h := sha256.Sum256([]byte("vivonote:" + id))
	sum := hex.EncodeToString(h[:])
	return s.tx(func(tx *sql.Tx) error {
		old, err := getMeta(tx, "account")
		if err != nil {
			return err
		}
		if old != "" && old != sum {
			return ErrOtherAccount
		}
		return setMeta(tx, "account", sum)
	})
}

func getNote(q querier, guid string) (*Note, error) {
	n := &Note{}
	err := q.QueryRow("SELECT "+noteCols+" FROM notes WHERE guid=?", guid).Scan(n.fields()...)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return n, nil
}

var putNoteSQL = "INSERT OR REPLACE INTO notes(" + noteCols + ") VALUES(?" + strings.Repeat(",?", strings.Count(noteCols, ",")) + ")"

// putNote 重算派生列后写回整行。
func putNote(tx *sql.Tx, n *Note) error {
	n.Dirty = n.diff()
	if n.Ready {
		n.Plain = PlainText(n.Content)
		n.Digest = Digest(n.Content)
		var err error
		if n.Thumb, err = firstImage(tx, n.GUID, n.Content); err != nil {
			return err
		}
		n.Blank = n.Title == "" && isBlank(n.Content)
	} else {
		n.Plain, n.Digest, n.Thumb, n.Blank = n.RemoteDigest, n.RemoteDigest, "", false
	}
	_, err := tx.Exec(putNoteSQL, n.fields()...)
	return err
}

// Note 读取整行；不存在返回 ErrNotFound。
func (s *Store) Note(guid string) (*Note, error) { return getNote(s.db, guid) }

func NewGUID() string {
	b := make([]byte, 16)
	rand.Read(b)
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return hex.EncodeToString(b)
}

func now() int64 { return time.Now().UnixMilli() }

func queryStrings(q querier, query string, args ...any) ([]string, error) {
	rows, err := q.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func isNormal(deleted int) bool { return deleted == vivo.DeletedNormal }
