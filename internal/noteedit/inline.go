package noteedit

// 行内语法：代码、链接、图片、粗斜删、转义与实体。先切成带格式位的片段，再按固定顺序写标签。
// 强调的贴合规则只把 ASCII 标点当标点，使「中**（注）**文」这类中文写法也能识别。

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	mStrong uint8 = 1 << iota
	mEm
	mStrike
)

type run struct {
	text  string
	marks uint8
	href  string
}

var (
	safeURL  = regexp.MustCompile(`(?i)^(https?://|mailto:)`)
	angleRe  = regexp.MustCompile(`^<((?:https?://|mailto:)[^\s<>]*|[A-Za-z0-9._+-]+@[A-Za-z0-9-]+(?:\.[A-Za-z0-9-]+)+)>`)
	entityRe = regexp.MustCompile(`^&(?:#[0-9]{1,7}|#[xX][0-9a-fA-F]{1,6}|[A-Za-z][A-Za-z0-9]{1,31});`)
)

// piece 是一个片段；delim 非零时是一串待配对的 * _ ~。
type piece struct {
	run
	delim             byte
	n, orig           int
	canOpen, canClose bool
}

// inline 解析一行文字，marks 是整行自带的格式。
func inline(s string, marks uint8) []run {
	var out []run
	parseInline(s, marks, "", 0, &out)
	return out
}

// brackets 一次扫描配好方括号（跳过转义和代码），避免反复向后查找。
func brackets(s string) map[int]int {
	pairs := map[int]int{}
	var open []int
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '`':
			_, end := codeSpan(s, i)
			i = end - 1
		case '[':
			open = append(open, i)
		case ']':
			if k := len(open) - 1; k >= 0 {
				pairs[open[k]] = i
				open = open[:k]
			}
		}
	}
	return pairs
}

// codeSpan 解析从 i 开始的反引号串：成对时返回内容和结束位置；否则内容为反引号本身。
func codeSpan(s string, i int) (string, int) {
	n := 1
	for i+n < len(s) && s[i+n] == '`' {
		n++
	}
	for j := i + n; j < len(s); {
		k := strings.IndexByte(s[j:], '`')
		if k < 0 {
			break
		}
		j += k
		m := 1
		for j+m < len(s) && s[j+m] == '`' {
			m++
		}
		if m == n {
			code := s[i+n : j]
			if len(code) > 2 && code[0] == ' ' && code[len(code)-1] == ' ' {
				code = code[1 : len(code)-1]
			}
			return code, j + m
		}
		j += m
	}
	return s[i : i+n], i + n
}

// linkTarget 解析紧跟在 ] 后的 (地址 "标题")，返回地址和结束位置。
func linkTarget(s string, i int) (string, int, bool) {
	if i >= len(s) || s[i] != '(' {
		return "", 0, false
	}
	i++
	for i < len(s) && s[i] == ' ' {
		i++
	}
	var dest string
	if i < len(s) && s[i] == '<' {
		k := strings.IndexByte(s[i:], '>')
		if k < 0 {
			return "", 0, false
		}
		dest, i = s[i+1:i+k], i+k+1
	} else {
		from, depth := i, 0
	scan:
		for ; i < len(s); i++ {
			switch s[i] {
			case '\\':
				i++
			case ' ':
				break scan
			case '(':
				depth++
			case ')':
				if depth == 0 {
					break scan
				}
				depth--
			}
		}
		i = min(i, len(s))
		dest = s[from:i]
	}
	for i < len(s) && s[i] == ' ' {
		i++
	}
	if i < len(s) && (s[i] == '"' || s[i] == '\'') {
		k := strings.IndexByte(s[i+1:], s[i])
		if k < 0 {
			return "", 0, false
		}
		i += k + 2
		for i < len(s) && s[i] == ' ' {
			i++
		}
	}
	if i >= len(s) || s[i] != ')' {
		return "", 0, false
	}
	return dest, i + 1, true
}

func asciiPunct(r rune) bool { return r < 128 && (unicode.IsPunct(r) || unicode.IsSymbol(r)) }

func unescape(s string) string {
	var sb strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) && asciiPunct(rune(s[i+1])) {
			i++
		}
		sb.WriteByte(s[i])
	}
	return sb.String()
}

