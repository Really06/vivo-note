package notemd

// 行内渲染：每个字符是一个 unit，带格式位；按「跨度最长的格式在外」递归嵌套，
// 因此相邻同类格式自然合并。CommonMark 要求定界符「左/右贴合」，例如 中**（注）**文 不会被识别，
// 这里的做法是把紧贴定界符的标点移到格式外：中（**注**）文。
// 另外，有些 * 的组合会被配错对（见 ambiguous），这种位置先写一个空注释 <!-- --> 隔开。

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// 格式位。跨度相同时序号小的在外层。
const (
	highlight uint8 = 1 << iota
	strong
	em
	strike

	stars = strong | em // 共用定界符 *
)

var delimiters = map[uint8]string{highlight: "==", strong: "**", em: "*", strike: "~~"}

type unit struct {
	r       rune   // '\n' 是换行
	atom    string // 非空时原样输出（图片、占位文字）
	marks   uint8
	blocked uint8 // 链接整体不能被这些格式从外面包住（格式移到链接内部）
	link    int32 // 0 表示不在链接里
	esc     bool
}

func (u *unit) space() bool { return u.atom == "" && unicode.IsSpace(u.r) }

// 定界符旁边字符的类别。
type class uint8

const (
	cSpace class = iota
	cPunct
	cOther
)

// outer 是定界符外侧字符的类别。非 ASCII 符号（emoji 等）按普通字符算，兼容新旧两版 CommonMark。
func (u *unit) outer() class {
	switch {
	case u.atom != "" || u.esc:
		return cPunct
	case unicode.IsSpace(u.r):
		return cSpace
	case unicode.IsPunct(u.r) || u.r < 128 && unicode.IsSymbol(u.r):
		return cPunct
	}
	return cOther
}

// punctInside 是定界符内侧是否算标点（从宽，含全部符号）。
func (u *unit) punctInside() bool {
	return u.atom != "" || u.esc || unicode.IsPunct(u.r) || unicode.IsSymbol(u.r)
}

type renderer struct {
	sb      strings.Builder
	links   []string
	oneLine bool
	last    class // 已输出的最后一个字符
	pre     class // 末尾那串 * 之前的字符（相邻的 * 会连成一串判断）

	starClosed bool // 末尾是 * 结束符
	starOpened bool // 末尾是 * 开始符
	triple     bool // 最外层 * 范围是以 *** 开头的
	backslash  bool // 末尾是正文里的反斜杠
}

// ambiguous 判断此处写入 * 开始符是否会被解析器配错：紧跟在 * 结束符后面；
// 或在以 *** 开头的范围内部夹在文字中间重新开始（会被当成结束符）。
func (r *renderer) ambiguous(m, applied uint8) bool {
	return m&stars != 0 && (r.starClosed || r.triple && applied&stars != 0 && !r.starOpened && r.pre == cOther)
}

func renderInline(units []unit, links []string, oneLine bool) string {
	if oneLine {
		for i := range units {
			if units[i].r == '\n' && units[i].atom == "" {
				units[i].r = ' '
			}
		}
	}
	units = trimLines(units)
	if len(units) == 0 {
		return ""
	}
	escape(units, oneLine)
	r := &renderer{links: links, oneLine: oneLine}
	r.render(units, 0, false, cSpace)
	return r.sb.String()
}

// trimLines 去掉首尾换行与每行首尾的半角空格（全角缩进保留），并把链接首尾的空格移到链接外。
func trimLines(units []unit) []unit {
	blank := func(u unit) bool { return u.atom == "" && (u.r == ' ' || u.r == '\n') }
	out := units[:0]
	visible := false
	for _, u := range units {
		visible = visible || !u.space()
		if blank(u) {
			if len(out) == 0 || out[len(out)-1].r == '\n' && u.r == ' ' {
				continue
			}
			if u.r == '\n' {
				for len(out) > 0 && out[len(out)-1].r == ' ' {
					out = out[:len(out)-1]
				}
			}
		}
		out = append(out, u)
	}
	if !visible {
		return nil
	}
	for len(out) > 0 && blank(out[len(out)-1]) {
		out = out[:len(out)-1]
	}
	for i := 1; i < len(out); i++ {
		if out[i].space() && out[i].link != out[i-1].link {
			out[i].link = 0
		}
	}
	for i := len(out) - 2; i >= 0; i-- {
		if out[i].space() && out[i].link != out[i+1].link {
			out[i].link = 0
		}
	}
	return out
}

// tokenEnd 返回从 i 开始的一个整体的结束位置：单个字符，或链接外层看到的整条链接。
func tokenEnd(us []unit, i int, inLink bool) int {
	j := i + 1
	if !inLink && us[i].link != 0 {
		for j < len(us) && us[j].link == us[i].link {
			j++
		}
	}
	return j
}

