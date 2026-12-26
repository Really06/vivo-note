package noteedit

import (
	"errors"
	stdhtml "html"
	"slices"
	"strings"
	"unicode/utf8"

	"golang.org/x/net/html"
)

var (
	ErrMismatch  = errors.New("待办序号或原文与笔记内容不符")
	ErrNotFound  = errors.New("没有找到要替换的文字")
	ErrAmbiguous = errors.New("要替换的文字出现了不止一处")
	ErrMultiline = errors.New("新文字不能包含换行")
)

// Todo 是正文中的一个待办项。
type Todo struct {
	Index int    // 正文中第几个 todo-item（含嵌套），从 0 起
	Text  string // 自身的纯文本，不含子清单
	Done  bool
}

// Todos 列出正文里的全部待办项。
func Todos(content string) []Todo {
	list, _ := todos(content)
	return list
}

// todos 另外返回各项的开始标签。
func todos(content string) (list []Todo, tags []token) {
	var st stack
	var texts []*strings.Builder
	index := map[int]int{} // 开始标签记号下标 → 待办下标

	// owner 是当前位置文字所属的待办项；子清单和附件里的文字不算。
	owner := func() *strings.Builder {
		for k := len(st) - 1; k >= 0; k-- {
			switch name := st[k].name; {
			case name == "todo-item":
				return texts[index[st[k].tok]]
			case isList(name) || opaque(name):
				return nil
			}
		}
		return nil
	}
	var us []unit
	for i, t := range scan(content) {
		switch {
		case t.typ == html.TextToken:
			if sb := owner(); sb != nil {
				us = appendUnits(us[:0], content, t, i)
				for _, u := range us {
					sb.WriteRune(u.r)
				}
			}
		case t.typ == html.StartTagToken && t.name == "todo-item":
			done := false
			if a, ok := findAttr(content[t.start:t.end], "done"); ok {
				done = strings.EqualFold(strings.TrimSpace(stdhtml.UnescapeString(a.value)), "true")
			}
			index[i] = len(list)
			list = append(list, Todo{Index: len(list), Done: done})
			tags = append(tags, t)
			texts = append(texts, &strings.Builder{})
		case t.typ == html.StartTagToken && t.name == "br":
			if sb := owner(); sb != nil {
				sb.WriteByte(' ')
			}
		}
		st.step(t, i)
	}
	for i := range list {
		list[i].Text = strings.TrimSpace(texts[i].String())
	}
	return list, tags
}

// SetTodo 设置第 index 个待办的完成状态，只改开始标签里的 done 属性值。
// text 是该项当前文字，用于防止改错对象。
func SetTodo(content string, index int, text string, done bool) (string, error) {
	list, tags := todos(content)
	if index < 0 || index >= len(list) || list[index].Text != strings.TrimSpace(normalize(text)) {
		return "", ErrMismatch
	}
	t := tags[index]
	tag := content[t.start:t.end]
	value := "false"
	if done {
		value = "true"
	}
	a, ok := findAttr(tag, "done")
	switch {
	case !ok:
		p := t.start + a.end
		return content[:p] + ` done="` + value + `"` + content[p:], nil
	case a.start < 0: // 只有属性名
		p := t.start + a.end
		return content[:p] + `="` + value + `"` + content[p:], nil
	case !a.quoted:
		value = `"` + value + `"`
	}
	return content[:t.start+a.start] + value + content[t.start+a.end:], nil
}

// attribute 是开始标签里的一个属性。start/end 是值（不含引号）在标签内的范围；
// 没有值时 start 为 -1，end 是属性名结尾。
type attribute struct {
	value      string
	start, end int
	quoted     bool
}

// findAttr 按 HTML 的分词规则查找属性（重名取第一个）。
// 找不到时返回的 end 是可以插入新属性的位置。
func findAttr(tag, name string) (attribute, bool) {
	const space = " \t\r\n\f"
	i := 1
	until := func(stop string) {
		for i < len(tag) && !strings.ContainsRune(stop, rune(tag[i])) {
			i++
		}
	}
	skip := func(set string) {
		for i < len(tag) && strings.ContainsRune(set, rune(tag[i])) {
			i++
		}
	}
	until(space + "/>")
	last := i
	for {
		skip(space + "/")
		if i >= len(tag) || tag[i] == '>' {
			return attribute{end: last}, false
		}
		from := i
		i++ // 首字符即使是 = 也算属性名
		until(space + "/>=")
		a := attribute{start: -1, end: i}
		key := tag[from:i]
		last = i
		skip(space)
		if i < len(tag) && tag[i] == '=' {
			i++
			skip(space)
			if i < len(tag) && (tag[i] == '"' || tag[i] == '\'') {
				q := tag[i]
				i++
				a.start, a.quoted = i, true
				until(string(q))
				a.end = i
				i = min(i+1, len(tag))
				last = i
			} else {
				a.start = i
				until(space + ">")
				a.end = i
				last = i
			}
			a.value = tag[a.start:a.end]
		}
		if strings.EqualFold(key, name) {
			return a, true
		}
	}
}

// AppendTodos 追加未完成的待办：接在最后一个顶层清单末尾，没有清单则在正文末尾新建。
func AppendTodos(content string, items []string) string {
	var sb strings.Builder
	for _, it := range items {
		it = strings.TrimSpace(clean(oneLine(it)))
		if strings.TrimSpace(normalize(it)) == "" {
			continue
		}
		sb.WriteString(todoItem(render([]run{{text: it}}), false))
	}
	if sb.Len() == 0 {
		return content
	}
	var st stack
	at := -1
	for i, t := range scan(content) {
		// 只认与顶层开始标签配对的结束标签
		if t.typ == html.EndTagToken && t.name == "vnote-todo" && len(st) > 0 && st[0].name == "vnote-todo" &&
			!slices.ContainsFunc(st[1:], func(f frame) bool { return f.name == "vnote-todo" }) {
			at = t.start
		}
		st.step(t, i)
	}
	if at < 0 {
		return Append(content, "<vnote-todo>"+sb.String()+"</vnote-todo>")
	}
	return content[:at] + sb.String() + content[at:]
}

