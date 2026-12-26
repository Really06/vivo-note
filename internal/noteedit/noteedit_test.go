package noteedit

import (
	"errors"
	"math/rand/v2"
	"os"
	"slices"
	"strings"
	"testing"

	"golang.org/x/net/html"

	"vivonote/internal/notemd"
)

const (
	p16  = `<p style="text-align: left;"><span style="font-size: 16px;">`
	endP = `</span></p>`
	li   = `<li style="text-align: left;"><span style="font-size: 16px;">`
)

func item(text, done string) string {
	return `<todo-item style="text-align: left;" done="` + done + `"><span style="font-size: 16px;">` + text + `</span></todo-item>`
}

func list(items ...string) string { return "<vnote-todo>" + strings.Join(items, "") + "</vnote-todo>" }

func TestTodos(t *testing.T) {
	cases := []struct {
		name, in string
		want     []Todo
	}{
		{"空", "", nil},
		{"普通", list(item("甲", "false"), item("乙", "true")), []Todo{{0, "甲", false}, {1, "乙", true}}},
		{"缺省与大小写", `<vnote-todo><todo-item>a</todo-item><todo-item DONE='TRUE'>b</todo-item><todo-item done=true>c</todo-item></vnote-todo>`,
			[]Todo{{0, "a", false}, {1, "b", true}, {2, "c", true}}},
		{"实体与空白", list(item("&nbsp; a&amp;b&nbsp;&lt;c&gt;&#20013;\u200b&nbsp;", "false")), []Todo{{0, "a&b <c>中", false}}},
		{"嵌套", `<vnote-todo><todo-item done="false">父<vnote-todo><todo-item done="true">子</todo-item></vnote-todo>尾</todo-item></vnote-todo>`,
			[]Todo{{0, "父尾", false}, {1, "子", true}}},
		{"子无序列表与附件不算", `<vnote-todo><todo-item title="a>b"><strong>甲</strong><br>乙<vnote-audio><p>转写</p></vnote-audio><ul><li>丙</li></ul></todo-item></vnote-todo>`,
			[]Todo{{0, "甲 乙", false}}},
		{"注释里的不算", `<!--<todo-item>x</todo-item>-->`, nil},
	}
	for _, c := range cases {
		if got := Todos(c.in); !slices.Equal(got, c.want) {
			t.Errorf("%s: 得到 %+v，期望 %+v", c.name, got, c.want)
		}
	}
}

func TestSetTodo(t *testing.T) {
	cases := []struct {
		name, in string
		index    int
		text     string
		done     bool
		want     string
		err      error
	}{
		{"勾选", list(item("甲", "false")), 0, "甲", true, list(item("甲", "true")), nil},
		{"取消第二项", list(item("甲", "true"), item("乙", "true")), 1, "乙", false, list(item("甲", "true"), item("乙", "false")), nil},
		{"没有属性", `<todo-item  style='a: b'>x</todo-item>`, 0, "x", true, `<todo-item  style='a: b' done="true">x</todo-item>`, nil},
		{"没有任何属性", `<todo-item>x</todo-item>`, 0, "x", false, `<todo-item done="false">x</todo-item>`, nil},
		{"引号里的大于号", `<todo-item t='> done="no"' Done = "FALSE" z>x</todo-item>`, 0, "x", true, `<todo-item t='> done="no"' Done = "true" z>x</todo-item>`, nil},
		{"无引号", `<todo-item done=false a=1>x</todo-item>`, 0, "x", true, `<todo-item done="true" a=1>x</todo-item>`, nil},
		{"只有属性名", `<todo-item done>x</todo-item>`, 0, "x", true, `<todo-item done="true">x</todo-item>`, nil},
		{"文字归一", list(item("a&nbsp;b", "false")), 0, " a b ", true, list(item("a&nbsp;b", "true")), nil},
		{"越界", list(item("甲", "false")), 1, "甲", true, "", ErrMismatch},
		{"负数", list(item("甲", "false")), -1, "甲", true, "", ErrMismatch},
		{"文字不符", list(item("甲", "false")), 0, "乙", true, "", ErrMismatch},
	}
	for _, c := range cases {
		got, err := SetTodo(c.in, c.index, c.text, c.done)
		if got != c.want || !errors.Is(err, c.err) {
			t.Errorf("%s: 得到 %q, %v", c.name, got, err)
		}
	}
}