// common 是整个整体都带有且允许在本层包裹的格式。
func common(us []unit, i int, inLink bool) uint8 {
	end := tokenEnd(us, i, inLink)
	m := us[i].marks
	for _, u := range us[i+1 : end] {
		m &= u.marks
	}
	if !inLink {
		m &^= us[i].blocked
	}
	return m
}

func (r *renderer) write(s string, c class) {
	r.sb.WriteString(s)
	r.last, r.pre = c, c
	r.starClosed, r.starOpened, r.backslash = false, false, false
}

func (r *renderer) delimiter(m uint8) {
	r.sb.WriteString(delimiters[m])
	if m&stars == 0 {
		r.pre = cPunct
	}
	r.last = cPunct
	r.starClosed, r.starOpened, r.backslash = false, false, false
}

// render 输出 us；applied 是外层已打开的格式，after 是 us 之后紧跟字符的类别。
func (r *renderer) render(us []unit, applied uint8, inLink bool, after class) {
	for i := 0; i < len(us); {
		end := tokenEnd(us, i, inLink)
		if end-i > 1 || !us[i].space() {
			if m, j := longest(us, i, applied, inLink); m != 0 {
				if j = r.fit(us, i, j, m, applied, inLink, after); j > i {
					next := nextClass(us, j, applied, inLink, after)
					if r.ambiguous(m, applied) {
						r.write("<!-- -->", cPunct)
					}
					r.triple = r.triple || m&stars != 0 && r.starOpened
					r.delimiter(m)
					r.starOpened = m&stars != 0
					inner := cPunct
					if m&stars != 0 {
						inner = next // 内层的 * 会和这里的结束符连成一串
					}
					r.render(us[i:j], applied|m, inLink, inner)
					r.delimiter(m)
					r.starClosed = m&stars != 0
					r.triple = r.triple && applied&stars != 0
					i = j
				}
				continue // j==i 时相应格式已从该处去掉，重新选择
			}
		}
		u := &us[i]
		switch {
		case !inLink && u.link != 0:
			next := after
			if end < len(us) {
				next = us[end].outer()
			}
			r.link(us[i:end], applied, next)
		case u.atom != "":
			r.write(u.atom, cPunct)
		case u.r == '\n':
			if r.backslash {
				r.write("  \n", cSpace) // \\\ 加换行有的解析器不认
			} else {
				r.write("\\\n", cSpace)
			}
		default:
			c := u.outer()
			if u.esc {
				r.sb.WriteByte('\\')
			}
			r.write(string(u.r), c)
			r.backslash = u.r == '\\'
		}
		i = end
	}
}

// longest 选出在 i 处开始、延续最远的格式。
func longest(us []unit, i int, applied uint8, inLink bool) (best uint8, bestEnd int) {
	have := common(us, i, inLink) &^ applied
	for m := highlight; m <= strike; m <<= 1 {
		if have&m == 0 {
			continue
		}
		j := i
		for j < len(us) && common(us, j, inLink)&m != 0 {
			j = tokenEnd(us, j, inLink)
		}
		if j > bestEnd {
			best, bestEnd = m, j
		}
	}
	return
}

// fit 收缩格式 m 的范围 [i,j)，使两端定界符能被识别。返回新的 j；返回 i 表示 i 处已放弃该格式。
func (r *renderer) fit(us []unit, i, j int, m, applied uint8, inLink bool, after class) int {
	// ==高亮== 不是 CommonMark 语法，没有贴合要求
	if m != highlight {
		prev := r.last
		if m&stars != 0 {
			prev = r.pre
			if r.ambiguous(m, applied) {
				prev = cPunct // 会先写入 <!-- -->
			}
		}
		// *** 范围内部，两侧都是标点的开始符也会被当成结束符
		both := m&stars != 0 && applied&stars != 0 && r.triple && !r.starOpened && prev != cSpace
		if (prev == cOther || both) && innerPunct(us, i, m, applied, inLink) || literalTilde(&us[i], m) {
			drop(us, i, m, inLink)
			return i
		}
	}
	for j > i {
		k := j - 1
		if !inLink && us[k].link != 0 {
			for k > i && us[k-1].link == us[k].link {
				k--
			}
		}
		switch {
		case j-k == 1 && us[k].space():
		case literalTilde(&us[k], m), m != highlight && innerPunct(us, k, m, applied, inLink) && nextClass(us, j, applied, inLink, after) == cOther:
			drop(us, k, m, inLink)
		default:
			return j
		}
		j = k
	}
	return i
}

