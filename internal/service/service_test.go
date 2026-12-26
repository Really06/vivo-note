package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"vivonote/internal/store"
	"vivonote/internal/syncer"
	"vivonote/internal/syncer/fakevivo"
	"vivonote/internal/vivo"
)

const (
	n1 = "00000000000000000000000000000001"
	r1 = "000000000000000000000000000000a1"
	r2 = "000000000000000000000000000000a2"
	r3 = "000000000000000000000000000000a3"
)

var nameRe = regexp.MustCompile(`^IMG_\d{8}_\d{9}_guid\([0-9a-f]{32}\)\.png$`)

func pngData() []byte {
	var b bytes.Buffer
	png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 2, 3)))
	return b.Bytes()
}

func p(s string) *string { return &s }

func setup(t *testing.T, srv *fakevivo.Server) (*Service, func(what string, ok func() bool)) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	eng := syncer.New(st)
	s := New(st, eng, Hooks{})
	eng.SetClient(srv)
	eng.Start(context.Background())
	t.Cleanup(func() { eng.Stop(); st.Close() })
	wait := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
			if ok() {
				return
			}
		}
		t.Fatal("等待超时: " + what)
	}
	wait("首次同步", func() bool { return s.GetState().LastSync > 0 })
	return s, wait
}

func TestExportedMethods(t *testing.T) {
	want := "AddImage AddTable AddTodo CreateNote CreateNotebook DeleteNotebook GetHistory GetNote GetState ListHistory ListNotebooks ListNotes ListTodos Login Logout MoveNote RenameNotebook RestoreNote SaveNote SetBgColor SetStickTop SetTodoDone SyncNow TrashNote"
	var got []string
	ty := reflect.TypeFor[*Service]()
	for i := range ty.NumMethod() {
		got = append(got, ty.Method(i).Name)
	}
	if strings.Join(got, " ") != want {
		t.Errorf("暴露给界面的方法: %v", got)
	}
}

// 载入后远端更新 → 再保存：不得覆盖新版本，提交内容另存为副本。
func TestSaveOnStaleEditor(t *testing.T) {
	srv := fakevivo.New()
	srv.Put(n1, "题", "<p>旧</p>")
	s, wait := setup(t, srv)
	d, err := s.GetNote(n1)
	if err != nil || d.NotebookGUID != "0" {
		t.Fatal(d, err)
	}
	srv.Put(n1, "手机题", "<p>手机</p>")
	s.SyncNow()
	wait("拉取", func() bool { n, _ := s.GetNote(n1); return n.Content == "<p>手机</p>" })
	// 与库中相同：什么都不做
	if r, err := s.SaveNote(SaveRequest{GUID: n1, RemoteRev: d.RemoteRev, Content: p("<p>手机</p>")}); err != nil || r.ConflictGUID != "" {
		t.Fatalf("%+v %v", r, err)
	}
	r, err := s.SaveNote(SaveRequest{GUID: n1, RemoteRev: d.RemoteRev, Content: p("<p>旧+电脑</p>")})
	if err != nil || r.ConflictGUID == "" || r.Note.GUID != n1 || r.Note.Pending {
		t.Fatalf("应另存副本: %+v %v", r, err)
	}
	s.SyncNow()
	wait("推送", func() bool { _, c, _ := srv.Get(r.ConflictGUID); return c == "<p>旧+电脑</p>" })
	if n, _, _ := srv.Get(r.ConflictGUID); n.Title != "手机题（电脑冲突副本）" {
		t.Errorf("副本标题 %q", n.Title)
	}
	if n, c, _ := srv.Get(n1); c != "<p>手机</p>" || n.Title != "手机题" {
		t.Errorf("手机版被覆盖: %q", c)
	}
	// 重新载入后可正常编辑
	d, _ = s.GetNote(n1)
	if r, err := s.SaveNote(SaveRequest{GUID: n1, RemoteRev: d.RemoteRev, Content: p("<p>手机+</p>")}); err != nil || r.ConflictGUID != "" || !r.Note.Pending {
		t.Errorf("%+v %v", r, err)
	}
}

func TestReadOnlyNotes(t *testing.T) {
	srv := fakevivo.New()
	srv.Edit(n1, func(n *vivo.Note, c *string) { n.Type, *c = 100, "x" })
	s, _ := setup(t, srv)
	if _, err := s.SaveNote(SaveRequest{GUID: n1, RemoteRev: 1, Title: p("改")}); err != store.ErrReadOnly {
		t.Error(err)
	}
}

func get(s *Service, url string) *http.Response {
	w := httptest.NewRecorder()
	ResHandler(s).ServeHTTP(w, httptest.NewRequest("GET", url, nil))
	return w.Result()
}

