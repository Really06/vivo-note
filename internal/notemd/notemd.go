// Package notemd 把 vivo 笔记正文（HTML 方言，见 docs/API.md 第 6 节）转成 Markdown。
package notemd

import (
	"html"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	nethtml "golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// Options 控制转换结果。
type Options struct {
	// Image 返回图片在 Markdown 中的地址；返回 "" 时输出「[图片：文件名]」。guid 可能为空，正文图片通常只有 filename。
	Image func(filename, guid string) string
}

// ToMarkdown 把正文转成 Markdown。非空结果以单个换行结尾，空正文返回空串。
func ToMarkdown(content string, opt Options) (md string) {
	// 解析器拒绝过深嵌套等情况，或本包出错时，退回纯文本，保证不丢文字。
	defer func() {
		if recover() != nil {
			md = plainFallback(content)
		}
	}()
	body := &nethtml.Node{Type: nethtml.ElementNode, Data: "body", DataAtom: atom.Body}
	nodes, err := nethtml.ParseFragment(strings.NewReader(content), body)
	if err != nil {
		return plainFallback(content)
	}
	w := &walker{opt: &opt}
	for _, n := range nodes {
		w.node(n, state{})
	}
	w.flush(0)
	return finish(join(w.blocks, false))
}

func finish(s string) string {
	if s = strings.TrimRight(s, " \n"); s == "" {
		return ""
	}
	return s + "\n"
}

var (
	fallbackBreak = regexp.MustCompile(`(?i)</(?:p|div|li|todo-item|table-tr|h[1-6])>|<br\s*/?>`)
	fallbackTag   = regexp.MustCompile(`<[/!?a-zA-Z](?:[^<>"']|"[^"]*"|'[^']*')*>`)
)

// plainFallback 不解析结构，只去掉标签，逐行作为段落输出。
func plainFallback(content string) string {
	s := fallbackTag.ReplaceAllString(fallbackBreak.ReplaceAllString(content, "\n"), "")
	var blocks []block
	for _, line := range strings.Split(html.UnescapeString(s), "\n") {
		w := &walker{opt: &Options{}}
		w.text(line, state{})
		w.flush(0)
		blocks = append(blocks, w.blocks...)
	}
	return finish(join(blocks, false))
}

// block 是一个已渲染好的块。
type block struct {
	text string
	list bool
	gap  bool // 前面有空段落
	next int  // 有序列表的下一个编号，其它块为 0
}

// join 拼接块：块间空一行；紧挨着的列表之间只换行。item 表示列表项内部，子列表紧跟文字。
func join(blocks []block, item bool) string {
	var sb strings.Builder
	for i, b := range blocks {
		if i > 0 {
			if b.list && !b.gap && (item || blocks[i-1].list) {
				sb.WriteString("\n")
			} else {
				sb.WriteString("\n\n")
			}
		}
		sb.WriteString(b.text)
	}
	return sb.String()
}

// walker 遍历 DOM：行内内容攒在 units 里，遇到块边界时渲染成 block。
type walker struct {
	opt     *Options
	blocks  []block
	units   []unit
	links   []string // unit.link-1 → href
	gap     bool
	inline  bool // 处于段落、列表项、单元格内部：图片与附件留在行内
	oneLine bool // 标题、单元格：换行变空格
}

// state 是从祖先元素继承的行内格式。
type state struct {
	marks uint8
	link  int32
}

func (w *walker) push(b block) {
	b.gap, w.gap = w.gap, false
	w.blocks = append(w.blocks, b)
}

// flush 把攒下的行内内容输出为段落，heading>0 时为标题。
func (w *walker) flush(heading int) bool {
	units := w.units
	w.units = nil
	if heading > 0 {
		for i := range units {
			units[i].marks &^= strong // 标题本身即加粗
		}
	}
	s := renderInline(units, w.links, w.oneLine || heading > 0)
	if s == "" {
		return false
	}
	if heading > 0 {
		s = strings.Repeat("#", heading) + " " + s
	}
	w.push(block{text: s})
	return true
}

func (w *walker) text(s string, st state) {
	for _, r := range s {
		switch {
		case r == '\u200b' || r == '\ufeff' || r == '\u2060':
			continue
		case r == '\u00a0' || r == '\t' || r == '\n' || r == '\r':
			r = ' '
		case unicode.IsControl(r):
			continue
		}
		w.units = append(w.units, unit{r: r, marks: st.marks, link: st.link})
	}
}

// atom 插入一段不再转义的 Markdown。
func (w *walker) atom(md string, st state) {
	w.units = append(w.units, unit{r: '\ufffc', atom: md, marks: st.marks, link: st.link})
}

func (w *walker) children(n *nethtml.Node, st state) {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		w.node(c, st)
	}
}

