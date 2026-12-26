package agent

import (
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"vivonote/internal/bridge"
	"vivonote/internal/noteedit"
	"vivonote/internal/notemd"
	"vivonote/internal/store"
	"vivonote/internal/vivo"
)

const (
	pathSep      = " / "
	unfiledName  = "未分类"
	maxQueryLen  = 200
	fallbackLen  = 50  // 无标题时取正文首行的字数
	excerptLen   = 100 // 没有命中摘录时取正文开头的字数
	defaultChars = 20000
	maxChars     = 50000
)

// books 是笔记本目录，filter 决定对外能看到哪些。
type books struct {
	list   []store.Notebook
	byID   map[string]store.Notebook
	filter *store.BookFilter
}

func (a *Agent) books(f *store.BookFilter) (*books, *bridge.Error) {
	l, _, _, _, err := a.st.Notebooks()
	if err != nil {
		return nil, toolError(err)
	}
	b := &books{l, map[string]store.Notebook{}, f}
	for _, n := range l {
		b.byID[n.GUID] = n
	}
	return b, nil
}

// has 判断笔记本是否存在且对外开放。
func (b *books) has(guid string) bool {
	_, ok := b.byID[guid]
	return (ok || guid == store.Unfiled) && b.filter.Allows(guid, guid)
}

// path 返回层级路径；遇到不开放的上级就停住，不透露它的名称。
func (b *books) path(guid string) string {
	n, ok := b.byID[guid]
	if !ok {
		return unfiledName
	}
	s := n.Name
	for range 10 { // 防止数据成环
		if n, ok = b.byID[n.Parent]; !ok || !b.filter.Allows(n.GUID, n.GUID) {
			break
		}
		s = n.Name + pathSep + s
	}
	return s
}

// visible 读取一条对外开放的笔记；不存在、范围外、加密、不在正常状态的一律报 NOT_FOUND。
func (a *Agent) visible(guid string) (n *store.Note, shown string, e *bridge.Error) {
	n, err := a.st.Note(guid)
	if err != nil {
		return nil, "", toolError(err)
	}
	if shown, err = a.st.DisplayBook(n); err != nil {
		return nil, "", toolError(err)
	}
	return n, shown, checkVisible(n, shown, a.filter())
}

func checkVisible(n *store.Note, shown string, f *store.BookFilter) *bridge.Error {
	if n.Deleted != vivo.DeletedNormal || n.Encrypt != 0 || !f.Allows(n.Book, shown) {
		return notFound()
	}
	return nil
}

// displayTitle 无标题时取正文首行。
func displayTitle(n *store.Note) string {
	if n.Title != "" {
		return n.Title
	}
	line, _, _ := strings.Cut(n.Digest, "\n")
	return clip(strings.TrimSpace(line), fallbackLen)
}

func clip(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n]) + "…"
}

func stamp(ms int64) string { return time.UnixMilli(ms).Format(time.RFC3339) }

// parseTime 接受 RFC 3339 或本地时间的日期、日期加时间。
func parseTime(name, s string) (int64, *bridge.Error) {
	if s == "" {
		return 0, nil
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.UnixMilli(), nil
	}
	for _, f := range []string{"2006-01-02", "2006-01-02 15:04", "2006-01-02T15:04", "2006-01-02 15:04:05", "2006-01-02T15:04:05"} {
		if t, err := time.ParseInLocation(f, s, time.Local); err == nil {
			return t.UnixMilli(), nil
		}
	}
	return 0, invalid(name + " 的时间格式不对，请用 2026-01-31 或 2026-01-31T08:00:00+08:00。")
}

// page 检查分页参数；limit 为 nil 时取默认值。
func page(limit *int, offset, def, most int) (int, *bridge.Error) {
	n := def
	if limit != nil {
		n = *limit
	}
	if n < 1 || n > most {
		return 0, invalid(fmt.Sprintf("limit 须在 1 到 %d 之间。", most))
	}
	if offset < 0 {
		return 0, invalid("offset 不能小于 0。")
	}
	return n, nil
}

type searchArgs struct {
	Query         string `json:"query"`
	NotebookGUID  string `json:"notebook_guid"`
	UpdatedAfter  string `json:"updated_after"`
	UpdatedBefore string `json:"updated_before"`
	Limit         *int   `json:"limit"`
	Offset        int    `json:"offset"`
}

