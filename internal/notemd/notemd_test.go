package notemd

import (
	"math/rand/v2"
	"strings"
	"testing"
	"unicode/utf8"
)

type cases []struct{ name, in, want string }

func (cs cases) run(t *testing.T, opt Options) {
	t.Helper()
	for _, c := range cs {
		t.Run(c.name, func(t *testing.T) {
			want := c.want
			if want != "" {
				want += "\n"
			}
			if got := ToMarkdown(c.in, opt); got != want {
				t.Errorf("输入 %q\n得到 %q\n期望 %q", c.in, got, want)
			}
		})
	}
}

func TestBlocks(t *testing.T) {
	cases{
		{"空正文", "", ""},
		{"只有空段落", `<p><span style="font-size: 16px;"></span></p><p><br></p><p>&nbsp;</p><p>&#8203;</p>`, ""},
		{"段落", `<p style="text-align: left;">一</p><p style="text-align: center;">二</p>`, "一\n\n二"},
		{"空段落只留一行", `<p></p><p>一</p><p></p><p></p><p>二</p><p></p>`, "一\n\n二"},
		{"缩进忽略", `<p indent="5">&nbsp;&nbsp;&nbsp;&nbsp;&nbsp;缩进</p>`, "缩进"},
		{"全角缩进保留", `<p>　　缩进</p>`, "　　缩进"},
		{"标题", `<p htype="h1"><strong><span style="font-size: 24px;">甲</span></strong></p><p htype="h2"><strong>乙</strong></p><p htype="h3"><strong>丙<br>丁</strong></p>`, "# 甲\n\n## 乙\n\n### 丙 丁"},
		{"标题末尾井号", `<p htype="h1">学习 C #</p><p htype="h2">C#</p>`, "# 学习 C \\#\n\n## C#"},
		{"换行", `<p>a<br>b<br></p>`, "a\\\nb"},
		{"分割线", `<p>一</p><vnote-divider vcolor="black" type="line" size="1"></vnote-divider><p>二</p>`, "一\n\n---\n\n二"},
		{"裸文字", `你好<strong>世界</strong><p>一</p>`, "你好**世界**\n\n一"},
		{"未知标签不丢字", `<vnote-new a="1"><b>x</b></vnote-new><p>a<vnote-symbol type="slash"></vnote-symbol><u>c</u></p><div>d</div>`, "**x**\n\nac\n\nd"},
		{"录音文字", `<p><vnote-rt rinfo="a,1">甲</vnote-rt><vnote-rt rinfo="a,1"><span style="font-size: 16px;">乙</span></vnote-rt></p>`, "甲乙"},
		{"版式内容", `<vnote-layout><layout-title><p>题</p></layout-title><layout-desc>说明</layout-desc></vnote-layout>`, "题\n\n说明"},
	}.run(t, Options{})
}

// CommonMark 要求定界符与内容「贴合」：中**（注）**文 会原样显示星号。
// 这里把紧贴定界符的标点移到格式外（丢掉的只是标点的格式），空格同样移到外面。
func TestMarks(t *testing.T) {
	cases{
		{"三种格式", `<p><strong>粗</strong><em>斜</em><span style="text-decoration: line-through;">删</span></p>`, "**粗**<!-- -->*斜*~~删~~"},
		{"s 和 del", `<p><s>a</s> <del>b</del></p>`, "~~a~~ ~~b~~"},
		{"丢弃的格式", `<p><span style="text-decoration: underline;">下</span><span vcolor="red">色</span><span style="font-size: 20px;">大</span></p>`, "下色大"},
		{"高亮", `<p>看<vnote-mark vcolor="yellow" type="1">这里</vnote-mark></p>`, "看==这里=="},
		{"空格移到外面", `<p>a<strong> b </strong>c</p>`, "a **b** c"},
		{"nbsp 移到外面", `<p>a<em>&nbsp;b&nbsp;</em>c</p>`, "a *b* c"},
		{"空内容", `<p>a<strong></strong><em> </em>b</p>`, "a b"},
		{"相邻合并", `<p><strong>甲</strong><strong><span vcolor="red">乙</span></strong><span style="font-size: 16px;"><strong>丙</strong></span></p>`, "**甲乙丙**"},
		{"中文直接相邻", `<p>这是<strong>重点</strong>内容</p>`, "这是**重点**内容"},
		{"两端标点移出", `<p>中<strong>（注意）</strong>文</p>`, "中（**注意**）文"},
		{"尾部标点移出", `<p><strong>价格：</strong>100</p>`, "**价格**：100"},
		{"旁边是空格不用移", `<p>见 <strong>（一）</strong> 节</p><p><strong>注意！</strong></p>`, "见 **（一）** 节\n\n**注意！**"},
		{"只有标点", `<p>中<strong>！</strong>文</p>`, "中！文"},
		{"emoji", `<p>看<strong>✅完成</strong></p>`, "看✅**完成**"},
		{"粗斜同范围", `<p>中<em><strong>甲</strong></em>文</p>`, "中***甲***文"},
		{"嵌套", `<p><strong>甲<em>乙</em>丙</strong></p>`, "**甲*乙*丙**"},
		// 「结束紧接开始」的 * 会连成一串被配错，用空注释隔开
		{"交叉", `<p><strong>ab<em>cd</em></strong><em>ef</em></p>`, "**ab*cd***<!-- -->*ef*"},
		{"删除线加粗", `<p><span style="text-decoration: line-through;"><strong>甲</strong></span></p>`, "**~~甲~~**"},
		// 两种定界符嵌套且紧贴汉字时无法同时表达，舍弃外层的加粗
		{"删除线加粗贴汉字", `<p>中<strong><s>甲</s></strong>文</p>`, "中~~甲~~文"},
		{"跨换行", `<p><strong>a<br>b</strong></p>`, "**a\\\nb**"},
		{"加粗里的反斜杠", `<p>中<em>\a</em></p>`, `中\\*a*`},
		{"内容里的星号", `<p><strong>2*3 *</strong></p>`, `**2\*3 \***`},
	}.run(t, Options{})
}

