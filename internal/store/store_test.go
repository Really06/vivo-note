package store

import (
	"database/sql"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"vivonote/internal/vivo"
)

func open(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "带 空格#%数据"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestText(t *testing.T) {
	for html, want := range map[string]bool{
		"": true, "<p><br></p>": true, `<p style="a"><span>&nbsp; ` + "\u200b" + `</span></p>`: true,
		"<p>x</p>": false, `<vnote-image guid="x"></vnote-image>`: false, `<vnote-todo><todo-item></todo-item></vnote-todo>`: false,
	} {
		if isBlank(html) != want {
			t.Errorf("isBlank(%q) != %v", html, want)
		}
	}
	if got := PlainText(`<p title="a>b">一 &lt;二&gt;</p><p>三</p>`); got != "一 <二>\n三" {
		t.Errorf("PlainText = %q", got)
	}
	if !sameHTML(`<p style="text-align:left;">a: b;</p>`, `<p style="text-align: left;">a: b;</p>`) {
		t.Error("仅 style 空白不同应视为相同")
	}
	if sameHTML(`<p>a: b</p>`, `<p>a:b</p>`) || sameHTML(`<p style="font-family: 'A B'">`, `<p style="font-family: 'AB'">`) {
		t.Error("真实差异不应被忽略")
	}
}

func TestSearchAndPersist(t *testing.T) {
	s := open(t)
	add := func(title, content string) string {
		n, err := s.Create("")
		if err != nil {
			t.Fatal(err)
		}
		if _, _, _, err := s.Save(n.GUID, 0, &title, &content); err != nil {
			t.Fatal(err)
		}
		return n.GUID
	}
	a := add("购物清单", "<p>牛奶 100%</p>")
	b := add("Meeting", "<p>讨论<strong>预</strong>算_v2</p>")
	for q, want := range map[string]string{"牛奶": a, "meeting": b, "讨论预算": b, "0%": a, "算_": b, "strong": "", "%牛": "", `\`: ""} {
		l, err := s.List(Query{Scope: "all", Text: q})
		if err != nil {
			t.Fatal(err)
		}
		got := ""
		for _, n := range l {
			got += n.GUID
		}
		if got != want {
			t.Errorf("搜索 %q 得到 %q，应为 %q", q, got, want)
		}
	}
	if err := s.SetStick(a, true); err != nil {
		t.Fatal(err)
	}
	if l, _ := s.List(Query{Scope: "unfiled"}); len(l) != 2 || l[0].GUID != a {
		t.Error("置顶应在最前")
	}
	if err := s.BindAccount("u1"); err != nil {
		t.Fatal(err)
	}
	if err := s.BindAccount("u2"); err != ErrOtherAccount {
		t.Error("应拒绝另一个账号", err)
	}
	if err := s.Trash(a); err != nil {
		t.Fatal(err)
	}
	if n, err := s.Note(a); err != nil || n.Deleted != 0 {
		t.Error("有内容的笔记应留在回收站", n, err)
	}
}

func TestSnippet(t *testing.T) {
	long := strings.Repeat("前", 50) + "\nİ说 Hello\n世界" + strings.Repeat("后", 80)
	got := Snippet(long, " hELLO ")
	if want := strings.Repeat("前", 6) + " İ说 Hello 世界" + strings.Repeat("后", 42); got != want {
		t.Errorf("%q\n应为 %q", got, want)
	}
	for _, c := range [][2]string{{long, ""}, {long, "没有"}, {long, "前前"}, {long, "i̇"}, {"", "x"}} {
		if got := Snippet(c[0], c[1]); got != "" {
			t.Errorf("Snippet(%.10q, %q) = %q，应为空", c[0], c[1], got)
		}
	}
	if q := strings.Repeat("后", 70); !strings.Contains(Snippet(long, q), q) {
		t.Error("关键词较长时也要完整")
	}

	s := open(t)
	n, _ := s.Create("")
	title, body := "标题 Hello", "<p>"+strings.Repeat("前", 50)+"<b>He</b>llo</p>"
	if _, _, _, err := s.Save(n.GUID, 0, &title, &body); err != nil {
		t.Fatal(err)
	}
	if l, err := s.List(Query{Scope: "all", Text: "hello"}); err != nil || len(l) != 1 || !strings.HasSuffix(Snippet(l[0].Plain, "hello"), "前Hello") {
		t.Errorf("%+v %v", l, err)
	}
	if l, _ := s.List(Query{Scope: "all"}); l[0].Plain != "" || l[0].Content != "" {
		t.Error("不搜索时不应读出正文")
	}
}

func TestConcurrentAccess(t *testing.T) {
	s := open(t)
	n, _ := s.Create("")
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			for j := range 30 {
				c := "<p>" + string(rune('a'+i)) + string(rune('0'+j)) + "</p>"
				if _, _, _, err := s.Save(n.GUID, 0, nil, &c); err != nil {
					t.Error(err)
				}
				if _, err := s.List(Query{Scope: "all"}); err != nil {
					t.Error(err)
				}
			}
		})
	}
	wg.Wait()
	if got, _ := s.Note(n.GUID); got.Rev != 240 {
		t.Errorf("rev = %d，应为 240", got.Rev)
	}
}

func TestRefs(t *testing.T) {
	got := refs(`<p filename="no"></p><vnote-image filename="a&amp;b.png" type=""></vnote-image><vnote-image guid='g' filename="c>d.png"></vnote-image><vnote-divider size="1">`)
	if len(got) != 2 || got[0] != (ref{"", "a&b.png"}) || got[1] != (ref{"g", "c>d.png"}) {
		t.Errorf("%+v", got)
	}
}

// 早期版本写入的库（sort 列声明为 INTEGER）可直接打开，小数不丢，且补正只作用于序号相同的行。
func TestOldDatabaseSort(t *testing.T) {
	dir := t.TempDir()
	db, err := sql.Open("sqlite", filepath.ToSlash(filepath.Join(dir, "notes.db")))
	if err != nil {
		t.Fatal(err)
	}
	// schemaV1 是首个发布版本的建表语句，不随代码修改
	if _, err := db.Exec(schemaV1 + `
		INSERT INTO meta VALUES('lastUSN','12'),('firstDone','1');
		INSERT INTO notebooks VALUES('a',10,'甲','-1','yellow',16),('b',11,'乙','-1','',18);
		INSERT INTO notes(guid,title,content,book,stick,stick_time,deleted,base_title,base_content,base_book,base_stick,base_deleted,usn,base_usn,
			remote_title,remote_digest,sent,sent_title,sent_content,create_time,update_time,type,encrypt,bg_color,paper,ready,remote_rev,dirty,rev,blank,digest,plain,thumb)
			VALUES('n','题','<p>改</p>','a',0,0,1,'题','<p>原</p>','a',0,1,9,9,'题','原',0,'','',1,2,1,0,'101','0',1,1,2,3,0,'改','改','');`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	for range 2 { // 重新打开后仍然正确
		s, err := Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.FixSorts([]vivo.NoteBook{{GUID: "a", USN: 10, Sort: 16.5}, {GUID: "b", USN: 12, Sort: 99}, {GUID: "c", USN: 1, Sort: 1}}); err != nil {
			t.Fatal(err)
		}
		books, all, _, _, err := s.Notebooks()
		if err != nil || len(books) != 2 || books[0].Sort != 16.5 || books[0].Count != 1 || books[1].Sort != 18 || all != 1 {
			t.Errorf("%+v %v", books, err)
		}
		if n, err := s.Note("n"); err != nil || n.Content != "<p>改</p>" || n.Dirty != DirtyContent {
			t.Errorf("%+v %v", n, err)
		}
		if u, _ := s.LastUSN(); u != 12 {
			t.Error("lastUSN 不应变化", u)
		}
		s.Close()
	}
}

const schemaV1 = `
CREATE TABLE meta (key TEXT PRIMARY KEY, value TEXT NOT NULL);
CREATE TABLE notebooks (
	guid TEXT PRIMARY KEY, usn INTEGER NOT NULL, name TEXT NOT NULL, parent TEXT NOT NULL,
	color TEXT NOT NULL, sort INTEGER NOT NULL
);
CREATE TABLE notes (
	guid TEXT PRIMARY KEY,
	title TEXT NOT NULL, content TEXT NOT NULL, book TEXT NOT NULL,
	stick INTEGER NOT NULL, stick_time INTEGER NOT NULL, deleted INTEGER NOT NULL,
	base_title TEXT NOT NULL, base_content TEXT NOT NULL, base_book TEXT NOT NULL,
	base_stick INTEGER NOT NULL, base_deleted INTEGER NOT NULL,
	usn INTEGER NOT NULL,          -- 已知的服务端最新序号，0 = 从未上传
	base_usn INTEGER NOT NULL,     -- base_content 对应的序号，与 usn 不同表示正文待下载
	remote_title TEXT NOT NULL, remote_digest TEXT NOT NULL, -- 最近一次拉取到的值
	sent INTEGER NOT NULL, sent_title TEXT NOT NULL, sent_content TEXT NOT NULL, -- 已发出但结果未确认的推送
	create_time INTEGER NOT NULL, update_time INTEGER NOT NULL,
	type INTEGER NOT NULL, encrypt INTEGER NOT NULL, bg_color TEXT NOT NULL, paper TEXT NOT NULL,
	ready INTEGER NOT NULL, 
	remote_rev INTEGER NOT NULL,   -- 同步用远端版本替换本地标题或正文的次数

	dirty INTEGER NOT NULL, rev INTEGER NOT NULL, blank INTEGER NOT NULL,
	digest TEXT NOT NULL, plain TEXT NOT NULL, thumb TEXT NOT NULL
);
CREATE INDEX notes_book ON notes(book);
CREATE TABLE resources (
	guid TEXT PRIMARY KEY, note_guid TEXT NOT NULL, usn INTEGER NOT NULL, -- usn 0 = 从未提交
	name TEXT NOT NULL, mime TEXT NOT NULL, res_key TEXT NOT NULL, domain TEXT NOT NULL,
	size INTEGER NOT NULL, res_type INTEGER NOT NULL, category INTEGER NOT NULL, sort INTEGER NOT NULL,
	file_id TEXT NOT NULL, create_time INTEGER NOT NULL, update_time INTEGER NOT NULL, deleted INTEGER NOT NULL,
	blob TEXT NOT NULL,            -- 缓存文件名（冲突副本与原笔记共用文件）
	src TEXT NOT NULL              -- 冲突副本中：对应的原资源 guid
);
CREATE INDEX resources_note ON resources(note_guid);
CREATE TABLE backups (guid TEXT PRIMARY KEY, title TEXT NOT NULL, content TEXT NOT NULL, time INTEGER NOT NULL);
PRAGMA user_version=1;`

func TestClearCacheKeepsUnsent(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	n, err := s.Create("")
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range []string{"sent", "unsent"} {
		if err := s.AddImage(n.GUID, g, g+".png", "png", 3); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.SetUploaded("sent", &vivo.Resource{ResourceKey: "k", DomainAddr: "https://x"}); err != nil {
		t.Fatal(err)
	}
	for _, b := range []string{"sent", "unsent", "writing"} { // writing：库中还没有记录
		if err := s.WriteBlob(b, false, []byte("abc")); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.WriteBlob("sent", true, []byte("ab")); err != nil {
		t.Fatal(err)
	}
	if freed, err := s.ClearCache(); err != nil || freed != 5 {
		t.Error("释放", freed, err)
	}
	if _, err := s.ReadBlob("sent", false); err == nil {
		t.Error("已上传的缓存应清除")
	}
	for _, b := range []string{"unsent", "writing"} {
		if _, err := s.ReadBlob(b, false); err != nil {
			t.Error(b, "不应清除")
		}
	}
}