// literalTilde：正文里的 ~ 紧贴 ~~ 时部分解析器认不出删除线，把它移到格式外。
func literalTilde(u *unit, m uint8) bool { return m == strike && u.atom == "" && u.r == '~' }

func drop(us []unit, i int, m uint8, inLink bool) {
	if !inLink && us[i].link != 0 {
		us[i].blocked |= m
	} else {
		us[i].marks &^= m
	}
}

// otherFamily 判断 rest 里是否有与 m 定界字符不同的格式。
func otherFamily(m, rest uint8) bool {
	if m&stars != 0 {
		return rest&^stars != 0
	}
	return rest&^m != 0
}

func innerPunct(us []unit, i int, m, applied uint8, inLink bool) bool {
	if !inLink && us[i].link != 0 {
		return true
	}
	return otherFamily(m, common(us, i, inLink)&^(applied|m)) || us[i].punctInside()
}

// nextClass 是 m 的结束定界符后面那个字符的类别。
func nextClass(us []unit, j int, applied uint8, inLink bool, after class) class {
	if j == len(us) {
		return after
	}
	u := &us[j]
	switch {
	case u.space():
		return cSpace
	case !inLink && u.link != 0, common(us, j, inLink)&^applied != 0: // 链接、另一个定界符或 <!-- -->
		return cPunct
	}
	return u.outer()
}

var autolink = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]{1,31}:[^\s<>]*$`)

func (r *renderer) link(us []unit, applied uint8, after class) {
	href := r.links[us[0].link-1]
	var text strings.Builder
	plain := true
	for _, u := range us {
		plain = plain && u.atom == "" && u.marks&^applied == 0
		text.WriteRune(u.r)
	}
	if s := text.String(); plain && (s == href || "mailto:"+s == href) && autolink.MatchString(href) {
		r.write("<"+s+">", cPunct)
		return
	}
	// 地址文本里的字符按链接文字重新转义
	for i := range us {
		if c := us[i].r; us[i].atom == "" && (c == '[' || c == ']') {
			us[i].esc = true
		}
	}
	r.write("[", cPunct)
	r.render(us, applied, true, cPunct)
	r.write("]("+destination(href)+")", cPunct)
}

var (
	urlRe    = regexp.MustCompile(`(?i)(?:https?://|www\.)[A-Za-z0-9\-._~:/?#\[\]@!$&'()*+,;=%]+`)
	entityRe = regexp.MustCompile(`^&(?:#[0-9]{1,7}|#[xX][0-9a-fA-F]{1,6}|[A-Za-z][A-Za-z0-9]{1,31});`)
	tagLike  = regexp.MustCompile(`^<(?:[A-Za-z/!?][^<>]*>|[0-9][^ <>]*@[^ <>]+>)`) // 只有写全了的标签和邮箱

	// 行首会被当成块语法的写法；第一个分组（若有）的结尾处是要转义的字符
	lineStarts = []*regexp.Regexp{
		regexp.MustCompile(`^#{1,6}(?: |$)`),
		regexp.MustCompile(`^>`),
		regexp.MustCompile(`^[-+*](?: |$)`),
		regexp.MustCompile(`^([0-9]{1,9})[.)](?: |$)`),
		regexp.MustCompile(`^(?:-(?: *-){2,}|\*(?: *\*){2,}|_(?: *_){2,}) *$`),
		regexp.MustCompile("^(?:```|~~~)"),
		regexp.MustCompile(`^\[[ xX]\](?: |$)`),
		regexp.MustCompile(`^<[A-Za-z/!?]`), // HTML 块
	}
	refDefinition = regexp.MustCompile(`^\[[^\]]*\]:`)
	// 只有换行之后才有意义：setext 标题下划线、表格分隔行
	continuation = regexp.MustCompile(`^(?:=+ *$|-+ *$|\|? *:?-+:? *(?:\| *:?-*:? *)*$)`)
)