func TestLinks(t *testing.T) {
	cases{
		{"链接", `<p><a href="https://a.com/x_y">官网</a></p>`, "[官网](https://a.com/x_y)"},
		{"文字即地址", `<p>见<a href="https://a.com/a_b_?q=1&amp;x=*">https://a.com/a_b_?q=1&amp;x=*</a></p>`, "见<https://a.com/a_b_?q=1&x=*>"},
		{"邮箱", `<a href="mailto:a@b.com">a@b.com</a>`, "<a@b.com>"},
		{"没有地址", `<p><a>甲</a></p>`, "甲"},
		{"地址含空格", `<p><a href="a b(1">甲</a></p>`, "[甲](<a b(1>)"},
		{"合并相邻", `<p><a href="u">甲</a><a href="u"><strong>乙</strong></a></p>`, "[甲**乙**](u)"},
		{"首尾空格", `<p>a<a href="u"> b </a>c</p>`, "a [b](u) c"},
		{"粗体包链接", `<p><strong>看<a href="u">这里</a>吧</strong></p>`, "**看[这里](u)吧**"},
		{"链接整体加粗且贴汉字", `<p>中<strong><a href="u">链</a></strong>文</p>`, "中[**链**](u)文"},
		{"链接内部分加粗", `<p><a href="u">a<strong>b</strong></a></p>`, "[a**b**](u)"},
		{"文字含方括号", `<p><a href="u">[1]</a></p>`, `[\[1\]](u)`},
		{"前面的感叹号", `<p>快看!<a href="u">这</a></p>`, `快看\![这](u)`},
	}.run(t, Options{})
}

func TestEscape(t *testing.T) {
	same := func(name, s string) (c struct{ name, in, want string }) {
		c.name, c.in, c.want = name, "<p>"+s+"</p>", s
		return
	}
	cases{
		same("顿号序号", "1、第一"),
		same("小数", "1.5 倍"),
		same("中间的井号星号", "C# 和 F#，评分 5* ，a * b，-5 度"),
		same("下划线", "my_var_name 和 __init"),
		same("网址", "https://a.com/_x_/y*z*?a=[1]&b=2 可看"),
		{"单个符号", "<p>a&lt;b，&lt;3，A&amp;B，好~，[1] 见(2)，C:\\Users\\me，`单引</p>", "a<b，<3，A&B，好~，[1] 见(2)，C:\\Users\\me，`单引"},
		{"有序列表样", "<p>1. 甲</p><p>2) 乙</p>", "1\\. 甲\n\n2\\) 乙"},
		{"无序列表样", "<p>- 甲</p><p>+ 乙</p><p>* 丙</p><p>-</p>", "\\- 甲\n\n\\+ 乙\n\n\\* 丙\n\n\\-"},
		{"标题引用样", "<p># 甲</p><p>#话题</p><p>&gt; 乙</p>", "\\# 甲\n\n#话题\n\n\\> 乙"},
		{"分隔线样", "<p>---</p><p>***</p><p>___</p>", "\\---\n\n\\***\n\n\\___"},
		{"换行后的行首", "<p>甲<br>===<br>- 乙<br>|---|</p>", "甲\\\n\\===\\\n\\- 乙\\\n\\|---|"},
		{"代码围栏样", "<p>```go</p><p>~~~</p>", "\\`\\`\\`go\n\n\\~~~"},
		{"成对的反引号", "<p>`a`</p>", "\\`a\\`"},
		{"成对的星号", "<p>2*3*4 和 **重点**</p>", `2\*3\*4 和 \*\*重点\*\*`},
		{"成对的下划线", "<p>_甲_</p>", `\_甲\_`},
		{"成对的波浪线", "<p>1~5，6~10</p>", `1\~5，6\~10`},
		{"链接写法", "<p>[a](b) [x]: y</p>", `[a\](b) [x]: y`},
		{"引用定义样", "<p>[注]: 内容</p><p>[ ] 空框</p>", "\\[注]: 内容\n\n\\[ ] 空框"},
		{"跨行引用定义", "<p>[a<br>b]: c</p>", "\\[a\\\nb]: c"},
		{"标签与实体", "<p>&lt;div&gt; &amp;amp; &lt;http://a&gt;</p>", `\<div> \&amp; \<http://a>`},
		{"反斜杠", `<p>a\*b\</p>`, `a\\*b\\`},
	}.run(t, Options{})
}

