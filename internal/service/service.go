// Package service 提供绑定给界面的方法（见 docs/ARCHITECTURE.md）和 /res/ 附件处理。
// Service 的每个导出方法都会暴露给界面，其它功能请写成包级函数。
package service

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"vivonote/internal/store"
	"vivonote/internal/syncer"
	"vivonote/internal/vivo"
)

const maxImageSize = 200 << 20

// Hooks 是外壳提供的回调，均可为 nil。
type Hooks struct {
	OnLogin  func()                      // 打开登录窗口
	OnLogout func()                      // 清除已保存的凭证
	Emit     func(name string, data any) // 向界面发送事件
}

type Service struct {
	st    *store.Store
	eng   *syncer.Engine
	hooks Hooks
	res   resLoader
	todos todoCache
}

type (
	Notebook struct {
		GUID       string  `json:"guid"`
		Name       string  `json:"name"`
		ParentGUID string  `json:"parentGuid"`
		Color      string  `json:"color"`
		Sort       float64 `json:"sort"`
		Count      int     `json:"count"`
	}
	NotebookList struct {
		All     int        `json:"all"`
		Unfiled int        `json:"unfiled"`
		Trash   int        `json:"trash"`
		Todos   int        `json:"todos"` // 未完成的待办总数
		Books   []Notebook `json:"books"`
	}
	ListQuery struct {
		Scope        string `json:"scope"`
		NotebookGUID string `json:"notebookGuid"`
		Query        string `json:"query"`
		Sort         string `json:"sort"`
	}
	NoteItem struct {
		GUID         string `json:"guid"`
		Title        string `json:"title"`
		Digest       string `json:"digest"`
		NotebookGUID string `json:"notebookGuid"`
		CreateTime   int64  `json:"createTime"`
		UpdateTime   int64  `json:"updateTime"`
		StickTop     bool   `json:"stickTop"`
		BgColor      string `json:"bgColor"`
		Type         int    `json:"type"`
		Encrypted    bool   `json:"encrypted"`
		Trashed      bool   `json:"trashed"`
		Pending      bool   `json:"pending"`
		Thumb        string `json:"thumb"`
		Snippet      string `json:"snippet"` // 仅搜索命中正文时非空
	}
	ResourceInfo struct {
		GUID     string `json:"guid"`
		Name     string `json:"name"`
		Mime     string `json:"mime"`
		Category int    `json:"category"`
	}
	NoteDetail struct {
		NoteItem
		RemoteRev    int64          `json:"remoteRev"`
		Content      string         `json:"content"`
		ContentReady bool           `json:"contentReady"`
		Resources    []ResourceInfo `json:"resources"`
	}
	SaveRequest struct {
		GUID      string  `json:"guid"`
		RemoteRev int64   `json:"remoteRev"`
		Title     *string `json:"title"`
		Content   *string `json:"content"`
	}
	SaveResult struct {
		Note         NoteItem `json:"note"`
		ConflictGUID string   `json:"conflictGuid"`
	}
	ImageRef struct {
		GUID string `json:"guid"`
		Name string `json:"name"`
	}
	NotesChanged struct {
		GUIDs []string `json:"guids"`
	}
)

// New 创建服务并接管引擎的事件回调，须在 eng.Start 之前调用。
func New(st *store.Store, eng *syncer.Engine, hooks Hooks) *Service {
	if hooks.OnLogin == nil {
		hooks.OnLogin = func() {}
	}
	if hooks.OnLogout == nil {
		hooks.OnLogout = func() {}
	}
	if hooks.Emit == nil {
		hooks.Emit = func(string, any) {}
	}
	s := &Service{st: st, eng: eng, hooks: hooks}
	s.res = resLoader{st: st, eng: eng, calls: map[string]*resCall{}}
	eng.SetHooks(
		func(state syncer.State) { hooks.Emit("state", state) },
		func(guids []string) { hooks.Emit("notes-changed", NotesChanged{guids}) },
	)
	return s
}