// parseInline 把 s 解析到 out。depth 限制链接文字的嵌套层数。
func parseInline(s string, marks uint8, href string, depth int, out *[]run) {
	var ps []piece
	var text strings.Builder
	flush := func() {
		if text.Len() > 0 {
			ps = append(ps, piece{run: run{text: text.String(), marks: marks, href: href}})
			text.Reset()
		}
	}
	pairs := brackets(s)
	for i := 0; i < len(s); {
		c := s[i]
		switch c {
		case '\\':
			if i+1 < len(s) && asciiPunct(rune(s[i+1])) {
				i++
			}
			text.WriteByte(s[i])
			i++
			continue
		case '`':
			code, end := codeSpan(s, i)
			text.WriteString(code)
			i = end
			continue
		case '&':
			if ref := entityRe.FindString(s[i:]); ref != "" {
				if r, n := entity(ref); n > 0 && r != '\ufffc' {
					text.WriteString(clean(string(r)))
					i += n
					continue
				}
			}
		case '<':
			if strings.HasPrefix(s[i:], "<!-- -->") { // notemd 用来隔开定界符的空注释
				flush()
				i += len("<!-- -->")
				continue
			}
			if m := angleRe.FindStringSubmatch(s[i:]); m != nil {
				url := m[1]
				if !safeURL.MatchString(url) {
					url = "mailto:" + url
				}
				flush()
				if href != "" {
					url = href
				}
				ps = append(ps, piece{run: run{text: m[1], marks: marks, href: url}})
				i += len(m[0])
				continue
			}
		case '!', '[':
			open := i
			if c == '!' {
				open++
			}
			if open < len(s) && s[open] == '[' && depth < 8 {
				if end, ok := pairs[open]; ok {
					if dest, next, ok := linkTarget(s, end+1); ok {
						flush()
						link := href
						if url := strings.TrimSpace(clean(unescape(dest))); c == '[' && link == "" && safeURL.MatchString(url) {
							link = url
						}
						var sub []run
						parseInline(s[open+1:end], marks, link, depth+1, &sub)
						for _, r := range sub {
							ps = append(ps, piece{run: r})
						}
						i = next
						continue
					}
				}
			}
		case '*', '_', '~':
			n := 1
			for i+n < len(s) && s[i+n] == c {
				n++
			}
			prev, next := ' ', ' '
			if i > 0 {
				prev, _ = utf8.DecodeLastRuneInString(s[:i])
			}
			if i+n < len(s) {
				next, _ = utf8.DecodeRuneInString(s[i+n:])
			}
			left := !unicode.IsSpace(next) && (!asciiPunct(next) || unicode.IsSpace(prev) || unicode.IsPunct(prev))
			right := !unicode.IsSpace(prev) && (!asciiPunct(prev) || unicode.IsSpace(next) || unicode.IsPunct(next))
			canOpen, canClose := left, right
			if c == '_' { // 下划线不在词中间生效
				canOpen = left && (!right || unicode.IsPunct(prev))
				canClose = right && (!left || unicode.IsPunct(next))
			}
			if c == '~' && n != 2 { // 单个 ~ 常用作「3~5」
				canOpen, canClose = false, false
			}
			flush()
			ps = append(ps, piece{run: run{marks: marks, href: href}, delim: c, n: n, orig: n, canOpen: canOpen, canClose: canClose})
			i += n
			continue
		}
		text.WriteByte(c)
		i++
	}
	flush()
	emphasis(ps)
	for _, p := range ps {
		if p.delim != 0 {
			p.text = strings.Repeat(string(p.delim), p.n)
		}
		if p.text != "" {
			*out = append(*out, p.run)
		}
	}
}

// emphasis 按 CommonMark 的算法配对定界符，给中间的片段加格式。
func emphasis(ps []piece) {
	openers := map[byte][]int{}
	for i := range ps {
		c := &ps[i]
		if c.delim == 0 {
			continue
		}
		for c.canClose && c.n > 0 {
			list := openers[c.delim]
			k := len(list) - 1
			for ; k >= 0; k-- {
				o := &ps[list[k]]
				// 「3 的倍数」规则
				if !((o.canClose || c.canOpen) && (o.orig+c.orig)%3 == 0 && (o.orig%3 != 0 || c.orig%3 != 0)) {
					break
				}
			}
			if k < 0 {
				break
			}
			from := list[k]
			o := &ps[from]
			use, mark := 1, mEm
			switch {
			case c.delim == '~':
				use, mark = 2, mStrike
			case o.n >= 2 && c.n >= 2:
				use, mark = 2, mStrong
			}
			for j := from + 1; j < i; j++ {
				ps[j].marks |= mark
			}
			o.n -= use
			c.n -= use
			// 夹在中间的开始符作废
			for d, l := range openers {
				for len(l) > 0 && l[len(l)-1] > from {
					l = l[:len(l)-1]
				}
				openers[d] = l
			}
			if o.n == 0 {
				openers[c.delim] = openers[c.delim][:len(openers[c.delim])-1]
			}
		}
		if c.canOpen && c.n > 0 {
			openers[c.delim] = append(openers[c.delim], i)
		}
	}
}

type tag struct{ open, close string }

var attrEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", "\u00a0", "&nbsp;", `"`, "&quot;")

// render 写出行内内容。嵌套顺序与开合算法同 serialize.ts：link, strong, em, font_size, strike。
// size 是字号，缺省 16px。
func render(runs []run, size ...string) string {
	font := "16px"
	if len(size) > 0 {
		font = size[0]
	}
	span := tag{`<span style="font-size: ` + font + `;">`, "</span>"}
	if len(runs) == 0 {
		return span.open + span.close
	}
	var sb strings.Builder
	var open, next []tag
	moveTo := func(tags []tag) {
		keep := 0
		for keep < len(open) && keep < len(tags) && open[keep] == tags[keep] {
			keep++
		}
		for i := len(open) - 1; i >= keep; i-- {
			sb.WriteString(open[i].close)
		}
		for _, t := range tags[keep:] {
			sb.WriteString(t.open)
		}
		open = append(open[:0], tags...)
	}
	for _, r := range runs {
		next = next[:0]
		marks := r.marks
		if r.href != "" {
			next = append(next, tag{`<a href="` + attrEscaper.Replace(r.href) + `">`, "</a>"})
		}
		if marks&mStrong != 0 {
			next = append(next, tag{"<strong>", "</strong>"})
		}
		if marks&mEm != 0 {
			next = append(next, tag{"<em>", "</em>"})
		}
		next = append(next, span)
		if marks&mStrike != 0 {
			next = append(next, tag{`<span style="text-decoration: line-through;">`, "</span>"})
		}
		moveTo(next)
		sb.WriteString(escapeText(r.text))
	}
	moveTo(nil)
	return sb.String()
}
