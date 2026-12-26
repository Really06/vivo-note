package store

import (
	"html"
	"regexp"
	"strings"
)

var (
	tagRe      = regexp.MustCompile(`<(?:[^<>"']|"[^"]*"|'[^']*')+>`)
	blockEndRe = regexp.MustCompile(`(?i)</(?:p|div|todo-item|li|table-tr|h[1-6])>|<br\s*/?>`)
	styleRe    = regexp.MustCompile(`style="[^"]*"`)
	styleSepRe = regexp.MustCompile(`\s*([:;])\s*`)
	attrRe     = regexp.MustCompile(`\s(guid|filename)\s*=\s*(?:"([^"]*)"|'([^']*)')`)
	embedRe    = regexp.MustCompile(`(?i)<(?:vnote-|img\b)`)
)

// PlainText 提取正文纯文本，块元素之间以换行分隔。
func PlainText(content string) string {
	s := blockEndRe.ReplaceAllString(content, "\n")
	s = html.UnescapeString(tagRe.ReplaceAllString(s, ""))
	return strings.TrimSpace(strings.ReplaceAll(s, "\u00a0", " "))
}

// Digest 是上传用的 contentDigest：纯文本前 150 字。
func Digest(content string) string {
	r := []rune(PlainText(content))
	if len(r) > 150 {
		r = r[:150]
	}
	return string(r)
}

// isBlank 判断正文是否没有任何内容；含图片、待办等 vnote-* 元素不算空。
func isBlank(content string) bool {
	return !embedRe.MatchString(content) && strings.Trim(PlainText(content), "\u200b\ufeff \t\r\n") == ""
}

// ref 是正文中 vnote-* 元素对附件的引用。通常只有 filename（等于资源 name），少数旧写法带 guid。
type ref struct{ guid, filename string }

func refs(content string) []ref {
	var out []ref
	for _, tag := range tagRe.FindAllString(content, -1) {
		if !strings.HasPrefix(tag, "<vnote-") {
			continue
		}
		var r ref
		for _, m := range attrRe.FindAllStringSubmatch(tag, -1) {
			v := html.UnescapeString(m[2] + m[3])
			if m[1] == "guid" {
				r.guid = v
			} else {
				r.filename = v
			}
		}
		if r != (ref{}) {
			out = append(out, r)
		}
	}
	return out
}

// sameHTML 比较正文，只忽略 style 里分隔符两侧的空白和末尾分号（官方编辑器自动重存造成的差异）。
func sameHTML(a, b string) bool { return a == b || normalize(a) == normalize(b) }

func normalize(s string) string {
	return styleRe.ReplaceAllStringFunc(s, func(m string) string {
		v := strings.TrimSpace(m[len(`style="`) : len(m)-1])
		return `style="` + strings.TrimSuffix(styleSepRe.ReplaceAllString(v, "$1"), ";") + `"`
	})
}