func attr(n *nethtml.Node, name string) string {
	for _, a := range n.Attr {
		if a.Key == name {
			return a.Val
		}
	}
	return ""
}

// 附件类元素的占位名称。
var media = map[string]string{
	"vnote-audio": "录音", "vnote-audio2": "音频", "vnote-video": "视频", "vnote-doc": "文档",
	"vnote-location": "位置", "vnote-shorthand": "速记", "vnote-hdw": "手写", "vnote-transfer": "转存内容",
}

// 只包着文字或纯装饰的元素。
var inlineTags = map[string]bool{
	"span": true, "font": true, "u": true, "sup": true, "sub": true, "small": true, "big": true, "code": true,
	"label": true, "ins": true, "abbr": true, "vnote-rt": true, "vnote-rinfo": true, "vnote-underline": true,
	"vnote-i-jump": true, "vnote-font": true, "vnote-symbol": true,
}

var lineThrough = regexp.MustCompile(`(?i)text-decoration[a-z-]*\s*:[^;]*line-through`)

func (w *walker) node(n *nethtml.Node, st state) {
	switch n.Type {
	case nethtml.TextNode:
		// 块之间的排版空白不算内容
		if !w.inline && len(w.units) == 0 && strings.Trim(n.Data, " \t\r\n") == "" {
			return
		}
		w.text(n.Data, st)
		return
	case nethtml.ElementNode:
	default:
		return
	}
	if lineThrough.MatchString(attr(n, "style")) {
		st.marks |= strike
	}
	tag := n.Data
	switch tag {
	case "script", "style":
	case "strong", "b":
		st.marks |= strong
		w.children(n, st)
	case "em", "i":
		st.marks |= em
		w.children(n, st)
	case "s", "del", "strike":
		st.marks |= strike
		w.children(n, st)
	case "vnote-mark", "mark":
		st.marks |= highlight
		w.children(n, st)
	case "a":
		if href := strings.TrimSpace(attr(n, "href")); href != "" {
			// 相邻的同地址链接合并
			if k := len(w.units); k > 0 && w.units[k-1].link > 0 && w.links[w.units[k-1].link-1] == href {
				st.link = w.units[k-1].link
			} else {
				w.links = append(w.links, href)
				st.link = int32(len(w.links))
			}
		}
		w.children(n, st)
	case "br":
		w.units = append(w.units, unit{r: '\n', marks: st.marks, link: st.link})
	case "p", "h1", "h2", "h3", "h4", "h5", "h6":
		w.paragraph(n, st)
	case "ul", "ol", "vnote-todo":
		w.flush(0)
		w.list(n, listItems(n), st)
	case "li", "todo-item": // 脱离列表的单项
		w.flush(0)
		w.list(n, []*nethtml.Node{n}, st)
	case "vnote-table", "table":
		w.table(n, st)
	case "vnote-divider", "hr":
		w.flush(0)
		w.push(block{text: "---"})
		w.children(n, st)
	case "vnote-image":
		w.leaf(n, st, w.image(n))
	default:
		if label, ok := media[tag]; ok {
			w.leaf(n, st, placeholder(label, mediaName(n)))
			return
		}
		if inlineTags[tag] {
			w.children(n, st)
			return
		}
		if strings.HasPrefix(tag, "vnote-") && n.FirstChild == nil {
			label := "暂不支持的内容"
			name := mediaName(n)
			if name != "" {
				label = "附件"
			}
			w.leaf(n, st, placeholder(label, name))
			return
		}
		// 未知容器：保留其中内容
		if !w.inline {
			w.flush(0)
			defer w.flush(0)
		}
		w.children(n, st)
	}
}