// escape 标记需要加反斜杠的字符，只处理真会被解释成语法的位置。
func escape(us []unit, oneLine bool) {
	plain := make([]rune, len(us))
	var used uint8
	backticks := 0
	for i, u := range us {
		plain[i] = u.r
		used |= u.marks
		if u.r == '`' {
			backticks++
		}
	}
	s := string(plain)
	// 网址内部不转义
	inURL := make([]bool, len(us))
	at, pos := 0, 0
	for _, m := range urlRe.FindAllStringIndex(s, -1) {
		at += utf8.RuneCountInString(s[pos:m[0]])
		end := at + utf8.RuneCountInString(s[m[0]:m[1]])
		for k := at; k < end; k++ {
			inURL[k] = true
		}
		at, pos = end, m[1]
	}

	offset, open := 0, false // offset 是当前字符在 s 中的字节位置；open 表示前面出现过 [
	for i := range us {
		u := &us[i]
		rest := s[offset:]
		offset += utf8.RuneLen(plain[i])
		if u.atom != "" || inURL[i] {
			continue
		}
		next := rune(0)
		if i+1 < len(us) {
			next = plain[i+1]
		}
		switch u.r {
		case '\\':
			// 带格式的反斜杠可能被移到定界符外侧，一并转义
			u.esc = next == 0 || unicode.IsSpace(next) || next == '\ufffc' || next < 128 && (unicode.IsPunct(next) || unicode.IsSymbol(next)) ||
				u.marks != 0 || i+1 < len(us) && (us[i+1].marks != u.marks || us[i+1].link != u.link)
		case '`':
			u.esc = backticks > 1
		case '<':
			u.esc = tagLike.MatchString(rest)
		case '&':
			u.esc = entityRe.MatchString(rest[:min(len(rest), 40)])
		case '!':
			u.esc = i+1 < len(us) && (us[i+1].link != u.link || strings.HasPrefix(us[i+1].atom, "["))
		case '[':
			open = true
		case ']':
			u.esc = open && next == '('
		case '(', ':': // 紧跟在占位文字 ] 后面会被当成链接
			u.esc = i > 0 && strings.HasPrefix(us[i-1].atom, "[")
		}
	}
	escapeDelimiters(us, plain, inURL, '*', used&stars != 0)
	escapeDelimiters(us, plain, inURL, '_', false)
	escapeDelimiters(us, plain, inURL, '~', used&strike != 0)

	if oneLine {
		// 标题末尾的 # 会被当作闭合序列吃掉
		k := len(us)
		for k > 0 && us[k-1].atom == "" && us[k-1].r == '#' {
			k--
		}
		if k < len(us) && (k == 0 || us[k-1].space()) {
			us[k].esc = true
		}
		return
	}
	// 引用定义（整行会消失）只可能出现在段首，但标签可以跨行
	if refDefinition.MatchString(s) {
		us[0].esc = true
	}
	for start := 0; start < len(us); {
		end := slices.Index(plain[start:], '\n')
		if end < 0 {
			end = len(plain)
		} else {
			end += start
		}
		line := string(plain[start:end])
		for _, re := range lineStarts {
			if m := re.FindStringSubmatchIndex(line); m != nil {
				k := start
				if len(m) > 2 {
					k += m[3]
				}
				us[k].esc = true
				break
			}
		}
		if start > 0 && continuation.MatchString(line) {
			us[start].esc = true
		}
		start = end + 1
	}
}

// escapeDelimiters 处理正文里的 * _ ~：只有能配成对（或与生成的定界符混在一起）时才转义。
func escapeDelimiters(us []unit, plain []rune, inURL []bool, c rune, generated bool) {
	type run struct {
		from, to          int
		open, close, flat bool
	}
	at := func(i int) (space, punct bool) {
		if i < 0 || i >= len(plain) {
			return true, false
		}
		r := plain[i]
		return unicode.IsSpace(r), unicode.IsPunct(r) || unicode.IsSymbol(r)
	}
	var runs []run
	for i := 0; i < len(plain); i++ {
		if plain[i] != c || us[i].atom != "" || inURL[i] {
			continue
		}
		j := i + 1
		for j < len(plain) && plain[j] == c && !inURL[j] {
			j++
		}
		bs, bp := at(i - 1)
		as, ap := at(j)
		if j < len(plain) && plain[j] == '\n' {
			as, ap = false, true // 实际紧跟的是换行标记的 \
		}
		left := !as && (!ap || bs || bp)
		right := !bs && (!bp || as || ap)
		x := run{from: i, to: j, open: left, close: right, flat: !left && !right}
		if c == '_' {
			x.open = left && (!right || bp)
			x.close = right && (!left || ap)
		}
		// 紧挨着生成定界符的 _ 贴合情况会改变，只要不在单词中间就转义
		touches := us[i].marks != 0 || i > 0 && us[i-1].marks != 0 || j < len(us) && us[j].marks != 0
		if c == '_' && touches && !(left && right && !bp && !ap) {
			for k := i; k < j; k++ {
				us[k].esc = true
			}
		}
		runs = append(runs, x)
		i = j - 1
	}
	firstOpen, lastClose := len(runs), -1
	for i, x := range runs {
		if x.open && i < firstOpen {
			firstOpen = i
		}
		if x.close {
			lastClose = i
		}
	}
	for i, x := range runs {
		if generated || x.open && i < lastClose || x.close && i > firstOpen {
			for k := x.from; k < x.to; k++ {
				us[k].esc = true
			}
		}
	}
}