func TestAppend(t *testing.T) {
	blank := p16 + endP
	a := p16 + "a" + endP
	x := "<p>x</p>"
	cases := []struct{ name, in, want string }{
		{"空正文", "", x},
		{"普通", a, a + x},
		{"尾随空行之前", a + blank, a + x + blank},
		{"br 与 nbsp 也算空行", a + "<p><br></p>", a + x + "<p><br></p>"},
		{"多个空行只越过最后一个", a + blank + blank, a + blank + x + blank},
		{"只有空行", blank, x + blank},
		{"图片段落不算空", a + `<p><vnote-image filename="a"></vnote-image></p>`, a + `<p><vnote-image filename="a"></vnote-image></p>` + x},
		{"空行后还有内容", blank + a, blank + a + x},
		{"空行后是分割线", blank + divider, blank + divider + x},
		{"空行后是裸文字", blank + "尾", blank + "尾" + x},
		{"清单里的 p 不算", "<div><p></p></div>", "<div><p></p></div>" + x},
	}
	for _, c := range cases {
		if got := Append(c.in, x); got != c.want {
			t.Errorf("%s: 得到 %q", c.name, got)
		}
	}
	if got := Append(a, ""); got != a {
		t.Errorf("空追加: %q", got)
	}
}

func TestAppendTodos(t *testing.T) {
	a := p16 + "a" + endP
	nested := `<vnote-todo><todo-item done="false">父` + list(item("子", "false")) + `</todo-item></vnote-todo>`
	cases := []struct {
		name, in string
		items    []string
		want     string
	}{
		{"新建", "", []string{"甲"}, list(item("甲", "false"))},
		{"接在清单末尾", list(item("甲", "false")) + a, []string{"乙", "丙"}, list(item("甲", "false"), item("乙", "false"), item("丙", "false")) + a},
		{"最后一个清单", list(item("1", "false")) + a + list(item("2", "true")), []string{"3"}, list(item("1", "false")) + a + list(item("2", "true"), item("3", "false"))},
		{"嵌套时接顶层", nested, []string{"新"}, strings.TrimSuffix(nested, "</vnote-todo>") + item("新", "false") + "</vnote-todo>"},
		{"非顶层清单不接", "<div>" + list() + "</div>", []string{"x"}, "<div>" + list() + "</div>" + list(item("x", "false"))},
		{"新建在尾随空行前", a + p16 + endP, []string{"x"}, a + list(item("x", "false")) + p16 + endP},
		{"清理与转义", "", []string{"  ", "\u00a0", " <b>&\r\n换行\n ", ""}, list(item("&lt;b&gt;&amp; 换行", "false"))},
		{"全空不改", a, []string{" ", "\n"}, a},
	}
	for _, c := range cases {
		if got := AppendTodos(c.in, c.items); got != c.want {
			t.Errorf("%s: 得到 %q", c.name, got)
		}
	}
}

