package agent

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"vivonote/internal/bridge"
	"vivonote/internal/noteedit"
	"vivonote/internal/store"
	"vivonote/internal/vivo"
)

const (
	maxTitle        = 200
	maxWrite        = 100000 // 单次写入的字符数
	maxContent      = 100000 // 官方限制：正文 10 万字符（含格式标记）
	maxPlain        = 30000  // 官方限制：3 万字
	maxTodos        = 100
	maxTodoText     = 1000
	maxReplacements = 50
	detailLen       = 1000 // 确认框里每段文字的长度
)

type writeResult struct {
	GUID     string `json:"guid"`
	Title    string `json:"title"`
	Notebook string `json:"notebook"`
	Revision string `json:"revision"`
	Changed  bool   `json:"changed"` // false 表示本来就是这个状态，没有写入
}

func (o *op) result(n *store.Note, changed bool) (any, *bridge.Error) {
	r := writeResult{GUID: n.GUID, Title: n.Title, Revision: store.Revision(n.Title, n.Content), Changed: changed}
	if b, e := o.a.books(o.a.filter()); e == nil { // 已写入，不能因为取不到名称而报失败
		r.Notebook = b.path(n.Book)
	}
	return r, nil
}

// checkEditable 判断笔记本身能不能写，与权限无关。
func checkEditable(n *store.Note) *bridge.Error {
	switch {
	case n.Type != 1:
		return invalid("这条笔记是手写等特殊类型，只能读取，不能修改。")
	case !n.Ready:
		return notReady("笔记正文还没有从云端下载完，未执行，请稍后再试。")
	case n.NeedContent():
		return notReady("笔记在云端有新版本，正在下载，未执行。请稍后重新读取再试。")
	}
	return nil
}

func checkTitle(s string) *bridge.Error {
	if utf8.RuneCountInString(s) > maxTitle {
		return invalid("标题最长 200 字。")
	}
	if strings.ContainsAny(s, "\r\n") {
		return invalid("标题不能换行。")
	}
	return nil
}

// checkSize 按官方限制检查写入后的正文。原本就超限的笔记只要没有变得更长就放行。
func checkSize(before, after string) *bridge.Error {
	over := func(limit int, count func(string) int) bool {
		n := count(after)
		return n > limit && n > count(before)
	}
	if over(maxContent, utf8.RuneCountInString) || over(maxPlain, func(s string) int { return utf8.RuneCountInString(store.PlainText(s)) }) {
		return invalid("写入后会超过单条笔记的上限（3 万字，或含格式标记 10 万字符），请拆成多条笔记。")
	}
	return nil
}

// edit 是对一条已有笔记的修改。
type edit struct {
	kind           kind
	guid, revision string
	// apply 只修改 n 的标题、正文、笔记本、置顶、删除状态，会执行多次，不得访问 Store。
	apply func(n *store.Note) *bridge.Error
	// detail 描述改动，供确认框显示；不需要确认的类别可为 nil。
	detail func(before, after *store.Note) []Detail
}

