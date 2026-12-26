package store

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"vivonote/internal/vivo"
)

// Resource 是附件及其本地缓存信息。
type Resource struct {
	vivo.Resource
	Blob string // 缓存文件名
	Src  string
}

const resCols = "guid,note_guid,usn,name,mime,res_key,domain,size,res_type,category,sort,file_id,create_time,update_time,deleted,blob,src"

func (r *Resource) fields() []any {
	return []any{&r.GUID, &r.NoteGUID, &r.USN, &r.Name, &r.Mime, &r.ResourceKey, &r.DomainAddr, &r.ResourceSize, &r.ResType, &r.Category,
		&r.Sort, &r.FileID, &r.CreateTime, &r.UpdateTime, &r.Deleted, &r.Blob, &r.Src}
}

func queryResources(q querier, where string, args ...any) ([]Resource, error) {
	rows, err := q.Query("SELECT "+resCols+" FROM resources WHERE "+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Resource
	for rows.Next() {
		var r Resource
		if err := rows.Scan(r.fields()...); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// getResource 不存在时返回 nil, nil。
func getResource(q querier, guid string) (*Resource, error) {
	rs, err := queryResources(q, "guid=?", guid)
	if err != nil || len(rs) == 0 {
		return nil, err
	}
	return &rs[0], nil
}

func putResource(tx *sql.Tx, r *Resource) error {
	_, err := tx.Exec("INSERT OR REPLACE INTO resources("+resCols+") VALUES(?"+strings.Repeat(",?", strings.Count(resCols, ","))+")", r.fields()...)
	return err
}

// Resource 不存在时返回 ErrNotFound。
func (s *Store) Resource(guid string) (*Resource, error) {
	r, err := getResource(s.db, guid)
	if err == nil && r == nil {
		err = errors.New("附件不存在")
	}
	return r, err
}

// officialName 匹配带资源 guid 的文件名，这种名字全局唯一，可以跨笔记查找。
var officialName = regexp.MustCompile(`_guid\([0-9a-zA-Z]+\)`)

// referenced 返回正文引用的附件（去重，按出现顺序）：先按 guid 属性，再按文件名匹配本笔记的附件，
// 最后按唯一文件名匹配其它笔记的附件（跨笔记粘贴）。
func referenced(q querier, noteGUID, content string) ([]Resource, error) {
	rs := refs(content)
	if len(rs) == 0 {
		return nil, nil
	}
	own, err := queryResources(q, "note_guid=? AND deleted=1 ORDER BY sort,create_time", noteGUID)
	if err != nil {
		return nil, err
	}
	byName := map[string]*Resource{}
	for i := range own {
		if byName[own[i].Name] == nil {
			byName[own[i].Name] = &own[i]
		}
	}
	var out []Resource
	seen := map[string]bool{}
	for _, f := range rs {
		var r *Resource
		if f.guid != "" {
			if r, err = getResource(q, f.guid); err != nil {
				return nil, err
			}
			if r != nil && !isNormal(r.Deleted) {
				r = nil
			}
		}
		if r == nil && f.filename != "" {
			r = byName[f.filename]
			if r == nil && officialName.MatchString(f.filename) {
				l, err := queryResources(q, "name=? AND deleted=1 LIMIT 1", f.filename)
				if err != nil {
					return nil, err
				}
				if len(l) > 0 {
					r = &l[0]
				}
			}
		}
		if r != nil && !seen[r.GUID] {
			seen[r.GUID] = true
			out = append(out, *r)
		}
	}
	return out, nil
}

// firstImage 返回正文中第一张能对应到的图片或涂鸦的资源 guid。
func firstImage(q querier, noteGUID, content string) (string, error) {
	rs, err := referenced(q, noteGUID, content)
	for _, r := range rs {
		if r.Category == 3 || r.Category == 4 {
			return r.GUID, nil
		}
	}
	return "", err
}

// NoteResources 返回笔记的全部未删除附件，以及正文引用的、属于其它笔记的附件。
func (s *Store) NoteResources(n *Note) ([]Resource, error) {
	out, err := queryResources(s.db, "note_guid=? AND deleted=1 ORDER BY sort,create_time", n.GUID)
	if err != nil {
		return nil, err
	}
	rs, err := referenced(s.db, n.GUID, n.Content)
	for _, r := range rs {
		if r.NoteGUID != n.GUID {
			out = append(out, r)
		}
	}
	return out, err
}

// AddImage 登记一张已写入缓存（文件名 = guid）的新图片，等待上传。
func (s *Store) AddImage(noteGUID, guid, name, mime string, size int64) error {
	return s.tx(func(tx *sql.Tx) error {
		n, err := getNote(tx, noteGUID)
		if err != nil {
			return err
		}
		if n.Type != 1 || n.Encrypt != 0 {
			return ErrReadOnly
		}
		t := now()
		return putResource(tx, &Resource{Blob: guid, Resource: vivo.Resource{GUID: guid, NoteGUID: noteGUID, Name: name, Mime: mime,
			ResourceSize: size, ResType: 1, Category: 3, CreateTime: t, UpdateTime: t, Deleted: vivo.DeletedNormal}})
	})
}

// AddTable 登记一张新表格。表格文字就在正文里，这条记录没有对应的文件，随正文一起提交。
func (s *Store) AddTable(noteGUID, guid, name string) error {
	return s.tx(func(tx *sql.Tx) error {
		n, err := getNote(tx, noteGUID)
		if err != nil {
			return err
		}
		if n.Type != 1 || n.Encrypt != 0 {
			return ErrReadOnly
		}
		t := now()
		return putResource(tx, &Resource{Blob: guid, Resource: vivo.Resource{GUID: guid, NoteGUID: noteGUID, Name: name, Mime: "table",
			ResourceKey: guid, DomainAddr: "table", FileID: "table", ResType: 2, Category: CategoryTable, CreateTime: t, UpdateTime: t, Deleted: vivo.DeletedNormal}})
	})
}

// CategoryTable 是表格资源的类别。
const CategoryTable = 9

// UnsentResources 返回笔记正文引用的、还没有提交到服务端的附件。
func (s *Store) UnsentResources(n *Note) ([]Resource, error) {
	rs, err := referenced(s.db, n.GUID, n.Content)
	var out []Resource
	for _, r := range rs {
		if r.USN == 0 {
			out = append(out, r)
		}
	}
	return out, err
}

// SetUploaded 记录文件上传结果，之后重试推送时不必重传。
func (s *Store) SetUploaded(guid string, up *vivo.Resource) error {
	return s.tx(func(tx *sql.Tx) error {
		r, err := getResource(tx, guid)
		if err != nil || r == nil {
			return err
		}
		r.ResourceKey, r.DomainAddr, r.FileID, r.ResourceSize = up.ResourceKey, up.DomainAddr, up.FileID, up.ResourceSize
		r.Mime, r.ResType, r.Category = up.Mime, up.ResType, up.Category
		return putResource(tx, r)
	})
}

// adoptResources 让正文引用的附件都归 noteGUID 所有：属于其它笔记的附件复制一条记录（名称不变、共用文件）。
// 按文件名引用的正文不变，带 guid 属性的改写为新 guid。from 是正文原来所在的笔记。
func adoptResources(tx *sql.Tx, noteGUID, from, content string) (string, error) {
	rs, err := referenced(tx, from, content)
	if err != nil {
		return "", err
	}
	for _, r := range rs {
		if r.NoteGUID == noteGUID {
			continue
		}
		mine, err := queryResources(tx, "note_guid=? AND src=?", noteGUID, r.GUID)
		if err != nil {
			return "", err
		}
		if len(mine) == 0 {
			c := r
			c.GUID, c.NoteGUID, c.USN, c.Src = NewGUID(), noteGUID, 0, r.GUID
			c.CreateTime = now()
			c.UpdateTime = c.CreateTime
			if r.ResourceKey == r.GUID { // 表格等资源以自身 guid 为 key
				c.ResourceKey = c.GUID
			}
			if err := putResource(tx, &c); err != nil {
				return "", err
			}
			mine = append(mine, c)
		}
		content = strings.ReplaceAll(content, `guid="`+r.GUID+`"`, `guid="`+mine[0].GUID+`"`)
	}
	return content, nil
}

func (s *Store) blobPath(blob string, thumb bool) string {
	if thumb {
		blob += "_thumb"
	}
	return filepath.Join(s.resDir, filepath.Base(blob))
}

// ReadBlob 读取缓存文件。
func (s *Store) ReadBlob(blob string, thumb bool) ([]byte, error) {
	return os.ReadFile(s.blobPath(blob, thumb))
}

// WriteBlob 原子写入缓存文件。
func (s *Store) WriteBlob(blob string, thumb bool, data []byte) error {
	f, err := os.CreateTemp(s.resDir, "tmp-*")
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err == nil {
		err = os.Rename(f.Name(), s.blobPath(blob, thumb))
	}
	if err != nil {
		os.Remove(f.Name())
	}
	return err
}

// Sizes 返回笔记库和附件缓存占用的字节数。
func (s *Store) Sizes() (db, cache int64) {
	for _, suffix := range []string{"", "-wal"} {
		if fi, err := os.Stat(filepath.Join(filepath.Dir(s.resDir), "notes.db"+suffix)); err == nil {
			db += fi.Size()
		}
	}
	entries, _ := os.ReadDir(s.resDir)
	for _, e := range entries {
		if fi, err := e.Info(); err == nil {
			cache += fi.Size()
		}
	}
	return
}

// ClearCache 删除可以重新下载的附件缓存，返回释放的字节数。还没上传到云端的文件保留。
func (s *Store) ClearCache() (freed int64, err error) {
	keep := map[string]bool{}
	blobs, err := queryStrings(s.db, "SELECT blob FROM resources WHERE res_key=''")
	if err != nil {
		return 0, err
	}
	for _, b := range blobs {
		keep[filepath.Base(b)] = true
	}
	known := map[string]bool{}
	if blobs, err = queryStrings(s.db, "SELECT blob FROM resources WHERE res_key<>''"); err != nil {
		return 0, err
	}
	for _, b := range blobs {
		known[filepath.Base(b)] = true
	}
	entries, err := os.ReadDir(s.resDir)
	if err != nil {
		return 0, err
	}
	for _, e := range entries {
		name := strings.TrimSuffix(e.Name(), "_thumb")
		if keep[name] || !known[name] { // 库中没有记录的可能是正在写入的新图片，不动
			continue
		}
		fi, err := e.Info()
		if err != nil {
			continue
		}
		if os.Remove(filepath.Join(s.resDir, e.Name())) == nil {
			freed += fi.Size()
		}
	}
	return freed, nil
}
