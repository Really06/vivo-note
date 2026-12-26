// Package fakevivo 是测试用的内存假服务端，按 docs/API.md 模拟 USN 同步模型。
package fakevivo

import (
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"sort"
	"sync"

	"vivonote/internal/vivo"
)

type note struct {
	vivo.Note
	content string
}

type Server struct {
	mu        sync.Mutex
	count     int64
	notes     map[string]*note
	books     map[string]*vivo.NoteBook
	res       map[string]*vivo.Resource
	Files     map[string][]byte         // resourceKey -> 内容
	Versions  map[string][]vivo.Version // 笔记 -> 历史版本，新的在前
	ChunkSize int                       // 非零时限制每页条数

	// Hook 在每次调用前执行（不持锁），返回错误则该调用失败。After 在写入成功后执行，返回错误模拟“已写入但没收到响应”。
	Hook  func(op, guid string) error
	After func(op, guid string) error
	Calls map[string]int
}

func New() *Server {
	return &Server{notes: map[string]*note{}, books: map[string]*vivo.NoteBook{}, res: map[string]*vivo.Resource{},
		Files: map[string][]byte{}, Versions: map[string][]vivo.Version{}, Calls: map[string]int{}}
}

// NetErr 是模拟的断网错误。
var NetErr error = &net.OpError{Op: "dial", Err: errors.New("offline")}

func Unauthorized() error { return &vivo.APIError{Path: "fake", Code: vivo.CodeUnauthorized} }

func (s *Server) begin(ctx context.Context, op, guid string) error {
	s.mu.Lock()
	s.Calls[op]++
	h := s.Hook
	s.mu.Unlock()
	if h != nil {
		if err := h(op, guid); err != nil {
			return err
		}
	}
	return ctx.Err()
}

func (s *Server) after(op, guid string) error {
	if s.After != nil {
		return s.After(op, guid)
	}
	return nil
}

func (s *Server) CallCount(op string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.Calls[op]
}

func (s *Server) next() int64 { s.count++; return s.count }

// ---- 模拟手机端操作 ----

func (s *Server) PutBook(guid, name string) { s.PutChildBook(guid, name, name, "-1", 1) }

// PutChildBook 新建笔记本，full 是带路径的完整名。
func (s *Server) PutChildBook(guid, name, full, parent string, sort float64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.books[guid] = &vivo.NoteBook{GUID: guid, Name: full, NameNew: name, ParentGUID: parent, Sort: sort, Deleted: 1, USN: s.next()}
}

// Book 返回笔记本副本，不存在或已删除时 ok 为假。
func (s *Server) Book(guid string) (b vivo.NoteBook, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if x := s.books[guid]; x != nil && x.Deleted == 1 {
		return *x, true
	}
	return
}

// Put 新建或修改笔记的标题和正文。
func (s *Server) Put(guid, title, content string) {
	s.Edit(guid, func(n *vivo.Note, c *string) {
		n.Title, *c = title, content
		n.ContentDigest = "摘要"
		if content == "" {
			n.ContentDigest = ""
		}
	})
}

func (s *Server) Edit(guid string, fn func(n *vivo.Note, content *string)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := s.notes[guid]
	if n == nil {
		n = &note{Note: vivo.Note{GUID: guid, NoteBookGUID: "0", Type: 1, Deleted: 1, CreateTime: 1000}}
		s.notes[guid] = n
	}
	fn(&n.Note, &n.content)
	n.USN = s.next()
	n.UpdateTime = 1000 + n.USN
}

func (s *Server) PutResource(r vivo.Resource) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r.USN = s.next()
	r.Deleted = 1
	s.res[r.GUID] = &r
}

// Get 返回笔记副本；不存在时 ok 为假。
func (s *Server) Get(guid string) (n vivo.Note, content string, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if x := s.notes[guid]; x != nil {
		return x.Note, x.content, true
	}
	return
}

func (s *Server) Resource(guid string) *vivo.Resource {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.res[guid]
}

// GUIDs 返回全部正常笔记。
func (s *Server) GUIDs() (out []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for g, n := range s.notes {
		if n.Deleted == 1 {
			out = append(out, g)
		}
	}
	sort.Strings(out)
	return
}

// ---- vivo.API ----