// noteInfo 是笔记的公共信息。
type noteInfo struct {
	GUID         string `json:"guid"`
	Title        string `json:"title"`
	HasTitle     bool   `json:"has_title"` // false 表示 title 取自正文首行
	Notebook     string `json:"notebook"`
	NotebookGUID string `json:"notebook_guid"`
	Created      string `json:"created"`
	Updated      string `json:"updated"`
	Pinned       bool   `json:"pinned"`
}

func (b *books) info(n *store.Note, shown string) noteInfo {
	return noteInfo{n.GUID, displayTitle(n), n.Title != "", b.path(shown), shown, stamp(n.CreateTime), stamp(n.UpdateTime), n.Stick}
}

type searchItem struct {
	noteInfo
	Snippet string `json:"snippet"`
}

type searchResult struct {
	Notes   []searchItem `json:"notes"`
	Total   int          `json:"total"`
	HasMore bool         `json:"has_more"`
}

func (o *op) searchNotes(r *searchArgs) (any, *bridge.Error) {
	r.Query = strings.TrimSpace(r.Query)
	size := utf8.RuneCountInString(r.Query)
	o.summary = "列出笔记"
	if size > 0 {
		o.summary = fmt.Sprintf("搜索（关键词 %d 字）", size)
	}
	if size > maxQueryLen {
		return nil, invalid("query 最长 200 字。")
	}
	limit, e := page(r.Limit, r.Offset, 20, 100)
	if e != nil {
		return nil, e
	}
	b, e := o.a.books(o.a.filter())
	if e != nil {
		return nil, e
	}
	if r.NotebookGUID != "" && !b.has(r.NotebookGUID) {
		return nil, bookNotFound()
	}
	q := store.AgentQuery{Filter: b.filter, Book: r.NotebookGUID, Terms: strings.Fields(r.Query), Limit: limit, Offset: r.Offset}
	if q.After, e = parseTime("updated_after", r.UpdatedAfter); e != nil {
		return nil, e
	}
	if q.Before, e = parseTime("updated_before", r.UpdatedBefore); e != nil {
		return nil, e
	}
	l, total, err := o.a.st.AgentList(q)
	if err != nil {
		return nil, toolError(err)
	}
	res := searchResult{Notes: []searchItem{}, Total: total, HasMore: r.Offset+len(l) < total}
	for _, n := range l {
		it := searchItem{noteInfo: b.info(n, n.Book)}
		for _, t := range q.Terms {
			if it.Snippet = store.Snippet(n.Plain, t); it.Snippet != "" {
				break
			}
		}
		if it.Snippet == "" {
			it.Snippet = clip(strings.Join(strings.Fields(n.Digest), " "), excerptLen)
		}
		res.Notes = append(res.Notes, it)
	}
	return res, nil
}

type noArgs struct{}

type notebookItem struct {
	GUID       string `json:"guid"`
	Name       string `json:"name"`
	Path       string `json:"path"`
	ParentGUID string `json:"parent_guid"` // 顶层或上级不开放时为空
	NoteCount  int    `json:"note_count"`
}

func (o *op) listNotebooks(*noArgs) (any, *bridge.Error) {
	o.summary = "列出笔记本"
	b, e := o.a.books(o.a.filter())
	if e != nil {
		return nil, e
	}
	count, err := o.a.st.AgentCounts(b.filter)
	if err != nil {
		return nil, toolError(err)
	}
	out := []notebookItem{}
	if b.has(store.Unfiled) {
		out = append(out, notebookItem{store.Unfiled, unfiledName, unfiledName, "", count[store.Unfiled]})
	}
	for _, n := range b.list {
		if !b.has(n.GUID) {
			continue
		}
		it := notebookItem{n.GUID, n.Name, b.path(n.GUID), "", count[n.GUID]}
		if n.Parent != store.Unfiled && b.has(n.Parent) {
			it.ParentGUID = n.Parent
		}
		out = append(out, it)
	}
	return map[string]any{"notebooks": out}, nil
}

type getArgs struct {
	GUID   string `json:"guid"`
	Offset int    `json:"offset"`
	Limit  *int   `json:"limit"`
}