// write 执行修改：判定 → 请界面保存 → 预演 → 必要时确认 → 在事务内用最新内容全部重新判定并写入。
func (o *op) write(w edit) (any, *bridge.Error) {
	a := o.a
	if _, e := a.authorize(w.kind, w.guid); e != nil {
		return nil, e
	}
	if w.guid == "" {
		return nil, invalid("缺少参数 guid。")
	}
	if w.revision == "" {
		return nil, invalid("缺少参数 revision，请先读取笔记取得。")
	}
	if _, _, e := a.visible(w.guid); e != nil {
		return nil, e
	}
	a.flush(o.ctx, w.guid)
	n, shown, e := a.visible(w.guid)
	if e != nil {
		return nil, e
	}
	o.title = n.Title

	change := func(n *store.Note, shown string) *bridge.Error {
		if o.ctx.Err() != nil {
			return cancelled()
		}
		if e := checkVisible(n, shown, a.filter()); e != nil {
			return e
		}
		if e := checkEditable(n); e != nil {
			return e
		}
		if store.Revision(n.Title, n.Content) != w.revision {
			return conflict()
		}
		before := n.Content
		if e := w.apply(n); e != nil {
			return e
		}
		return checkSize(before, n.Content)
	}
	after := *n
	if e := change(&after, shown); e != nil {
		return nil, e
	}
	if after.Title == n.Title && after.Content == n.Content && after.Book == n.Book && after.Stick == n.Stick && after.Deleted == n.Deleted {
		n.Book = shown
		return o.result(n, false)
	}
	ask, e := a.authorize(w.kind, w.guid)
	if e != nil {
		return nil, e
	}
	if ask {
		if e := a.ask(o.ctx, grantKey{w.guid, w.kind}, o.client, displayTitle(n), w.detail(n, &after), o.progress); e != nil {
			return nil, e
		}
		a.flush(o.ctx, w.guid)
	}
	n, changed, err := a.st.AgentUpdate(o.id, w.guid, func(n *store.Note, shown string) error {
		ask, e := a.authorize(w.kind, w.guid)
		if e == nil {
			e = change(n, shown)
		}
		if e == nil && ask {
			e = fail(bridge.CodeDenied, "等待期间权限设置或已确认的授权有变化，未执行。请重新提交以再次确认。")
			e.Retryable = true
		}
		if e != nil {
			return e
		}
		return nil
	})
	if err != nil {
		return nil, toolError(err)
	}
	if changed {
		a.noteChanged(w.guid)
	}
	return o.result(n, changed)
}

type createArgs struct {
	Title        string `json:"title"`
	Content      string `json:"content"`
	NotebookGUID string `json:"notebook_guid"`
}

func (o *op) createNote(r *createArgs) (any, *bridge.Error) {
	a := o.a
	o.summary = "新建笔记"
	if _, e := a.authorize(kindAdd, ""); e != nil {
		return nil, e
	}
	size := utf8.RuneCountInString(r.Content)
	o.summary = fmt.Sprintf("新建笔记（%d 字）", size)
	if e := checkTitle(r.Title); e != nil {
		return nil, e
	}
	if size > maxWrite {
		return nil, invalid("content 单次最长 10 万字符，请拆成多条笔记。")
	}
	content := noteedit.FromMarkdown(r.Content)
	if strings.TrimSpace(r.Title) == "" && store.PlainText(content) == "" {
		return nil, invalid("title 和 content 不能都为空。")
	}
	if e := checkSize("", content); e != nil {
		return nil, e
	}
	book := r.NotebookGUID
	if book == "" {
		book = store.Unfiled
	}
	check := func() *bridge.Error {
		if o.ctx.Err() != nil {
			return cancelled()
		}
		if _, e := a.authorize(kindAdd, ""); e != nil {
			return e
		}
		if !a.filter().Allows(book, book) {
			if book == store.Unfiled {
				return fail(bridge.CodeNotFound, "“未分类”不对外开放，未执行。请用 vnote_list_notebooks 选一个笔记本，并传入 notebook_guid。")
			}
			return bookNotFound()
		}
		return nil
	}
	if e := check(); e != nil { // 先于存在性判断，范围外与不存在的提示一致
		return nil, e
	}
	n, err := a.st.AgentCreate(o.id, book, r.Title, content, func() error {
		if e := check(); e != nil {
			return e
		}
		return nil
	})
	if err != nil {
		return nil, toolError(err)
	}
	o.title = n.Title
	a.markCreated(n.GUID, o.epoch)
	a.noteChanged(n.GUID)
	return o.result(n, true)
}

type appendArgs struct {
	GUID     string `json:"guid"`
	Revision string `json:"revision"`
	Content  string `json:"content"`
}

func (o *op) appendToNote(r *appendArgs) (any, *bridge.Error) {
	size := utf8.RuneCountInString(r.Content)
	o.summary = fmt.Sprintf("末尾追加 %d 字", size)
	return o.write(edit{kind: kindAdd, guid: r.GUID, revision: r.Revision, apply: func(n *store.Note) *bridge.Error {
		if size > maxWrite {
			return invalid("content 单次最长 10 万字符，请分多次写入。")
		}
		html := noteedit.FromMarkdown(r.Content)
		if strings.TrimSpace(r.Content) == "" || html == "" {
			return invalid("content 不能为空。")
		}
		n.Content = noteedit.Append(n.Content, html)
		return nil
	}})
}