// leaf 输出图片或附件占位；其子内容（如录音转写）接在后面。
func (w *walker) leaf(n *nethtml.Node, st state, md string) {
	if !w.inline {
		w.flush(0)
	}
	w.atom(md, st)
	if !w.inline {
		w.flush(0)
	}
	w.children(n, st)
}

func mediaName(n *nethtml.Node) string {
	for _, k := range []string{"name", "filename", "loc"} {
		if v := attr(n, k); v != "" {
			return v
		}
	}
	return ""
}

var nameEscaper = strings.NewReplacer(`\`, `\\`, "[", `\[`, "]", `\]`, "`", "\\`", "<", `\<`, "\r", " ", "\n", " ")

func placeholder(label, name string) string {
	if name != "" {
		label += "：" + nameEscaper.Replace(name)
	}
	return "[" + label + "]"
}

func (w *walker) image(n *nethtml.Node) string {
	filename := attr(n, "filename")
	if w.opt.Image != nil {
		if addr := w.opt.Image(filename, attr(n, "guid")); addr != "" {
			return "![](" + destination(addr) + ")"
		}
	}
	return placeholder("图片", filename)
}

// destination 把地址写成链接目标，含空格或括号不配对时用尖括号包裹。
func destination(u string) string {
	u = strings.NewReplacer("\r", "", "\n", "", "\t", "%09", `\`, `\\`).Replace(u)
	depth, plain := 0, true
	for _, r := range u {
		switch r {
		case ' ', '<', '>':
			plain = false
		case '(':
			depth++
		case ')':
			depth--
			plain = plain && depth >= 0
		}
	}
	if plain && depth == 0 {
		return u
	}
	return "<" + strings.NewReplacer("<", "%3C", ">", "%3E").Replace(u) + ">"
}

func (w *walker) paragraph(n *nethtml.Node, st state) {
	level := 0
	if h := attr(n, "htype"); len(h) == 2 && h[0] == 'h' && h[1] >= '1' && h[1] <= '6' {
		level = int(h[1] - '0')
	} else if len(n.Data) == 2 && n.Data[0] == 'h' {
		level = int(n.Data[1] - '0')
	}
	w.flush(0)
	was, before := w.inline, len(w.blocks)
	w.inline = true
	w.children(n, st)
	w.inline = was
	if !w.flush(level) && len(w.blocks) == before {
		w.gap = true
	}
}

func isList(n *nethtml.Node) bool {
	return n.Type == nethtml.ElementNode && (n.Data == "ul" || n.Data == "ol" || n.Data == "vnote-todo")
}

// listItems 返回列表的各项；直接嵌在列表里的子列表并入前一项。
func listItems(list *nethtml.Node) []*nethtml.Node {
	var items []*nethtml.Node
	for c := list.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == nethtml.ElementNode || c.Type == nethtml.TextNode && strings.TrimSpace(c.Data) != "" {
			items = append(items, c)
		}
	}
	return items
}

func (w *walker) list(list *nethtml.Node, items []*nethtml.Node, st state) {
	ordered := list.Data == "ol"
	num := 1
	if ordered {
		if v, err := strconv.Atoi(attr(list, "start")); err == nil && v >= 0 && v < 1e8 {
			num = v
		} else if k := len(w.blocks); k > 0 && !w.gap && w.blocks[k-1].next > 0 {
			num = w.blocks[k-1].next // 紧挨着的有序列表接着编号
		}
	}
	var lines []string
	indent := ""
	for _, it := range items {
		sub := &walker{opt: w.opt, inline: true, oneLine: w.oneLine, links: w.links}
		nested := isList(it) && len(lines) > 0 // 子列表直接放在列表里
		if it.Type == nethtml.ElementNode && (it.Data == "li" || it.Data == "todo-item") {
			sub.children(it, st)
		} else {
			sub.node(it, st)
		}
		sub.flush(0)
		w.links = sub.links
		if nested {
			lines = append(lines, indentLines(join(sub.blocks, true), indent, indent))
			continue
		}
		marker := "- "
		if ordered {
			marker = strconv.Itoa(num) + ". "
			num++
		}
		indent = strings.Repeat(" ", len(marker))
		if list.Data == "vnote-todo" || it.Data == "todo-item" {
			box := "[ ] "
			if attr(it, "done") == "true" {
				box = "[x] "
			}
			marker += box
		}
		body := join(sub.blocks, true)
		if marker == "- " && dashes.MatchString(body) {
			body = `\` + body // 否则「- --」会变成分隔线
		}
		if len(sub.blocks) > 0 && sub.blocks[0].list {
			body = "\n" + body
		}
		lines = append(lines, indentLines(body, marker, indent))
	}
	if len(lines) == 0 {
		return
	}
	b := block{text: strings.Join(lines, "\n"), list: true}
	if ordered {
		b.next = num
	}
	w.push(b)
}

var dashes = regexp.MustCompile(`^-(?: *-)+ *(?:\n|\\\n|$)`)

// indentLines 给首行加 first，其余非空行加 rest。
func indentLines(s, first, rest string) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		switch {
		case i == 0:
			lines[i] = strings.TrimRight(first+l, " ")
		case l != "":
			lines[i] = rest + l
		}
	}
	return strings.Join(lines, "\n")
}

func (w *walker) table(n *nethtml.Node, st state) {
	w.flush(0)
	var rows [][]string
	var collect func(*nethtml.Node)
	cell := func(nodes ...*nethtml.Node) string {
		sub := &walker{opt: w.opt, inline: true, oneLine: true, links: w.links}
		for _, c := range nodes {
			sub.children(c, st)
		}
		sub.flush(0)
		w.links = sub.links
		parts := make([]string, len(sub.blocks))
		for i, b := range sub.blocks {
			parts[i] = b.text
		}
		return strings.ReplaceAll(strings.ReplaceAll(strings.Join(parts, " "), "\n", " "), "|", `\|`)
	}
	collect = func(p *nethtml.Node) {
		for c := p.FirstChild; c != nil; c = c.NextSibling {
			switch c.Data {
			case "tbody", "thead", "tfoot":
				collect(c)
			case "table-tr", "tr":
				var row []string
				for d := c.FirstChild; d != nil; d = d.NextSibling {
					if d.Type == nethtml.ElementNode {
						row = append(row, cell(d))
					} else {
						w.node(d, st)
					}
				}
				rows = append(rows, row)
			default:
				w.node(c, st) // 行以外的内容放在表格前面，不丢弃
			}
		}
	}
	collect(n)
	w.flush(0)

	cols := 0
	for _, r := range rows {
		cols = max(cols, len(r))
	}
	if cols == 0 {
		return
	}
	var lines []string
	for i, r := range rows {
		r = append(r, slices.Repeat([]string{""}, cols-len(r))...)
		lines = append(lines, "| "+strings.Join(r, " | ")+" |")
		if i == 0 {
			lines = append(lines, "|"+strings.Repeat(" --- |", cols))
		}
	}
	w.push(block{text: strings.Join(lines, "\n")})
}