type noteResult struct {
	noteInfo
	Revision   string `json:"revision"`
	Editable   bool   `json:"editable"`
	Markdown   string `json:"markdown"`
	Offset     int    `json:"offset"`
	TotalChars int    `json:"total_chars"`
	NextOffset *int   `json:"next_offset"` // null 表示已读完
}

func (o *op) getNote(r *getArgs) (any, *bridge.Error) {
	o.summary = "读取笔记"
	if r.GUID == "" {
		return nil, invalid("缺少参数 guid。")
	}
	limit, e := page(r.Limit, r.Offset, defaultChars, maxChars)
	if e != nil {
		return nil, e
	}
	n, shown, e := o.a.visible(r.GUID)
	if e != nil {
		return nil, e
	}
	o.title = n.Title
	if !n.Ready {
		return nil, notReady("笔记正文还没有从云端下载完，请稍后再试。")
	}
	b, e := o.a.books(o.a.filter())
	if e != nil {
		return nil, e
	}
	text := []rune(notemd.ToMarkdown(n.Content, notemd.Options{}))
	from := min(r.Offset, len(text))
	to := min(from+limit, len(text))
	res := noteResult{noteInfo: b.info(n, shown), Revision: store.Revision(n.Title, n.Content), Editable: checkEditable(n) == nil,
		Markdown: string(text[from:to]), Offset: from, TotalChars: len(text)}
	if to < len(text) {
		res.NextOffset = &to
	}
	return res, nil
}

type todosArgs struct {
	OnlyOpen     *bool  `json:"only_open"`
	NotebookGUID string `json:"notebook_guid"`
	NoteGUID     string `json:"note_guid"`
	Limit        *int   `json:"limit"`
	Offset       int    `json:"offset"`
}

type todoItem struct {
	TodoID    string `json:"todo_id"`
	Text      string `json:"text"`
	Done      bool   `json:"done"`
	NoteGUID  string `json:"note_guid"`
	NoteTitle string `json:"note_title"`
	Notebook  string `json:"notebook"`
	Revision  string `json:"revision"`
}

type todosResult struct {
	Todos   []todoItem `json:"todos"`
	Total   int        `json:"total"`
	HasMore bool       `json:"has_more"`
}

func (o *op) listTodos(r *todosArgs) (any, *bridge.Error) {
	o.summary = "列出待办"
	limit, e := page(r.Limit, r.Offset, 50, 200)
	if e != nil {
		return nil, e
	}
	b, e := o.a.books(o.a.filter())
	if e != nil {
		return nil, e
	}
	if r.NotebookGUID != "" && !b.has(r.NotebookGUID) {
		return nil, bookNotFound()
	}
	if r.NoteGUID != "" {
		n, _, e := o.a.visible(r.NoteGUID)
		if e != nil {
			return nil, e
		}
		o.title = n.Title
	}
	l, _, err := o.a.st.AgentList(store.AgentQuery{Filter: b.filter, Book: r.NotebookGUID, Note: r.NoteGUID, TodosOnly: true, WithContent: true})
	if err != nil {
		return nil, toolError(err)
	}
	res := todosResult{Todos: []todoItem{}}
	for _, n := range l {
		title, rev := displayTitle(n), store.Revision(n.Title, n.Content)
		for _, t := range noteedit.Todos(n.Content) {
			if t.Text == "" || t.Done && (r.OnlyOpen == nil || *r.OnlyOpen) {
				continue
			}
			if res.Total >= r.Offset && len(res.Todos) < limit {
				res.Todos = append(res.Todos, todoItem{todoID(n.GUID, t.Index), t.Text, t.Done, n.GUID, title, b.path(n.Book), rev})
			}
			res.Total++
		}
	}
	res.HasMore = r.Offset+len(res.Todos) < res.Total
	return res, nil
}

// todoID 是“笔记 guid:序号”。序号随清单增减变化，所以勾选时还要核对 revision 和原文。
func todoID(guid string, index int) string { return guid + ":" + strconv.Itoa(index) }

func parseTodoID(id string) (guid string, index int, ok bool) {
	i := strings.LastIndexByte(id, ':')
	if i <= 0 {
		return "", 0, false
	}
	index, err := strconv.Atoi(id[i+1:])
	return id[:i], index, err == nil && index >= 0
}