// ResHandler 返回处理 /res/{guid}[?thumb=1] 的 http.Handler。
func ResHandler(s *Service) http.Handler { return &s.res }

func (s *Service) GetState() syncer.State { return s.eng.State() }

// Login 打开登录窗口。
func (s *Service) Login() { s.hooks.OnLogin() }

// Logout 清除凭证，保留本地笔记和未推送的改动。
func (s *Service) Logout() {
	s.eng.SetClient(nil)
	s.hooks.OnLogout()
}

func (s *Service) SyncNow() { s.eng.SyncNow() }

func (s *Service) ListNotebooks() (NotebookList, error) {
	books, all, unfiled, trash, err := s.st.Notebooks()
	l := NotebookList{All: all, Unfiled: unfiled, Trash: trash, Books: make([]Notebook, 0, len(books))}
	for _, b := range books {
		l.Books = append(l.Books, notebook(b))
	}
	if err == nil {
		l.Todos, err = s.openTodos()
	}
	return l, err
}

func notebook(b store.Notebook) Notebook {
	return Notebook{b.GUID, b.Name, b.Parent, b.Color, b.Sort, b.Count}
}

// CreateNotebook 新建笔记本，parentGUID 为空表示顶层。笔记本的三个写操作都要联网，完成后才返回。
func (s *Service) CreateNotebook(name, parentGUID string) (*Notebook, error) {
	b, err := s.eng.CreateNotebook(name, parentGUID)
	if err != nil {
		return nil, err
	}
	out := notebook(*b)
	return &out, nil
}

func (s *Service) RenameNotebook(guid, name string) error { return s.eng.RenameNotebook(guid, name) }

// DeleteNotebook 删除笔记本及其子孙，笔记移到上级。
func (s *Service) DeleteNotebook(guid string) error { return s.eng.DeleteNotebook(guid) }

func (s *Service) ListNotes(q ListQuery) ([]NoteItem, error) {
	notes, err := s.st.List(store.Query{Scope: q.Scope, Book: q.NotebookGUID, Text: q.Query, ByCreate: q.Sort == "create"})
	out := make([]NoteItem, 0, len(notes))
	for _, n := range notes {
		it := item(n)
		if !it.Encrypted {
			it.Snippet = store.Snippet(n.Plain, q.Query)
		}
		out = append(out, it)
	}
	return out, err
}

func (s *Service) GetNote(guid string) (*NoteDetail, error) {
	n, err := s.st.Note(guid)
	if err != nil {
		return nil, err
	}
	if n.Deleted == vivo.DeletedExpunged {
		return nil, store.ErrNotFound
	}
	return s.detail(n)
}

func (s *Service) detail(n *store.Note) (*NoteDetail, error) {
	rs, err := s.st.NoteResources(n)
	if err != nil {
		return nil, err
	}
	if n.Book, err = s.st.DisplayBook(n); err != nil {
		return nil, err
	}
	d := &NoteDetail{NoteItem: item(n), RemoteRev: n.RemoteRev, Content: n.Content, ContentReady: n.Ready, Resources: make([]ResourceInfo, 0, len(rs))}
	for _, r := range rs {
		d.Resources = append(d.Resources, ResourceInfo{r.GUID, r.Name, r.Mime, r.Category})
	}
	return d, nil
}

// SaveNote 保存标题和（或）正文。编辑期间远端版本已写入时不覆盖原笔记，提交的内容另存为 ConflictGUID。
func (s *Service) SaveNote(r SaveRequest) (*SaveResult, error) {
	n, conflict, changed, err := s.st.Save(r.GUID, r.RemoteRev, r.Title, r.Content)
	if err != nil {
		return nil, err
	}
	if n.Book, err = s.st.DisplayBook(n); err != nil {
		return nil, err
	}
	out := &SaveResult{Note: item(n)}
	if conflict != nil {
		out.ConflictGUID = conflict.GUID
		s.hooks.Emit("notes-changed", NotesChanged{[]string{conflict.GUID}})
	}
	if changed {
		s.eng.LocalChanged()
	}
	return out, nil
}