func TestLists(t *testing.T) {
	cases{
		{"待办", `<vnote-todo><todo-item done="false">甲</todo-item></vnote-todo><vnote-todo><todo-item style="text-align: start;" done="true">乙</todo-item></vnote-todo>`, "- [ ] 甲\n- [x] 乙"},
		{"嵌套待办", `<vnote-todo><todo-item done="true">a<vnote-todo><todo-item done="false">b</todo-item></vnote-todo></todo-item></vnote-todo>`, "- [x] a\n  - [ ] b"},
		{"无序", `<p>前</p><ul><li>甲</li><li><span style="font-size: 16px;">乙</span></li></ul><p>后</p>`, "前\n\n- 甲\n- 乙\n\n后"},
		{"有序与嵌套", `<ol style="list-style-type: decimal;"><li>a<ol style="list-style-type: lower-alpha;"><li>b<ul><li>c</li></ul></li><li>d</li></ol></li><li>e</li></ol>`,
			"1. a\n   1. b\n      - c\n   2. d\n2. e"},
		{"紧挨着的有序列表接着编号", `<ol><li>a</li></ol><ol><li>b</li></ol><p></p><ol><li>c</li></ol>`, "1. a\n2. b\n\n1. c"},
		{"起始编号", `<ol start="9"><li>a</li><li>b<ul><li>c</li></ul></li></ol>`, "9. a\n10. b\n    - c"},
		{"直接嵌套的列表", `<ul><li>a</li><ul><li>b</li></ul></ul>`, "- a\n  - b"},
		{"空列表", `<ol></ol><ul></ul><vnote-todo></vnote-todo>`, ""},
		{"空项", `<ul><li></li><li><ul><li>a</li></ul></li></ul>`, "-\n-\n  - a"},
		{"项内两个横线", `<ul><li>--</li></ul>`, "- \\--"},
		{"项内像语法", `<ul><li># a</li><li>1. b</li><li>---</li></ul>`, "- \\# a\n- 1\\. b\n- \\---"},
		{"项内换行与图片", `<ul><li>a<br>b<vnote-image filename="x.png"></vnote-image></li></ul>`, "- a\\\n  b[图片：x.png]"},
		{"脱离列表的项", `<li>a</li><todo-item done="true">b</todo-item>`, "- a\n- [x] b"},
		{"项内段落", `<ul><li><p>a</p><p>b</p></li></ul>`, "- a\n\n  b"},
		{"列表里的杂项", `<ul><p>x</p></ul>`, "- x"},
	}.run(t, Options{})
}

func TestTable(t *testing.T) {
	cases{
		{"表格", `<vnote-table guid="g" filename="TABLE_x"><table-tr><table-td>a</table-td><table-td>b|c</table-td></table-tr><table-tr><table-td><p>甲</p><p>乙<br>丙</p></table-td></table-tr></vnote-table>`,
			"| a | b\\|c |\n| --- | --- |\n| 甲 乙 丙 |  |"},
		{"单元格格式", `<vnote-table><table-tr><table-td><strong>粗</strong></table-td><table-td># x</table-td><table-td><ul><li>a</li><li>b</li></ul></table-td></table-tr></vnote-table>`,
			"| **粗** | # x | - a - b |\n| --- | --- | --- |"},
		{"HTML 表格", `<table><tbody><tr><td>1</td></tr></tbody></table>`, "| 1 |\n| --- |"},
		{"空表格", `<vnote-table></vnote-table>`, ""},
		{"行外内容", `<vnote-table>说明<table-tr><table-td>1</table-td></table-tr></vnote-table>`, "说明\n\n| 1 |\n| --- |"},
	}.run(t, Options{})
}