func TestReplaceText(t *testing.T) {
	cases := []struct {
		name, in, old, new, want string
		err                      error
	}{
		{"简单", p16 + "今天开会" + endP, "开会", "休息", p16 + "今天休息" + endP, nil},
		{"跨标签", `<p>a<strong>bc</strong><span vcolor="red">de</span>f</p>`, "bcde", "X", `<p>a<strong>X</strong><span vcolor="red"></span>f</p>`, nil},
		{"从标签中间起", `<p><em>ab</em>cd</p>`, "bc", "长长", `<p><em>a长长</em>d</p>`, nil},
		{"实体", `<p>x&nbsp;&amp;&nbsp;y &#x4E2D;&lt;</p>`, "& y 中", "<&>", `<p>x&nbsp;&lt;&amp;&gt;&lt;</p>`, nil},
		{"未动的实体写法保留", `<p>&#65;&copy B &quot;</p>`, "B", "C", `<p>&#65;&copy C &quot;</p>`, nil},
		{"删除", `<p>a<span>b</span>c</p>`, "b", "", `<p>a<span></span>c</p>`, nil},
		{"零宽字符", "<p>ab\u200bc&#8203;d\ufeff</p>", "bcd", "X", "<p>aX\ufeff</p>", nil},
		{"旧文字带零宽", "<p>abc</p>", "a\u200bb", "z", "<p>zc</p>", nil},
		{"代理对与表情", `<p>好😀👨‍👩‍👧&#128512;了</p>`, "👨‍👩‍👧😀", "x", `<p>好😀x了</p>`, nil},
		{"新文字带 nbsp", `<p>a</p>`, "a", "\u00a0b", `<p>&nbsp;b</p>`, nil},
		{"跨注释", `<p>ab<!-- k -->cd</p>`, "bc", "", `<p>a<!-- k -->d</p>`, nil},
		{"高亮和录音文字标签", `<p><vnote-mark vcolor="red">甲</vnote-mark><vnote-rt rinfo="a,1">乙</vnote-rt></p>`, "甲乙", "丙", `<p><vnote-mark vcolor="red">丙</vnote-mark><vnote-rt rinfo="a,1"></vnote-rt></p>`, nil},
		{"待办与子清单分开", `<vnote-todo><todo-item>买菜<ul><li>买肉</li></ul></todo-item></vnote-todo>`, "买肉", "鱼", `<vnote-todo><todo-item>买菜<ul><li>鱼</li></ul></todo-item></vnote-todo>`, nil},
		{"不跨段落", `<p>ab</p><p>cd</p>`, "bc", "", "", ErrNotFound},
		{"不跨 br", `<p>ab<br>cd</p>`, "bc", "", "", ErrNotFound},
		{"不跨图片", `<p>ab<vnote-image></vnote-image>cd</p>`, "bc", "", "", ErrNotFound},
		{"不进表格", `<vnote-table><table-tr><table-td>秘</table-td></table-tr></vnote-table>`, "秘", "x", "", ErrNotFound},
		{"不进录音", `<vnote-audio><p>秘</p></vnote-audio><p>秘</p>`, "秘", "x", `<vnote-audio><p>秘</p></vnote-audio><p>x</p>`, nil},
		{"不改属性", `<p data-a="abc">d</p>`, "abc", "x", "", ErrNotFound},
		{"两处", `<p>ab</p><p>ab</p>`, "ab", "x", "", ErrAmbiguous},
		{"重叠也算两处", `<p>aaa</p>`, "aa", "x", "", ErrAmbiguous},
		{"空 old", `<p>a</p>`, "", "x", "", ErrNotFound},
		{"零宽 old", `<p>a</p>`, "\u200b", "x", "", ErrNotFound},
		{"换行", `<p>a</p>`, "a", "x\ny", "", ErrMultiline},
		{"会拼成标签时拒绝", `<p>x < b</p>`, " b", "b", "", ErrNotFound},
	}
	for _, c := range cases {
		got, err := ReplaceText(c.in, c.old, c.new)
		if got != c.want || !errors.Is(err, c.err) {
			t.Errorf("%s: 得到 %q, %v", c.name, got, err)
		}
	}
}