type addTodosArgs struct {
	GUID     string   `json:"guid"`
	Revision string   `json:"revision"`
	Items    []string `json:"items"`
}

func (o *op) addTodos(r *addTodosArgs) (any, *bridge.Error) {
	o.summary = fmt.Sprintf("添加 %d 项待办", len(r.Items))
	return o.write(edit{kind: kindAdd, guid: r.GUID, revision: r.Revision, apply: func(n *store.Note) *bridge.Error {
		if len(r.Items) == 0 || len(r.Items) > maxTodos {
			return invalid("items 须有 1 到 100 项。")
		}
		for _, s := range r.Items {
			if strings.TrimSpace(s) == "" || strings.ContainsAny(s, "\r\n") || utf8.RuneCountInString(s) > maxTodoText {
				return invalid("每项待办须为 1 到 1000 字的单行文字。")
			}
		}
		n.Content = noteedit.AppendTodos(n.Content, r.Items)
		return nil
	}})
}

type setTodoArgs struct {
	TodoID   string `json:"todo_id"`
	Text     string `json:"text"`
	Done     *bool  `json:"done"`
	Revision string `json:"revision"`
}

func (o *op) setTodoDone(r *setTodoArgs) (any, *bridge.Error) {
	o.summary = "勾选待办"
	if r.Done != nil && !*r.Done {
		o.summary = "取消勾选待办"
	}
	if _, e := o.a.authorize(kindAdd, ""); e != nil {
		return nil, e
	}
	guid, index, ok := parseTodoID(r.TodoID)
	if !ok {
		return nil, invalid("todo_id 不对，请使用 vnote_list_todos 返回的值。")
	}
	if r.Done == nil {
		return nil, invalid("缺少参数 done。")
	}
	return o.write(edit{kind: kindAdd, guid: guid, revision: r.Revision, apply: func(n *store.Note) *bridge.Error {
		for _, t := range noteedit.Todos(n.Content) {
			if t.Index == index && t.Text == strings.TrimSpace(r.Text) && t.Done == *r.Done {
				return nil // 已经是这个状态，不去改写属性
			}
		}
		s, err := noteedit.SetTodo(n.Content, index, r.Text, *r.Done)
		if err != nil {
			return fail(bridge.CodeConflict, "待办编号与原文对不上，未执行。请重新用 vnote_list_todos 读取，text 要与返回的完全一致。")
		}
		n.Content = s
		return nil
	}})
}

type replacement struct {
	Old string `json:"old"`
	New string `json:"new"`
}

type editArgs struct {
	GUID         string        `json:"guid"`
	Revision     string        `json:"revision"`
	Title        *string       `json:"title"`
	Replacements []replacement `json:"replacements"`
}

func (o *op) editNote(r *editArgs) (any, *bridge.Error) {
	var parts []string
	if r.Title != nil {
		parts = append(parts, "改标题")
	}
	if len(r.Replacements) > 0 {
		parts = append(parts, fmt.Sprintf("替换 %d 处文字", len(r.Replacements)))
	}
	o.summary = strings.Join(parts, "，")
	return o.write(edit{kind: kindEdit, guid: r.GUID, revision: r.Revision, apply: func(n *store.Note) *bridge.Error {
		if r.Title == nil && len(r.Replacements) == 0 {
			return invalid("title 和 replacements 至少要有一个。")
		}
		if len(r.Replacements) > maxReplacements {
			return invalid("replacements 一次最多 50 处。")
		}
		if r.Title != nil {
			if e := checkTitle(*r.Title); e != nil {
				return e
			}
			n.Title = *r.Title
		}
		size := 0
		for i, p := range r.Replacements {
			if size += utf8.RuneCountInString(p.New); size > maxWrite {
				return invalid("单次写入最长 10 万字符，请分多次修改。")
			}
			s, err := noteedit.ReplaceText(n.Content, p.Old, p.New)
			if err != nil {
				return replaceError(i+1, err)
			}
			n.Content = s
		}
		return nil
	}, detail: func(before, after *store.Note) []Detail {
		var out []Detail
		if before.Title != after.Title {
			out = append(out, Detail{"标题", clip(before.Title, detailLen), clip(after.Title, detailLen)})
		}
		for i, p := range r.Replacements {
			label := "文字"
			if len(r.Replacements) > 1 {
				label = fmt.Sprintf("文字（第 %d 处）", i+1)
			}
			out = append(out, Detail{label, clip(p.Old, detailLen), clip(p.New, detailLen)})
		}
		return out
	}})
}

