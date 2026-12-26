package service

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"vivonote/internal/store"
	"vivonote/internal/syncer"
)

func TestExport(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	s := New(st, syncer.New(st), Hooks{})
	add := func(title, content string) string {
		n, err := st.Create("")
		if err != nil {
			t.Fatal(err)
		}
		if _, _, _, err := st.Save(n.GUID, 0, &title, &content); err != nil {
			t.Fatal(err)
		}
		return n.GUID
	}
	add(`a/b: "c"?`, "<p>一</p>")
	add("A b c", "<p>二</p>")
	g := add("图", "")
	img, err := s.AddImage(g, "", "", "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==")
	if err != nil {
		t.Fatal(err)
	}
	c := `<p>看图</p><vnote-image filename="` + img.Name + `"></vnote-image><vnote-image filename="没有.png"></vnote-image>`
	if _, _, _, err := st.Save(g, 0, nil, &c); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	res, err := Export(context.Background(), s, dir, func(int, int) {})
	if err != nil || res != (ExportResult{Notes: 3, MissingImages: 1}) {
		t.Fatal(res, err)
	}
	for _, f := range []string{"未分类/a b c.md", "未分类/A b c (2).md", "未分类/图.md"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			// 两条同名笔记的先后不固定，大小写不敏感的文件系统上仍能找到
			t.Error(err)
		}
	}
	b, _ := os.ReadFile(filepath.Join(dir, "未分类/图.md"))
	link := "](../附件/"
	i := strings.Index(string(b), link)
	if i < 0 || !strings.HasPrefix(string(b), "---\ncreated: ") {
		t.Fatalf("%s", b)
	}
	rest := string(b)[i+len(link):]
	name := strings.NewReplacer("%20", " ", "%28", "(", "%29", ")").Replace(rest[:strings.Index(rest, ")")])
	if _, err := os.Stat(filepath.Join(dir, "附件", name)); err != nil {
		t.Error("图片链接无效", err)
	}
}

func TestSafeName(t *testing.T) {
	for in, want := range map[string]string{"": "空", " . ": "空", "a\nb": "a b", "CON": "_CON", "com1.x": "_com1.x", strings.Repeat("长", 80): strings.Repeat("长", 60), "尾. ": "尾"} {
		if got := safeName(in, "空"); got != want {
			t.Errorf("%q → %q，应为 %q", in, got, want)
		}
	}
}