func (s *Server) UpdateCount(ctx context.Context) (int64, error) {
	if err := s.begin(ctx, "count", ""); err != nil {
		return 0, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.count, nil
}

func (s *Server) SyncChunk(ctx context.Context, after int64, max int) (*vivo.SyncChunk, error) {
	if err := s.begin(ctx, "chunk", ""); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ChunkSize > 0 {
		max = s.ChunkSize
	}
	type entry struct {
		usn int64
		add func(*vivo.SyncChunk)
	}
	var es []entry
	add := func(usn int64, fn func(*vivo.SyncChunk)) {
		if usn > after {
			es = append(es, entry{usn, fn})
		}
	}
	for _, b := range s.books {
		add(b.USN, func(c *vivo.SyncChunk) {
			if b.Deleted == 1 {
				c.NoteBooks = append(c.NoteBooks, *b)
			} else {
				c.DeletedGUIDs.NoteBooks = append(c.DeletedGUIDs.NoteBooks, b.GUID)
			}
		})
	}
	for _, r := range s.res {
		add(r.USN, func(c *vivo.SyncChunk) { c.Resources = append(c.Resources, *r) })
	}
	for _, n := range s.notes {
		add(n.USN, func(c *vivo.SyncChunk) {
			switch n.Deleted {
			case 1:
				c.Notes = append(c.Notes, n.Note)
			case 0:
				c.RemovedGUIDs.Notes = append(c.RemovedGUIDs.Notes, n.GUID)
			default:
				c.DeletedGUIDs.Notes = append(c.DeletedGUIDs.Notes, n.GUID)
			}
		})
	}
	sort.Slice(es, func(i, j int) bool { return es[i].usn < es[j].usn })
	if len(es) > max {
		es = es[:max]
	}
	c := &vivo.SyncChunk{UpdateCount: s.count}
	for _, e := range es {
		e.add(c)
		c.ChunkHighUSN = e.usn
	}
	return c, nil
}

func (s *Server) GetContent(ctx context.Context, guid string) (string, error) {
	if err := s.begin(ctx, "content", guid); err != nil {
		return "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	n := s.notes[guid]
	if n == nil {
		return "", &vivo.APIError{Path: "content", Code: 20000}
	}
	return n.content, nil
}

func (s *Server) check(last int64) error {
	if last != s.count {
		return &vivo.APIError{Path: "fake", Code: vivo.CodeConflict}
	}
	return nil
}

func (s *Server) Push(ctx context.Context, last int64, cs vivo.ChangeSet) (*vivo.PushResult, error) {
	var guid string
	for _, p := range append(append([]vivo.NotePatch{}, cs.CreateNotes...), cs.UpdateNotes...) {
		guid = p["guid"].(string)
	}
	if len(cs.TrashNotes) > 0 {
		guid = cs.TrashNotes[0]
	}
	if err := s.begin(ctx, "push", guid); err != nil {
		return nil, err
	}
	res, err := s.push(last, cs)
	if err != nil {
		return nil, err
	}
	return res, s.after("push", guid)
}

func (s *Server) push(last int64, cs vivo.ChangeSet) (*vivo.PushResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.check(last); err != nil {
		return nil, err
	}
	out := &vivo.PushResult{USN: map[string]int64{}}
	for _, r := range cs.CreateResources {
		if s.res[r.GUID] != nil {
			return nil, &vivo.APIError{Path: "push", Code: 50300}
		}
		if r.ResourceKey == "" || r.NoteGUID == "" {
			return nil, &vivo.APIError{Path: "push", Code: 20000}
		}
		r.USN = s.next()
		s.res[r.GUID] = &r
		out.USN[r.GUID] = r.USN
	}
	for _, p := range cs.CreateNotes {
		g := p["guid"].(string)
		if s.notes[g] != nil {
			return nil, &vivo.APIError{Path: "push", Code: 50300}
		}
		n := &note{Note: vivo.Note{GUID: g, NoteBookGUID: p["noteBookGuid"].(string), Type: 1, Deleted: 1, CreateTime: p["createTime"].(int64)}}
		s.notes[g] = n
		apply(n, p)
		n.USN = s.next()
		out.USN[g] = n.USN
	}
	for _, p := range cs.UpdateNotes {
		n := s.notes[p["guid"].(string)]
		if n == nil || n.Deleted != 1 {
			return nil, &vivo.APIError{Path: "push", Code: 20000}
		}
		apply(n, p)
		n.USN = s.next()
		out.USN[n.GUID] = n.USN
	}
	for _, g := range cs.TrashNotes { // 附件先级联更新，它们的序号不在结果里
		for _, r := range s.res {
			if r.NoteGUID == g {
				r.USN = s.next()
			}
		}
		s.notes[g].Deleted = 0
		s.notes[g].USN = s.next()
		out.USN[g] = s.count
	}
	out.UpdateCount = s.count
	return out, nil
}

func apply(n *note, p vivo.NotePatch) {
	for k, v := range p {
		switch k {
		case "title":
			n.Title = v.(string)
		case "content":
			n.content = v.(string)
		case "contentDigest":
			n.ContentDigest = v.(string)
		case "bgColor":
			n.BgColor = vivo.FlexStr(fmt.Sprint(v))
		case "stickTop":
			n.StickTop = v.(int)
		case "stickTopTime":
			n.StickTopTime = v.(int64)
		case "updateTime":
			n.UpdateTime = v.(int64)
		case "contentUpdateTime":
			n.ContentUpdateTime = v.(int64)
		case "attrUpdateTime":
			n.AttrUpdateTime = v.(int64)
		}
	}
}

func (s *Server) MoveNotes(ctx context.Context, last int64, book string, guids []string) error {
	return s.simple(ctx, "move", last, guids, func(n *note) { n.NoteBookGUID = book })
}

func (s *Server) RestoreNotes(ctx context.Context, last int64, guids []string) error {
	return s.simple(ctx, "restore", last, guids, func(n *note) { n.Deleted = 1 })
}

func (s *Server) simple(ctx context.Context, op string, last int64, guids []string, fn func(*note)) error {
	if err := s.begin(ctx, op, guids[0]); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.check(last); err != nil {
		return err
	}
	for _, g := range guids {
		fn(s.notes[g])
		s.notes[g].USN = s.next()
	}
	return nil
}

func (s *Server) RecentlyDeleted(ctx context.Context, before int64, max int) ([]vivo.Note, error) {
	if err := s.begin(ctx, "trash", ""); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ChunkSize > 0 {
		max = s.ChunkSize
	}
	var out []vivo.Note
	for _, n := range s.notes {
		if n.Deleted == 0 && n.USN < before {
			out = append(out, n.Note)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].USN > out[j].USN })
	return out[:min(len(out), max)], nil
}

func (s *Server) NoteBooks(ctx context.Context) (out []vivo.NoteBook, err error) {
	if err := s.begin(ctx, "books", ""); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, b := range s.books {
		if b.Deleted == 1 {
			out = append(out, *b)
		}
	}
	return out, nil
}

func (s *Server) CreateNoteBook(ctx context.Context, last int64, b vivo.NoteBook) error {
	return s.editBook(ctx, "bookCreate", b.GUID, last, func() error {
		if s.books[b.GUID] != nil {
			return &vivo.APIError{Path: "fake", Code: vivo.CodeDuplicate}
		}
		b.Deleted, b.USN = 1, s.next()
		s.books[b.GUID] = &b
		return nil
	})
}

func (s *Server) RenameNoteBooks(ctx context.Context, last int64, books []vivo.NoteBook) error {
	return s.editBook(ctx, "bookRename", books[0].GUID, last, func() error {
		for _, b := range books {
			x := s.books[b.GUID]
			x.Name, x.NameNew, x.UpdateTime, x.USN = b.Name, b.NameNew, b.UpdateTime, s.next()
		}
		return nil
	})
}

// DeleteNoteBooks 与真实服务一致：回收站里的笔记也会移走，笔记的序号在笔记本之前。
func (s *Server) DeleteNoteBooks(ctx context.Context, last int64, guids []string, moveTo string) error {
	return s.editBook(ctx, "bookDelete", guids[0], last, func() error {
		for _, n := range s.notes {
			if n.Deleted >= 0 && slices.Contains(guids, n.NoteBookGUID) {
				n.NoteBookGUID, n.USN = moveTo, s.next()
			}
		}
		for _, g := range guids {
			s.books[g].Deleted, s.books[g].USN = -1, s.next()
		}
		return nil
	})
}

func (s *Server) editBook(ctx context.Context, op, guid string, last int64, fn func() error) error {
	if err := s.begin(ctx, op, guid); err != nil {
		return err
	}
	s.mu.Lock()
	err := s.check(last)
	if err == nil {
		err = fn()
	}
	s.mu.Unlock()
	if err != nil {
		return err
	}
	return s.after(op, guid)
}

func (s *Server) UploadImage(ctx context.Context, up vivo.Upload) (*vivo.Resource, error) {
	if err := s.begin(ctx, "upload", up.Name); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	key := fmt.Sprintf("key%d", len(s.Files)+1)
	s.Files[key] = up.Data
	return &vivo.Resource{Name: up.Name, Mime: "png", ResourceKey: key, FileID: key, DomainAddr: "https://fake", ResourceSize: int64(len(up.Data)),
		ResType: 1, Category: 3, Deleted: 1}, nil
}

func (s *Server) Download(ctx context.Context, r vivo.Resource, thumb bool) ([]byte, string, error) {
	if err := s.begin(ctx, "download", r.GUID); err != nil {
		return nil, "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	d, ok := s.Files[r.ResourceKey]
	if !ok {
		return nil, "", &vivo.APIError{Path: "download", Code: 20000}
	}
	return d, "", nil
}

var _ vivo.API = (*Server)(nil)