// CreateNote 新建空白笔记，只写本地；标题和正文都为空时不会上传。
func (s *Service) CreateNote(notebookGUID string) (*NoteDetail, error) {
	n, err := s.st.Create(notebookGUID)
	if err != nil {
		return nil, err
	}
	return s.detail(n)
}

func (s *Service) TrashNote(guid string) error   { return s.changed(s.st.Trash(guid)) }
func (s *Service) RestoreNote(guid string) error { return s.changed(s.st.Restore(guid)) }

func (s *Service) MoveNote(guid, notebookGUID string) error {
	return s.changed(s.st.Move(guid, notebookGUID))
}

var bgColors = map[string]bool{"101": true, "102": true, "103": true, "104": true, "105": true} // 白 灰 黄 橙 蓝

func (s *Service) SetBgColor(guid, color string) error {
	if !bgColors[color] {
		return errors.New("不支持的底色")
	}
	return s.changed(s.st.SetBgColor(guid, color))
}

func (s *Service) SetStickTop(guid string, on bool) error {
	return s.changed(s.st.SetStick(guid, on))
}

func (s *Service) changed(err error) error {
	if err == nil {
		s.eng.LocalChanged()
	}
	return err
}

// AddTable 登记一张新表格，返回写进正文的文件名。
func (s *Service) AddTable(noteGUID string) (*ImageRef, error) {
	guid := store.NewGUID()
	t := time.Now()
	// 官方命名规则：毫秒只补到两位。
	name := fmt.Sprintf("TABLE_%s%02d_guid(%s)", t.Format("20060102_150405"), t.Nanosecond()/1e6, guid)
	if err := s.st.AddTable(noteGUID, guid, name); err != nil {
		return nil, err
	}
	return &ImageRef{guid, name}, nil
}

// AddImage 把图片存到本地，等引用它的正文保存后随同步上传。传入的文件名和 mime 不采用，以图片实际内容为准。
func (s *Service) AddImage(noteGUID, _, _, dataBase64 string) (*ImageRef, error) {
	if base64.StdEncoding.DecodedLen(len(dataBase64)) > maxImageSize {
		return nil, errors.New("图片超过 200 MB")
	}
	data, err := base64.StdEncoding.DecodeString(dataBase64)
	if err != nil {
		return nil, errors.New("图片数据无效")
	}
	ext, ok := imageTypes[http.DetectContentType(data)]
	if !ok {
		return nil, errors.New("不支持的图片格式")
	}
	guid := store.NewGUID()
	// 官方命名规则。正文靠 filename 与资源 name 相等来对应图片，因此不用原始文件名。
	stamp := strings.Replace(time.Now().Format("20060102_150405.000"), ".", "", 1)
	fileName := fmt.Sprintf("IMG_%s_guid(%s).%s", stamp, guid, ext)
	if err := s.st.WriteBlob(guid, false, data); err != nil {
		return nil, err
	}
	if err := s.st.AddImage(noteGUID, guid, fileName, ext, int64(len(data))); err != nil {
		return nil, err
	}
	return &ImageRef{guid, fileName}, nil
}

func item(n *store.Note) NoteItem {
	return NoteItem{
		GUID: n.GUID, Title: n.Title, Digest: n.Digest, NotebookGUID: n.Book, CreateTime: n.CreateTime, UpdateTime: n.UpdateTime,
		StickTop: n.Stick, BgColor: n.BgColor, Type: n.Type, Encrypted: n.Encrypt != 0, Trashed: n.Deleted != vivo.DeletedNormal,
		Pending: n.Pending(), Thumb: n.Thumb,
	}
}