func TestAttachments(t *testing.T) {
	cases{
		{"没有回调", `<vnote-image filename="IMG_1_guid(ab).png"></vnote-image>`, "[图片：IMG_1_guid(ab).png]"},
		{"无文件名", `<vnote-image></vnote-image>`, "[图片]"},
		{"附件", `<vnote-audio name="会议"></vnote-audio><vnote-audio2 filename="a.mp3"></vnote-audio2><vnote-video filename="v.mp4"></vnote-video><vnote-doc name="报告[终].pdf" filename="x"></vnote-doc>`,
			"[录音：会议]\n\n[音频：a.mp3]\n\n[视频：v.mp4]\n\n[文档：报告\\[终\\].pdf]"},
		{"行内与后续括号", `<p>看<vnote-doc name="a"></vnote-doc>(旧)</p>`, `看[文档：a]\(旧)`},
		{"录音带转写", `<vnote-audio name="r"><vnote-audio-tapescript>转写内容</vnote-audio-tapescript></vnote-audio>`, "[录音：r]\n\n转写内容"},
		{"未知空元素", `<vnote-xx name="n"></vnote-xx><vnote-yy></vnote-yy>`, "[附件：n]\n\n[暂不支持的内容]"},
		{"自闭合写法不丢字", `<vnote-image filename="a"/><p>后</p>`, "[图片：a]\n\n后"},
	}.run(t, Options{})

	opt := Options{Image: func(filename, guid string) string {
		switch filename {
		case "无":
			return ""
		case "空格":
			return "img/a b.png"
		}
		return "img/" + filename + guid
	}}
	cases{
		{"地址", `<vnote-image filename="a_guid(1).png" rinfo="" type=""></vnote-image><vnote-image filename="b" guid="g"></vnote-image>`, "![](img/a_guid(1).png)\n\n![](img/bg)"},
		{"地址含空格", `<vnote-image filename="空格"></vnote-image>`, "![](<img/a b.png>)"},
		{"返回空", `<p><vnote-image filename="无"></vnote-image></p>`, "[图片：无]"},
		{"链接里的图", `<p><a href="u"><vnote-image filename="c"></vnote-image></a></p>`, "[![](img/c)](u)"},
	}.run(t, opt)
}

// 解析器拒绝超过 512 层的嵌套，此时退回纯文本。
func TestParseFailure(t *testing.T) {
	deep := strings.Repeat("<div>", 2000) + "<p>甲 &amp; *乙*</p><p>- 丙</p>"
	if got, want := ToMarkdown(deep, Options{}), "甲 & \\*乙\\*\n\n\\- 丙\n"; got != want {
		t.Errorf("得到 %q，期望 %q", got, want)
	}
}

func TestPanicFallback(t *testing.T) {
	opt := Options{Image: func(string, string) string { panic("x") }}
	if got := ToMarkdown(`<p>甲</p><vnote-image filename="a"></vnote-image>`, opt); got != "甲\n" {
		t.Errorf("得到 %q", got)
	}
}

var fragments = []string{
	"<p>", "</p>", "<p htype=\"h1\">", "<strong>", "</strong>", "<em>", "</em>", "<s>", "</s>", "<vnote-mark>", "</vnote-mark>",
	"<a href=\"u\">", "</a>", "<br>", "<ul>", "</ul>", "<ol>", "</ol>", "<li>", "</li>", "<vnote-todo>", "<todo-item done=\"true\">",
	"<vnote-table>", "<table-tr>", "<table-td>", "</vnote-table>", "<vnote-image filename=\"a.png\">", "</vnote-image>",
	"<vnote-divider>", "<vnote-audio name=\"n\">", "<div>", "</div>", "<", ">", "\"", "&", "&nbsp;", ";", "\x00", "\xff",
	"*", "_", "~", "`", "#", "-", "1.", "[", "]", "(", ")", "|", "\\", "!", " ", "\n", "中", "a", "。", "https://a.b/_c",
}

func check(t *testing.T, in string) {
	t.Helper()
	got := ToMarkdown(in, Options{})
	if got != "" && (!strings.HasSuffix(got, "\n") || strings.HasSuffix(got, "\n\n")) {
		t.Fatalf("结尾换行不对：%q → %q", in, got)
	}
	if utf8.ValidString(in) && !utf8.ValidString(got) {
		t.Fatalf("编码损坏：%q", in)
	}
}

func TestRandom(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for range 5000 {
		var sb strings.Builder
		for range r.IntN(40) {
			sb.WriteString(fragments[r.IntN(len(fragments))])
		}
		check(t, sb.String())
	}
}

func FuzzToMarkdown(f *testing.F) {
	for _, s := range fragments {
		f.Add(s + "中<strong>（a）</strong>" + s)
	}
	f.Fuzz(func(t *testing.T, s string) { check(t, s) })
}