func TestFromMarkdown(t *testing.T) {
	head := func(h, size, text string) string {
		return `<p htype="` + h + `"><strong><span style="font-size: ` + size + `;">` + text + `</span></strong></p>`
	}
	p := func(s string) string { return p16 + s + endP }
	cases := []struct{ name, in, want string }{
		{"空", "", ""},
		{"空行", "\n \n\t\n", ""},
		{"标题", "# 甲\n## 乙 ##\n### 丙\n##### 丁 C#", head("h1", "24px", "甲") + head("h2", "20px", "乙") + head("h3", "18px", "丙") + head("h3", "18px", "丁 C#")},
		{"单换行分段", "一\n二\\\n三\n\n\n四", p("一") + p("二") + p("三") + p("四")},
		{"格式", "a **粗** *斜* ~~删~~", `<p style="text-align: left;"><span style="font-size: 16px;">a </span><strong><span style="font-size: 16px;">粗</span></strong><span style="font-size: 16px;"> </span><em><span style="font-size: 16px;">斜</span></em><span style="font-size: 16px;"> <span style="text-decoration: line-through;">删</span></span></p>`},
		{"嵌套格式", "**甲*乙*~~丙~~**", `<p style="text-align: left;"><strong><span style="font-size: 16px;">甲</span><em><span style="font-size: 16px;">乙</span></em><span style="font-size: 16px;"><span style="text-decoration: line-through;">丙</span></span></strong></p>`},
		{"中文标点旁加粗", "中**（注）**文", `<p style="text-align: left;"><span style="font-size: 16px;">中</span><strong><span style="font-size: 16px;">（注）</span></strong><span style="font-size: 16px;">文</span></p>`},
		{"不成对原样", `3~5 天 2 * 3 a_b_c **x \*y\*`, p("3~5 天 2 * 3 a_b_c **x *y*")},
		{"链接", "[官网](https://a.com/?a=1&b=\"2\" \"题\")", `<p style="text-align: left;"><a href="https://a.com/?a=1&amp;b=&quot;2&quot;"><span style="font-size: 16px;">官网</span></a></p>`},
		{"尖括号链接与邮件", "<https://a.com> [信](mailto:a@b.cn)", `<p style="text-align: left;"><a href="https://a.com"><span style="font-size: 16px;">https://a.com</span></a><span style="font-size: 16px;"> </span><a href="mailto:a@b.cn"><span style="font-size: 16px;">信</span></a></p>`},
		{"危险协议只留文字", "[点我](javascript:alert(1)) [本地](file:///c) ![图 **述**](https://x/y.png)", `<p style="text-align: left;"><span style="font-size: 16px;">点我 本地 图 </span><strong><span style="font-size: 16px;">述</span></strong></p>`},
		{"HTML 一律转义", `<script>x</script> <img src=x onerror=1> <!--c--> &lt;b&gt;`, p("&lt;script&gt;x&lt;/script&gt; &lt;img src=x onerror=1&gt; &lt;!--c--&gt; &lt;b&gt;")},
		{"列表", "- 甲\n  - 乙\n* 丙\n\n1. 一\n2) 二", `<ul>` + li + "甲</span></li>" + li + "乙</span></li>" + li + "丙</span></li></ul>" + `<ol style="list-style-type: decimal;">` + li + "一</span></li>" + li + "二</span></li></ol>"},
		{"有序接着编号", "3. 三", `<ol style="list-style-type: decimal;" start="3">` + li + "三</span></li></ol>"},
		{"待办", "- [ ] 甲\n- [x] 乙\n+ [X] 丙", list(item("甲", "false"), item("乙", "true"), item("丙", "true"))},
		{"分割线", "---\n* * *", divider + divider},
		{"引用", "> 甲\n> > # 乙", p("甲") + head("h1", "24px", "乙")},
		{"代码块", "```go\nif a < b {\n\t**x**\n\n}\n```\n`<i>` 后", p("if a &lt; b {") + p("&nbsp;&nbsp;&nbsp;&nbsp;**x**") + p("") + p("}") + p("&lt;i&gt; 后")},
		{"表格", "| 名 | 值 |\n|---|:-:|\n| a\\|b | `c` |\n后", p("名 | 值") + p("a|b | c") + p("后")},
		{"单列表格", "|甲|\n|-|\n|乙|", p("甲") + p("乙")},
		{"只有表头", "a | b\n--|--", p("a | b")},
	}
	for _, c := range cases {
		if got := FromMarkdown(c.in); got != c.want {
			t.Errorf("%s: 输入 %q\n得到 %s\n期望 %s", c.name, c.in, got, c.want)
		}
	}
}

// 与 notemd 的基本往返。
func TestRoundTripMarkdown(t *testing.T) {
	for _, md := range []string{
		"# 标题\n", "## 二级\n", "### 三级\n", "一\n\n二\n", "这是**重点**内容\n", "a *斜* ~~删~~ b\n", "**甲*乙*丙**\n",
		"- a\n- b\n", "1. a\n2. b\n", "- [ ] a\n- [x] b\n", "---\n", "[官网](https://a.com/x_y)\n", "见<https://a.com>\n",
		"1 < 2 && 3 > 2\n", "\\*不是斜体\\*\n", "**ab*cd***<!-- -->*ef*\n",
	} {
		if got := notemd.ToMarkdown(FromMarkdown(md), notemd.Options{}); got != md {
			t.Errorf("%q → %q", md, got)
		}
	}
}

