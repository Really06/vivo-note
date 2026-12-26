package noteedit

// FromMarkdown：按行分块，输出写法与前端 serialize.ts 一致（标签嵌套顺序、style、属性顺序），
// 保证编辑器能无损往返。输入里的 HTML 一律当普通文字转义。

import (
	"regexp"
	"strconv"
	"strings"
)

var (
	fenceRe   = regexp.MustCompile("^[ \t]*(```+|~~~+)(.*)$")
	quoteRe   = regexp.MustCompile(`^(?: {0,3}>[ \t]?)+`)
	headingRe = regexp.MustCompile(`^ {0,3}(#{1,6})(?:[ \t]+(.*))?$`)
	closingRe = regexp.MustCompile(`(^|[ \t])#+[ \t]*$`)
	ruleRe    = regexp.MustCompile(`^ {0,3}(?:(?:-[ \t]*){3,}|(?:\*[ \t]*){3,}|(?:_[ \t]*){3,})$`)
	itemRe    = regexp.MustCompile(`^[ \t]*([-*+]|[0-9]{1,6}[.)])(?:[ \t]+(.*))?$`)
	taskRe    = regexp.MustCompile(`^\[([ xX])\](?:[ \t]+(.*))?$`)
	delimRe   = regexp.MustCompile(`^[ \t]*\|?[ \t]*:?-+:?[ \t]*(?:\|[ \t]*:?-+:?[ \t]*)*\|?[ \t]*$`)
)

const divider = `<vnote-divider vcolor="black" type="line" size="1"></vnote-divider>`

var headings = [...]struct{ htype, size string }{{"h1", "24px"}, {"h2", "20px"}, {"h3", "18px"}}

// writer 拼接块；相邻的同类列表项归入同一个列表。
type writer struct {
	sb   strings.Builder
	list string // 尚未闭合的列表标签
}

func (w *writer) closeList() {
	if w.list != "" {
		w.sb.WriteString("</" + w.list + ">")
		w.list = ""
	}
}

func (w *writer) block(s string) {
	w.closeList()
	w.sb.WriteString(s)
}

func (w *writer) item(tag, open, item string) {
	if w.list != tag {
		w.closeList()
		w.sb.WriteString(open)
		w.list = tag
	}
	w.sb.WriteString(item)
}

func (w *writer) paragraph(inner string) {
	w.block(`<p style="text-align: left;">` + inner + `</p>`)
}

// FromMarkdown 把 Markdown 转成正文。嵌套列表一律展平，单个换行也分段。
func FromMarkdown(md string) string {
	md = strings.NewReplacer("\r\n", "\n", "\r", "\n", "\u2028", "\n", "\u2029", "\n").Replace(md)
	lines := strings.Split(md, "\n")
	for i := range lines {
		lines[i] = clean(lines[i])
	}

	var w writer
	fence, quoted := "", false // 代码块的开始标记
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		if fence != "" {
			if quoted {
				line = quoteRe.ReplaceAllString(line, "")
			}
			if m := fenceRe.FindStringSubmatch(line); m != nil && strings.HasPrefix(m[1], fence) && strings.TrimSpace(m[2]) == "" {
				fence = ""
			} else {
				w.paragraph(render(codeLine(line)))
			}
			continue
		}
		prefix := quoteRe.FindString(line)
		line = line[len(prefix):]
		if strings.TrimSpace(line) == "" {
			continue
		}
		if m := fenceRe.FindStringSubmatch(line); m != nil && !(m[1][0] == '`' && strings.Contains(m[2], "`")) {
			fence, quoted = m[1], prefix != ""
			continue
		}
		if m := headingRe.FindStringSubmatch(line); m != nil {
			h := headings[min(len(m[1]), 3)-1]
			if runs := inline(strings.TrimSpace(closingRe.ReplaceAllString(m[2], "")), mStrong); len(runs) > 0 {
				w.block(`<p htype="` + h.htype + `">` + render(runs, h.size) + `</p>`)
			}
			continue
		}
		if ruleRe.MatchString(line) {
			w.block(divider)
			continue
		}
		if m := itemRe.FindStringSubmatch(line); m != nil {
			marker, body := m[1], strings.TrimSpace(m[2])
			if t := taskRe.FindStringSubmatch(body); t != nil {
				w.item("vnote-todo", "<vnote-todo>", todoItem(render(inline(strings.TrimSpace(t[2]), 0)), t[1] != " "))
				continue
			}
			tag, open := "ul", "<ul>"
			if marker[0] >= '0' && marker[0] <= '9' {
				tag, open = "ol", `<ol style="list-style-type: decimal;">`
				// 被打断后接着编号
				if n, _ := strconv.Atoi(marker[:len(marker)-1]); n != 1 {
					open = `<ol style="list-style-type: decimal;" start="` + strconv.Itoa(n) + `">`
				}
			}
			w.item(tag, open, `<li style="text-align: left;">`+render(inline(body, 0))+`</li>`)
			continue
		}
		if strings.Contains(line, "|") && i+1 < len(lines) {
			if next := quoteRe.ReplaceAllString(lines[i+1], ""); strings.Contains(next, "|") && delimRe.MatchString(next) {
				w.paragraph(render(tableRow(line)))
				for i += 2; i < len(lines); i++ {
					row := quoteRe.ReplaceAllString(lines[i], "")
					if !strings.Contains(row, "|") {
						break
					}
					w.paragraph(render(tableRow(row)))
				}
				i-- // 外层循环还会加一
				continue
			}
		}
		w.paragraph(render(inline(trimLine(line), 0)))
	}
	w.closeList()
	return w.sb.String()
}

// trimLine 去掉行首尾的半角空白和表示硬换行的反斜杠；全角空格缩进保留。
func trimLine(s string) string {
	s = strings.Trim(s, " \t")
	if n := len(s) - len(strings.TrimRight(s, `\`)); n%2 == 1 {
		s = strings.TrimRight(s[:len(s)-1], " \t")
	}
	return s
}

// codeLine 原样保留代码行；行首缩进换成 nbsp，手机端才不会吞掉。
func codeLine(s string) []run {
	body := strings.TrimLeft(s, " \t")
	indent := strings.ReplaceAll(s[:len(s)-len(body)], "\t", "    ")
	if s = strings.Repeat("\u00a0", len(indent)) + body; s == "" {
		return nil
	}
	return []run{{text: s}}
}

// tableRow 把一行单元格连成「a | b」。
func tableRow(row string) (out []run) {
	row = strings.Trim(row, " \t")
	row = strings.TrimPrefix(row, "|")
	if strings.HasSuffix(row, "|") && !strings.HasSuffix(row, `\|`) {
		row = row[:len(row)-1]
	}
	var cells []string
	from := 0
	for i := 0; i < len(row); i++ {
		switch row[i] {
		case '\\':
			i++
		case '|':
			cells = append(cells, row[from:i])
			from = i + 1
		}
	}
	cells = append(cells, row[from:])
	for i, c := range cells {
		if i > 0 {
			out = append(out, run{text: " | "})
		}
		out = append(out, inline(strings.TrimSpace(c), 0)...)
	}
	return out
}
