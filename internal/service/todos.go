package service

import (
	"errors"
	"strings"
	"sync"
	"unicode/utf8"

	"vivonote/internal/noteedit"
	"vivonote/internal/store"
)

const (
	maxTodoText = 1000
	maxContent  = 100000 // 官方限制：正文 10 万字符（含格式标记）
	maxPlain    = 30000  // 官方限制：3 万字
)

var errTodoChanged = errors.New("笔记已变化，请刷新后再试")

type (
	TodoQuery struct {
		Filter       string `json:"filter"`       // open done all
		NotebookGUID string `json:"notebookGuid"` // 为空表示全部，"0" 为未分类
		Query        string `json:"query"`
	}
	TodoItem struct {
		Index int    `json:"index"` // 正文中第几个待办，勾选时与 text 一起核对
		Text  string `json:"text"`
		Done  bool   `json:"done"`
	}
	TodoGroup struct {
		Note     NoteItem   `json:"note"`
		Notebook string     `json:"notebook"` // 笔记本的层级路径
		Open     int        `json:"open"`     // 整条笔记的数量，不受筛选影响
		Done     int        `json:"done"`
		Editable bool       `json:"editable"`
		Items    []TodoItem `json:"items"`
	}
)

// noteTodos 是一条笔记的解析结果，不计没有文字的空项。
type noteTodos struct {
	content    string
	items      []TodoItem
	open, done int
}

// todoCache 按笔记缓存解析结果，正文没变就不重新解析。
type todoCache struct {
	mu     sync.Mutex
	notes  map[string]*noteTodos
	parsed int // 解析次数，测试用
}

// get 返回各笔记的待办（与 notes 一一对应），并丢掉不在其中的旧缓存。
func (c *todoCache) get(notes []*store.Note) []*noteTodos {
	c.mu.Lock()
	defer c.mu.Unlock()
	out, keep := make([]*noteTodos, len(notes)), make(map[string]*noteTodos, len(notes))
	for i, n := range notes {
		t := c.notes[n.GUID]
		if t == nil || t.content != n.Content {
			c.parsed++
			t = parseTodos(n.Content)
		}
		out[i], keep[n.GUID] = t, t
	}
	c.notes = keep
	return out
}

func parseTodos(content string) *noteTodos {
	t := &noteTodos{content: content}
	for _, it := range noteedit.Todos(content) {
		if it.Text == "" {
			continue
		}
		t.items = append(t.items, TodoItem{it.Index, it.Text, it.Done})
		if it.Done {
			t.done++
		} else {
			t.open++
		}
	}
	return t
}

func (s *Service) allTodos() ([]*store.Note, []*noteTodos, error) {
	notes, err := s.st.TodoNotes()
	if err != nil {
		return nil, nil, err
	}
	return notes, s.todos.get(notes), nil
}

func (s *Service) openTodos() (n int, err error) {
	_, list, err := s.allTodos()
	for _, t := range list {
		n += t.open
	}
	return n, err
}

// ListTodos 按笔记列出待办，置顶在前，其余按修改时间从新到旧；没有符合项的笔记不返回。
// 关键词匹配待办文字；命中笔记标题时返回该笔记全部符合 filter 的项。
func (s *Service) ListTodos(q TodoQuery) ([]TodoGroup, error) {
	if q.Filter != "open" && q.Filter != "done" && q.Filter != "all" {
		return nil, errors.New("未知的筛选方式")
	}
	notes, list, err := s.allTodos()
	if err != nil {
		return nil, err
	}
	books, _, _, _, err := s.st.Notebooks()
	if err != nil {
		return nil, err
	}
	paths := bookPaths(books)
	query := strings.ToLower(strings.TrimSpace(q.Query))
	hit := func(s string) bool { return strings.Contains(strings.ToLower(s), query) }
	out := []TodoGroup{}
	for i, n := range notes {
		if q.NotebookGUID != "" && n.Book != q.NotebookGUID {
			continue
		}
		t := list[i]
		all := query == "" || hit(noteTitle(n, t))
		var items []TodoItem
		for _, it := range t.items {
			if (q.Filter == "all" || it.Done == (q.Filter == "done")) && (all || hit(it.Text)) {
				items = append(items, it)
			}
		}
		if len(items) > 0 {
			out = append(out, TodoGroup{item(n), paths[n.Book], t.open, t.done, n.Type == 1, items})
		}
	}
	return out, nil
}

// noteTitle 是界面显示的标题：没有标题时取首行。首行本身就是待办时不算标题，否则搜这一项会带出整条笔记。
func noteTitle(n *store.Note, t *noteTodos) string {
	if strings.TrimSpace(n.Title) != "" {
		return n.Title
	}
	line, _, _ := strings.Cut(strings.TrimSpace(n.Digest), "\n")
	if line = strings.TrimSpace(line); len(t.items) > 0 && t.items[0].Text == line {
		return ""
	}
	return line
}

// bookPaths 返回各笔记本的层级路径，如“生活 / 菜谱”。
func bookPaths(books []store.Notebook) map[string]string {
	byID := make(map[string]store.Notebook, len(books))
	for _, b := range books {
		byID[b.GUID] = b
	}
	out := map[string]string{store.Unfiled: "未分类"}
	for _, b := range books {
		path := b.Name
		for p, i := b, 0; i < 10; i++ { // 防止数据成环
			up, ok := byID[p.Parent]
			if !ok {
				break
			}
			path, p = up.Name+" / "+path, up
		}
		out[b.GUID] = path
	}
	return out
}

// SetTodoDone 勾选或取消第 index 个待办。text 须与该项当前文字一致，否则说明笔记变过，不执行。
func (s *Service) SetTodoDone(guid string, index int, text string, done bool) error {
	return s.editTodos(guid, func(content string) (string, error) {
		list := noteedit.Todos(content)
		if index < 0 || index >= len(list) || list[index].Text != text {
			return "", errTodoChanged
		}
		if list[index].Done == done { // 已经是这个状态，不去改写属性
			return content, nil
		}
		out, err := noteedit.SetTodo(content, index, text, done)
		if err != nil {
			return "", errTodoChanged
		}
		return out, nil
	})
}

// AddTodo 在笔记最后一个清单末尾加一项未完成的待办，没有清单则在正文末尾新建。
func (s *Service) AddTodo(guid, text string) error {
	if strings.TrimSpace(text) == "" {
		return errors.New("待办内容不能为空")
	}
	if utf8.RuneCountInString(text) > maxTodoText {
		return errors.New("每项待办最长 1000 字")
	}
	return s.editTodos(guid, func(content string) (string, error) {
		out := noteedit.AppendTodos(content, []string{text})
		if out == content {
			return "", errors.New("待办内容不能为空")
		}
		if utf8.RuneCountInString(out) > maxContent || utf8.RuneCountInString(store.PlainText(out)) > maxPlain {
			return "", errors.New("这条笔记已达到字数上限，请加到其他笔记")
		}
		return out, nil
	})
}

func (s *Service) editTodos(guid string, fn func(content string) (string, error)) error {
	changed, err := s.st.EditContent(guid, fn)
	if err != nil {
		return err
	}
	if changed {
		s.hooks.Emit("notes-changed", NotesChanged{[]string{guid}})
		s.eng.LocalChanged()
	}
	return nil
}