// sampleMarkdown 覆盖 FromMarkdown 能生成的全部结构。
const sampleMarkdown = "# 标题 *斜* [链](https://a.com)\n## **二**\n段落 **粗*粗斜*** ~~删~~ a&b <x> \"q\"\n" +
	"- 甲\n-\n1. 一\n\n打断\n2. 二\n- [ ]\n- [x] **完成**\n---\n```\n  code\n\n```\n|a|b|\n|-|-|\n|[c](mailto:x@y.z)|~~d~~|\n> 引用\n"

// 设置 NOTEEDIT_DUMP 时把样例输出写到该文件，供用前端编辑器核对往返。
func TestDump(t *testing.T) {
	path := os.Getenv("NOTEEDIT_DUMP")
	if path == "" {
		t.Skip()
	}
	out := FromMarkdown(sampleMarkdown)
	edited, err := ReplaceText(out, "粗粗斜", "")
	if err != nil {
		t.Fatal(err)
	}
	capture, err := os.ReadFile("../../research/captures/03-editor-content.html")
	if err != nil {
		t.Fatal(err)
	}
	c := string(capture)
	appended := AppendTodos(Append(c, out), []string{"新 <项>", "二"})
	cut, err := ReplaceText(c, "第一段 API", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"XX加粗XX", "XX标题h1XX", "XX高亮XX", "XX颜色XX", "XX无序XX"} {
		if cut, err = ReplaceText(cut, s, ""); err != nil {
			t.Fatal(s, err)
		}
	}
	if err := os.WriteFile(path, []byte(strings.Join([]string{out, edited, appended, cut}, "\x00")), 0o600); err != nil {
		t.Fatal(err)
	}
}

var fragments = []string{
	"甲", "乙", "ab", " ", "&nbsp;", "&amp;", "&lt;", "&#x4E2D;", "😀", "\u200b", "\n", "&", ";", "> ",
	"<p>", "</p>", `<p style="text-align: left;">`, "<span vcolor=\"red\" t='>'>", "</span>", "<strong>", "</strong>", "<br>",
	"<vnote-todo>", "</vnote-todo>", `<todo-item done="false">`, `<todo-item done="true">`, "</todo-item>",
	"<ul>", "<li>", "</li>", "</ul>", "<vnote-table><table-tr><table-td>", "</vnote-table>", "<vnote-new x=1>", "</vnote-new>",
	`<vnote-image filename="a"></vnote-image>`, "<!-- c -->",
}

// randomDoc 随机拼出（可能不配对的）正文。
func randomDoc() string {
	var sb strings.Builder
	for range rand.IntN(30) {
		sb.WriteString(fragments[rand.IntN(len(fragments))])
	}
	return sb.String()
}

// check 验证任意输入下的不变量。
func check(t *testing.T, content, a, b string) {
	t.Helper()
	// 工具参数来自 JSON，总是合法的 UTF-8
	a, b = strings.ToValidUTF8(a, "?"), strings.ToValidUTF8(b, "?")
	list := Todos(content)
	for _, td := range list {
		on, err := SetTodo(content, td.Index, td.Text, !td.Done)
		if err != nil {
			t.Fatalf("SetTodo %q: %v", content, err)
		}
		back, err := SetTodo(on, td.Index, td.Text, td.Done)
		if err != nil {
			t.Fatalf("还原 %q: %v", on, err)
		}
		again := Todos(back)
		if len(again) != len(list) || again[td.Index] != td {
			t.Fatalf("还原后不符 %q → %q", content, back)
		}
		// 只有开始标签里的字节变化
		_, tags := todos(content)
		tag := tags[td.Index]
		if on[:tag.start] != content[:tag.start] || on[len(on)-(len(content)-tag.end):] != content[tag.end:] {
			t.Fatalf("改到了标签外 %q → %q", content, on)
		}
	}
	for _, out := range []string{AppendTodos(content, []string{a, b}), Append(content, FromMarkdown(a))} {
		if !insertedOnly(content, out) && strings.TrimSpace(content) != "" {
			t.Fatalf("原文被改动 %q → %q", content, out)
		}
	}
	out, err := ReplaceText(content, a, b)
	if err != nil {
		return
	}
	if !slices.Equal(markup(out, scan(out)), markup(content, scan(content))) {
		t.Fatalf("标签变了 %q → %q", content, out)
	}
	if normalize(clean(b)) == "" {
		return
	}
	back, err := ReplaceText(out, clean(b), a)
	if err == nil && visibleText(back) != visibleText(content) {
		t.Fatalf("可见文字未还原 %q (%q→%q) %q", content, a, b, back)
	}
}

