// Package noteedit 在 vivo 笔记正文（HTML 方言，见 docs/API.md 第 6 节）上做局部修改。
// 全部是纯函数：按字节偏移改目标处，其余原文逐字节不变（从不整篇解析再序列化）。
package noteedit

import (
	stdhtml "html"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/html"
)

// token 是正文里的一段：content[start:end]。
type token struct {
	typ        html.TokenType
	name       string // 标签名（小写）
	start, end int
}

// scan 分词。相邻的文字合并成一个；末尾写了一半的标签不产生记号。
func scan(content string) []token {
	z := html.NewTokenizer(strings.NewReader(content))
	var out []token
	pos := 0
	for {
		typ := z.Next()
		n := len(z.Raw()) // 必须在 TagName 之前取，后者会改写缓冲区
		if typ == html.ErrorToken {
			return out
		}
		t := token{typ: typ, start: pos, end: pos + n}
		pos += n
		switch typ {
		case html.StartTagToken, html.EndTagToken, html.SelfClosingTagToken:
			name, _ := z.TagName()
			t.name = string(name)
			if typ == html.SelfClosingTagToken {
				t.typ = html.StartTagToken // 浏览器忽略自定义元素上的斜杠
			}
		case html.TextToken:
			if k := len(out) - 1; k >= 0 && out[k].typ == html.TextToken {
				out[k].end = t.end
				continue
			}
		}
		out = append(out, t)
	}
}

var voidTags = map[string]bool{
	"area": true, "base": true, "br": true, "col": true, "embed": true, "hr": true, "img": true,
	"input": true, "link": true, "meta": true, "source": true, "track": true, "wbr": true,
}

// 只包着文字、不打断一行的标签。
var inlineTags = map[string]bool{
	"span": true, "strong": true, "em": true, "a": true, "b": true, "i": true, "u": true, "s": true,
	"del": true, "ins": true, "strike": true, "font": true, "sup": true, "sub": true, "small": true,
	"big": true, "code": true, "label": true, "abbr": true, "mark": true,
	"vnote-mark": true, "vnote-rt": true, "vnote-rinfo": true, "vnote-underline": true, "vnote-i-jump": true,
}

// opaque 是内部文字不参与匹配和提取的元素：表格、录音等附件。
func opaque(name string) bool {
	switch name {
	case "table", "script", "style", "textarea", "title":
		return true
	case "vnote-todo":
		return false
	}
	return strings.HasPrefix(name, "vnote-") && !inlineTags[name]
}

func isList(name string) bool { return name == "ul" || name == "ol" || name == "vnote-todo" }

// frame 是尚未闭合的元素。
type frame struct {
	name string
	tok  int // 开始标签的记号下标
}

type stack []frame

// step 按记号进出栈；多余的结束标签忽略。
func (s *stack) step(t token, i int) {
	switch t.typ {
	case html.StartTagToken:
		if !voidTags[t.name] {
			*s = append(*s, frame{t.name, i})
		}
	case html.EndTagToken:
		for k := len(*s) - 1; k >= 0; k-- {
			if (*s)[k].name == t.name {
				*s = (*s)[:k]
				return
			}
		}
	}
}

func (s stack) opaque() bool {
	for _, f := range s {
		if opaque(f.name) {
			return true
		}
	}
	return false
}

// unit 是一个可见字符及它在原文中的字节范围。
type unit struct {
	r          rune
	tok        int
	start, end int
}

// visible 是可见文字的归一规则（与 notemd 一致）：零宽字符和控制字符忽略，nbsp 与换行算空格。
func visible(r rune) (rune, bool) {
	switch {
	case r == '\u200b' || r == '\ufeff' || r == '\u2060':
		return 0, false
	case r == '\u00a0' || r == '\t' || r == '\n' || r == '\r':
		return ' ', true
	case unicode.IsControl(r):
		return 0, false
	}
	return r, true
}

func normalize(s string) string {
	var sb strings.Builder
	for _, r := range s {
		if r, ok := visible(r); ok {
			sb.WriteRune(r)
		}
	}
	return sb.String()
}

// appendUnits 把文字记号 content[t.start:t.end] 拆成可见字符，解码实体并保留偏移。
func appendUnits(us []unit, content string, t token, i int) []unit {
	for p := t.start; p < t.end; {
		r, n := utf8.DecodeRuneInString(content[p:t.end])
		switch {
		case r == '&':
			if d, m := entity(content[p:t.end]); m > 0 {
				r, n = d, m
			}
		case r == '\r' && strings.HasPrefix(content[p:t.end], "\r\n"):
			n = 2
		}
		if v, ok := visible(r); ok {
			us = append(us, unit{v, i, p, p + n})
		}
		p += n
	}
	return us
}

// entity 解码 s 开头的字符引用，返回字符和占用的字节数；不是引用时返回 0。
// 少数解成两个字符的实体当作一个无法匹配的对象。
func entity(s string) (rune, int) {
	n := 1
	if n < len(s) && s[n] == '#' {
		n++
	}
	for n < len(s) && (s[n] >= '0' && s[n] <= '9' || s[n]|0x20 >= 'a' && s[n]|0x20 <= 'z') {
		n++
	}
	if n < len(s) && s[n] == ';' {
		n++
	}
	ref := s[:n]
	d := stdhtml.UnescapeString(ref)
	if d == ref {
		return 0, 0
	}
	r, size := utf8.DecodeRuneInString(d)
	switch rest := d[size:]; {
	case rest == "":
		return r, n
	case strings.HasSuffix(ref, rest): // 只匹配了前缀（如 &ltx），剩下的原样跟在后面
		return r, n - len(rest)
	}
	return '\ufffc', n
}

var escaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", "\u00a0", "&nbsp;")

// escapeText 与前端 serialize.ts 的文字转义一致。
func escapeText(s string) string { return escaper.Replace(clean(s)) }

// clean 去掉无法写进 HTML 的内容：非法 UTF-8 与控制字符（保留制表符）。
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if r != '\t' && unicode.IsControl(r) {
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, "\ufffd"))
}

func oneLine(s string) string {
	return strings.NewReplacer("\r\n", " ", "\r", " ", "\n", " ", "\u2028", " ", "\u2029", " ").Replace(s)
}