func TestResHandler(t *testing.T) {
	srv := fakevivo.New()
	srv.Put(n1, "", "<p>x</p>")
	srv.Files["k1"] = pngData()
	srv.Files["k2"] = []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script/></svg>`)
	srv.PutResource(vivo.Resource{GUID: r1, NoteGUID: n1, Name: "a.png", ResourceKey: "k1", Category: 3})
	srv.PutResource(vivo.Resource{GUID: r2, NoteGUID: n1, Name: "图.svg", ResourceKey: "k2", Category: 3})
	srv.Hook = func(op, _ string) error {
		if op == "download" {
			time.Sleep(50 * time.Millisecond)
		}
		return nil
	}
	s, wait := setup(t, srv)
	for _, bad := range []string{"/res/", "/res/../notes.db", "/res/" + r1 + "x", "/res/" + n1, "/res/..%2f" + r1, "/" + r1} {
		if c := get(s, bad).StatusCode; c != 404 {
			t.Errorf("%s => %d", bad, c)
		}
	}
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			if r := get(s, "/res/"+r1); r.StatusCode != 200 || r.Header.Get("Content-Type") != "image/png" || r.Header.Get("X-Content-Type-Options") != "nosniff" {
				t.Errorf("%d %v", r.StatusCode, r.Header)
			}
		})
	}
	wg.Wait()
	if n := srv.CallCount("download"); n != 1 {
		t.Errorf("下载了 %d 次", n)
	}
	r := get(s, "/res/"+r2)
	if r.Header.Get("Content-Type") != "application/octet-stream" || !strings.HasPrefix(r.Header.Get("Content-Disposition"), "attachment") {
		t.Errorf("SVG 不应内联: %v", r.Header)
	}
	// 录音等没有缩略图，直接取原文件
	srv.Files["k3"] = []byte("audio")
	srv.PutResource(vivo.Resource{GUID: r3, NoteGUID: n1, Name: "a.m4a", ResourceKey: "k3", Category: 5})
	s.SyncNow()
	wait("附件", func() bool { _, err := s.st.Resource(r3); return err == nil })
	if get(s, "/res/"+r3+"?thumb=1").StatusCode != 200 {
		t.Error("录音读取失败")
	}
	if _, err := s.st.ReadBlob(r3, true); err == nil {
		t.Error("不应请求录音的缩略图")
	}
	s.Logout()
	if get(s, "/res/"+r1+"?thumb=1").StatusCode != 200 {
		t.Error("离线时应使用缓存")
	}
}

func TestAddImage(t *testing.T) {
	srv := fakevivo.New()
	s, wait := setup(t, srv)
	n, err := s.CreateNote("")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddImage(n.GUID, "a.svg", "image/svg+xml", base64.StdEncoding.EncodeToString([]byte("<svg/>"))); err == nil {
		t.Error("应拒绝 SVG")
	}
	img, err := s.AddImage(n.GUID, `C:\x\截图.png`, "image/png", base64.StdEncoding.EncodeToString(pngData()))
	if err != nil || !nameRe.MatchString(img.Name) || !strings.Contains(img.Name, img.GUID) {
		t.Fatal(img, err)
	}
	if get(s, "/res/"+img.GUID).StatusCode != 200 {
		t.Error("上传前应能显示")
	}
	it, err := s.SaveNote(SaveRequest{GUID: n.GUID, Content: p(`<vnote-image filename="` + img.Name + `"></vnote-image>`)})
	if err != nil || it.Note.Thumb != img.GUID || !it.Note.Pending {
		t.Fatalf("%+v %v", it, err)
	}
	s.SyncNow()
	wait("上传", func() bool { return srv.Resource(img.GUID) != nil })
	if d, _ := s.GetNote(n.GUID); len(d.Resources) != 1 || d.Resources[0].Name != img.Name || srv.Resource(img.GUID).Name != img.Name || !d.ContentReady {
		t.Errorf("%+v", d)
	}
}

func TestNotebooks(t *testing.T) {
	srv := fakevivo.New()
	srv.PutChildBook(n1, "甲", "甲", "-1", 16.5)
	s, _ := setup(t, srv)
	b, err := s.CreateNotebook("子", n1)
	if err != nil || b.Name != "子" || b.ParentGUID != n1 || b.Sort != 1 {
		t.Fatalf("%+v %v", b, err)
	}
	if _, err := s.CreateNotebook("子", n1); err == nil {
		t.Error("应拒绝重名")
	}
	if err := s.RenameNotebook(n1, "乙"); err != nil {
		t.Fatal(err)
	}
	l, err := s.ListNotebooks() // 返回时本地已更新
	if err != nil || len(l.Books) != 2 || l.Books[1].Name != "乙" || l.Books[1].Sort != 16.5 {
		t.Errorf("%+v %v", l, err)
	}
	if err := s.DeleteNotebook(n1); err != nil {
		t.Fatal(err)
	}
	if l, _ := s.ListNotebooks(); len(l.Books) != 0 {
		t.Errorf("%+v", l)
	}
	s.Logout()
	if _, err := s.CreateNotebook("x", ""); err == nil || !strings.Contains(err.Error(), "登录") {
		t.Error(err)
	}
}