// insertedOnly 判断 out 是否只是在 in 中间插入了一段。
func insertedOnly(in, out string) bool {
	i := 0
	for i < len(in) && i < len(out) && in[i] == out[i] {
		i++
	}
	return len(out) >= len(in) && strings.HasSuffix(out, in[i:])
}

func visibleText(content string) string {
	var sb strings.Builder
	for _, s := range segments(content, scan(content)) {
		sb.WriteString(text(s) + "\n")
	}
	return sb.String()
}

func TestRandom(t *testing.T) {
	words := []string{"甲", "乙", "ab", "a", "b", " ", "&", "<", "😀", "中", "甲乙", "x", ""}
	replaced, flipped := 0, 0
	for range 30000 {
		content := randomDoc()
		a, b := words[rand.IntN(len(words))], words[rand.IntN(len(words))]+words[rand.IntN(len(words))]
		check(t, content, a, b)
		if _, err := ReplaceText(content, a, b); err == nil {
			replaced++
		}
		flipped += len(Todos(content))
	}
	// 官方写法的正文：翻转两次逐字节还原
	for range 2000 {
		var items []string
		for range 1 + rand.IntN(4) {
			items = append(items, item(fragments[rand.IntN(8)], []string{"true", "false"}[rand.IntN(2)]))
		}
		content := p16 + "a" + endP + list(items...)
		for _, td := range Todos(content) {
			on, _ := SetTodo(content, td.Index, td.Text, !td.Done)
			if back, _ := SetTodo(on, td.Index, td.Text, td.Done); back != content {
				t.Fatalf("%q → %q", content, back)
			}
		}
	}
	if replaced < 100 || flipped < 100 {
		t.Fatalf("随机样本太弱：%d %d", replaced, flipped)
	}
}

// 畸形输入不 panic。
func TestMalformed(t *testing.T) {
	for _, s := range []string{
		"<", "</", "<p", "<p a='", "<!--", "<todo-item", "<todo-item done=\"", "<todo-item =x>", "<todo-item / / done = >a",
		"</vnote-todo>", "<vnote-todo>", "&", "&#", "&#x;", "&#99999999999;", "&acE;", "&notit;", "\xff\xfe<p>\x00</p>",
		"<script><p>x</p>", "<plaintext>a", "![", "[](", "[a](<", "[a](b \"", "`", "```", "** __ ~~", "|\n|-", "> ", "1.",
		strings.Repeat("[", 20000), strings.Repeat("*a ", 5000), strings.Repeat("<p>", 2000), strings.Repeat("[", 50) + strings.Repeat("](x)", 50),
	} {
		check(t, s, "a", "b")
		FromMarkdown(s)
	}
}

func FuzzEdit(f *testing.F) {
	f.Add(list(item("甲&nbsp;", "false"))+p16+"ab"+endP, "a", "x")
	f.Add(`<p>x < b<!-- --></p><todo-item Done>`, " ", "")
	f.Fuzz(check)
}

func FuzzFromMarkdown(f *testing.F) {
	f.Add(sampleMarkdown)
	f.Fuzz(func(t *testing.T, md string) {
		out := FromMarkdown(md)
		// 输出只能含本包生成的标签
		for _, tk := range scan(out) {
			switch {
			case tk.typ == html.TextToken:
			case tk.typ == html.CommentToken || tk.typ == html.DoctypeToken:
				t.Fatalf("%q → %q", md, out)
			case !slices.Contains([]string{"p", "span", "strong", "em", "a", "ul", "ol", "li", "vnote-todo", "todo-item", "vnote-divider"}, tk.name):
				t.Fatalf("多出标签 %q → %q", md, out)
			}
		}
		notemd.ToMarkdown(out, notemd.Options{})
	})
}