func replaceError(i int, err error) *bridge.Error {
	why := "没有找到 old。它要与正文里看到的文字完全一致、位于同一段落内，不要带 Markdown 记号"
	switch {
	case errors.Is(err, noteedit.ErrAmbiguous):
		why = "old 在正文中不止一处，请带上前后文字使它唯一"
	case errors.Is(err, noteedit.ErrMultiline):
		why = "old 和 new 都不能换行，跨段落的修改请拆成多处"
	}
	return invalid(fmt.Sprintf("第 %d 处替换失败：%s。全部替换都", i, why))
}

type organizeArgs struct {
	GUID         string `json:"guid"`
	Revision     string `json:"revision"`
	Action       string `json:"action"`
	NotebookGUID string `json:"notebook_guid"`
}

func (o *op) organizeNote(r *organizeArgs) (any, *bridge.Error) {
	a := o.a
	w := edit{guid: r.GUID, revision: r.Revision}
	if r.Action != "move" && r.NotebookGUID != "" {
		return nil, invalid("notebook_guid 只用于 action 为 move 时。")
	}
	switch r.Action {
	case "move":
		o.summary, w.kind = "移动笔记", kindMove
		if _, e := a.authorize(kindMove, r.GUID); e != nil {
			return nil, e
		}
		if r.NotebookGUID == "" {
			return nil, invalid("移动时必须提供 notebook_guid（未分类为 \"0\"）。")
		}
		b, e := a.books(a.filter())
		if e != nil {
			return nil, e
		}
		if !b.has(r.NotebookGUID) {
			return nil, bookNotFound()
		}
		b.filter = nil // 确认框给用户看完整路径
		w.apply = func(n *store.Note) *bridge.Error {
			if !a.filter().Allows(r.NotebookGUID, r.NotebookGUID) {
				return bookNotFound()
			}
			n.Book = r.NotebookGUID
			return nil
		}
		w.detail = func(before, after *store.Note) []Detail {
			return []Detail{{"笔记本", b.path(before.Book), b.path(after.Book)}}
		}
	case "pin", "unpin":
		o.summary, w.kind = "置顶笔记", kindMove
		if r.Action == "unpin" {
			o.summary = "取消置顶"
		}
		w.apply = func(n *store.Note) *bridge.Error { n.Stick = r.Action == "pin"; return nil }
		w.detail = func(before, after *store.Note) []Detail {
			yes := map[bool]string{true: "已置顶", false: "未置顶"}
			return []Detail{{"置顶", yes[before.Stick], yes[after.Stick]}}
		}
	case "trash":
		o.summary, w.kind = "移入最近删除", kindTrash
		w.apply = func(n *store.Note) *bridge.Error {
			if n.IsNew() { // 同步时会直接从本地清除，之后无法恢复
				return notReady("笔记还没有上传到云端，现在删除将无法恢复，未执行。请等同步完成后再试。")
			}
			n.Deleted = vivo.DeletedTrash
			return nil
		}
		w.detail = func(before, _ *store.Note) []Detail {
			return []Detail{{"移入最近删除", clip(before.Plain, 300), ""}}
		}
	default:
		return nil, invalid("action 须为 move、pin、unpin 或 trash。")
	}
	return o.write(w)
}