// todoItem 按官方写法拼一个待办项，inner 是行内 HTML。
func todoItem(inner string, done bool) string {
	value := "false"
	if done {
		value = "true"
	}
	return `<todo-item style="text-align: left;" done="` + value + `">` + inner + `</todo-item>`
}

// Append 在正文末尾追加一段正文。末尾若是空段落（官方编辑器常见的尾随空行），
// 插在它之前：新内容紧接着已有文字，空行仍留在最后。
func Append(content, html string) string {
	if html == "" {
		return content
	}
	if strings.TrimSpace(content) == "" {
		return html
	}
	at := trailingBlank(content)
	return content[:at] + html + content[at:]
}

// trailingBlank 返回末尾空段落的起始偏移；末尾不是空段落时返回 len(content)。
func trailingBlank(content string) int {
	var st stack
	start, blank := -1, false // 当前顶层段落
	result := len(content)
	var us []unit
	for i, t := range scan(content) {
		top := len(st) == 0
		switch t.typ {
		case html.TextToken:
			us = appendUnits(us[:0], content, t, i)
			if slices.ContainsFunc(us, func(u unit) bool { return u.r != ' ' }) {
				blank = false
				result = len(content)
			}
		case html.StartTagToken:
			if top {
				result = len(content)
				start, blank = -1, false
				if t.name == "p" {
					start, blank = t.start, true
				}
			} else if !inlineTags[t.name] && t.name != "br" {
				blank = false
			}
		}
		st.step(t, i)
		if t.typ == html.EndTagToken && t.name == "p" && len(st) == 0 && start >= 0 {
			if blank {
				result = start
			}
			start = -1
		}
	}
	return result
}

// segments 返回各段落（标题、列表项、待办项、一行文字）的可见字符。
func segments(content string, tokens []token) (out [][]unit) {
	var st stack
	var cur []unit
	flush := func() {
		if len(cur) > 0 {
			out = append(out, cur)
			cur = nil
		}
	}
	for i, t := range tokens {
		switch t.typ {
		case html.TextToken:
			if st.opaque() {
				break
			}
			// 块之间的排版空白不算内容
			between := len(st) == 0 || isList(st[len(st)-1].name)
			if between && strings.TrimSpace(content[t.start:t.end]) == "" {
				break
			}
			cur = appendUnits(cur, content, t, i)
		case html.StartTagToken, html.EndTagToken:
			if !inlineTags[t.name] {
				flush()
			}
		}
		st.step(t, i)
	}
	flush()
	return out
}

func text(us []unit) string {
	var sb strings.Builder
	for _, u := range us {
		sb.WriteRune(u.r)
	}
	return sb.String()
}

// ReplaceText 把全文唯一的一处 old 换成 new。old 须位于同一段落内（可跨加粗等行内标签）；
// 新文字沿用匹配起点的格式，其余被匹配的文字删除，标签全部保留。
func ReplaceText(content, old, new string) (string, error) {
	if strings.ContainsAny(new, "\r\n\u2028\u2029") || strings.ContainsAny(old, "\r\n") {
		return "", ErrMultiline
	}
	old = normalize(old)
	if old == "" {
		return "", ErrNotFound
	}
	tokens := scan(content)
	segs := segments(content, tokens)
	seg, at, count := 0, 0, 0
	for k, us := range segs {
		s := text(us)
		for from := 0; count < 2; {
			i := strings.Index(s[from:], old)
			if i < 0 {
				break
			}
			count++
			seg, at = k, utf8.RuneCountInString(s[:from+i])
			_, n := utf8.DecodeRuneInString(s[from+i:])
			from += i + n // 重叠的出现也算多处
		}
	}
	switch count {
	case 0:
		return "", ErrNotFound
	case 2:
		return "", ErrAmbiguous
	}

	match := segs[seg][at : at+utf8.RuneCountInString(old)]
	var sb strings.Builder
	done, ins := 0, escapeText(new)
	for i := 0; i < len(match); {
		j := i + 1
		for j < len(match) && match[j].tok == match[i].tok {
			j++
		}
		sb.WriteString(content[done:match[i].start])
		sb.WriteString(ins)
		done, ins = match[j-1].end, ""
		i = j
	}
	sb.WriteString(content[done:])
	out := sb.String()

	// 复核：标签原样、可见文字恰好按预期变化。原文里有未转义的 < 或 & 时，
	// 删改可能让它们拼成标签或实体，这种情况宁可不改。
	want := make([]string, 0, len(segs))
	for k, us := range segs {
		s := text(us)
		if k == seg {
			s = text(us[:at]) + normalize(clean(new)) + text(us[at+len(match):])
		}
		if s != "" {
			want = append(want, s)
		}
	}
	after := scan(out)
	var got []string
	for _, us := range segments(out, after) {
		got = append(got, text(us))
	}
	if !slices.Equal(got, want) || !slices.Equal(markup(out, after), markup(content, tokens)) {
		return "", ErrNotFound
	}
	return out, nil
}

// markup 是除文字外的全部原文记号。
func markup(content string, tokens []token) (out []string) {
	for _, t := range tokens {
		if t.typ != html.TextToken {
			out = append(out, content[t.start:t.end])
		}
	}
	return out
}
