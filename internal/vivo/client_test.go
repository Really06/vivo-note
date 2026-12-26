package vivo

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
)

const (
	testToken  = "SECRET-TOKEN"
	testOpenID = "SECRET-OPENID"
	storage    = "https://clouddisk-test.vivo.com.cn"
)

var testKey = func() *rsa.PrivateKey {
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		panic(err)
	}
	return k
}()

type rewrite struct{ target *url.URL }

// RoundTrip 把发往任意主机的请求转到测试服务器，原主机保留在 r.Host。
func (t rewrite) RoundTrip(r *http.Request) (*http.Response, error) {
	r2 := r.Clone(r.Context())
	r2.Host = r.URL.Host
	r2.URL.Scheme, r2.URL.Host = t.target.Scheme, t.target.Host
	return http.DefaultTransport.RoundTrip(r2)
}

func newTest(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	c := NewClient(testToken, testOpenID)
	c.BaseURL, c.CloudURL = srv.URL+"/note-api", srv.URL+"/clouddisk-api"
	c.HTTP = &http.Client{Transport: rewrite{u}}
	c.pub = &testKey.PublicKey
	return c
}

// readParams 读取请求 JSON；加密请求顺带返回回复函数。
func readParams(t *testing.T, w http.ResponseWriter, r *http.Request) (map[string]any, func(string)) {
	t.Helper()
	body, _ := io.ReadAll(r.Body)
	reply := func(s string) { io.WriteString(w, s) }
	var m map[string]any
	if err := json.Unmarshal(body, &m); err != nil {
		t.Errorf("请求不是 JSON: %v", err)
		return nil, reply
	}
	env, ok := m["jvq_param"].(string)
	if ok != strings.HasSuffix(r.URL.Path, "/v2") {
		t.Errorf("%s 加密方式不对", r.URL.Path)
	}
	if !ok {
		return m, reply
	}
	b, _ := base64.RawURLEncoding.DecodeString(env)
	header := b[10:binary.BigEndian.Uint16(b)]
	wrapped := header[len(header)-256:]
	key, err := rsa.DecryptPKCS1v15(nil, testKey, wrapped)
	if err != nil {
		t.Fatal(err)
	}
	s := session{key, header[len(header)-256-2-16 : len(header)-256-2]}
	plain, err := s.open(env)
	if err != nil {
		t.Errorf("解密请求: %v", err)
	}
	m = nil
	json.Unmarshal(plain, &m)
	return m, func(resp string) {
		out, _ := s.envelope(wrapped, []byte(resp))
		json.NewEncoder(w).Encode(map[string]string{"jvq_response": out})
	}
}

func ok(data string) string { return `{"code":0,"msg":"成功","data":` + data + `,"ok":true}` }

func jsonEqual(t *testing.T, got any, want string) {
	t.Helper()
	var w any
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, w) {
		g, _ := json.Marshal(got)
		t.Errorf("请求体不符\n得到 %s\n期望 %s", g, want)
	}
}

func TestReadCalls(t *testing.T) {
	c := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		h := r.Header
		if r.Method != "POST" || h.Get("token") != testToken || h.Get("openId") != testOpenID || h.Get("source") != "1" {
			t.Error("请求头不对")
		}
		p, reply := readParams(t, w, r)
		switch r.URL.Path {
		case "/note-api/sync/getSyncState":
			jsonEqual(t, p, `{"type":0}`)
			reply(ok(`{"updateCount":"22211"}`))
		case "/note-api/note/getContent/v2":
			b, _ := json.Marshal("<p>" + p["guid"].(string) + "</p>")
			reply(ok(string(b)))
		default:
			t.Error("意外路径", r.URL.Path)
		}
	})
	ctx := context.Background()
	if n, err := c.UpdateCount(ctx); err != nil || n != 22211 {
		t.Fatal(n, err)
	}
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Go(func() {
			id := strings.Repeat("a", i+1)
			if s, err := c.GetContent(ctx, id); err != nil || s != "<p>"+id+"</p>" {
				t.Error(s, err)
			}
		})
	}
	wg.Wait()
}

func TestErrors(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
		code   int // 0 = 不是 APIError
	}{
		{"http401", 401, "x", CodeUnauthorized},
		{"code401", 200, `{"code":401,"msg":"未登录","data":null}`, CodeUnauthorized},
		{"conflict", 200, `{"code":"50000","msg":"冲突 SECRET-TOKEN SECRET-OPENID"}`, CodeConflict},
		{"http500", 500, "SECRET-TOKEN", 0},
		{"html", 200, "<html>SECRET-TOKEN</html>", 0},
		{"nocode", 200, `{"status":400}`, 0},
		{"redirect", 302, "", 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			hits := 0
			c := newTest(t, func(w http.ResponseWriter, r *http.Request) {
				hits++
				w.Header().Set("Location", "https://evil.example.com/")
				w.WriteHeader(tc.status)
				io.WriteString(w, tc.body)
			})
			// 明文与加密接口对明文错误响应的处理一致。
			_, err1 := c.UpdateCount(context.Background())
			_, err2 := c.GetContent(context.Background(), "g")
			for _, err := range []error{err1, err2} {
				if err == nil {
					t.Fatal("应报错")
				}
				var ae *APIError
				if errors.As(err, &ae) != (tc.code != 0) || (ae != nil && ae.Code != tc.code) {
					t.Fatalf("错误类型: %v", err)
				}
				if strings.Contains(err.Error(), "SECRET") {
					t.Fatalf("错误信息泄漏: %v", err)
				}
			}
			if hits != 2 {
				t.Error("不应跟随重定向", hits)
			}
		})
	}
	c := NewClient(testToken, testOpenID)
	c.BaseURL = "http://127.0.0.1:1"
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.UpdateCount(ctx); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestSyncChunk(t *testing.T) {
	data := `{"userId":null,"noteBooks":[{"guid":"b1","updateSequenceNum":2,"name":"n","nameNew":null,"parentGuid":-1,"sort":"2","deleted":1,"createTime":null},{"guid":"b3","sort":16.5},{"guid":"b4","sort":null}],
	"notes":[{"guid":"n1","updateSequenceNum":"51","title":null,"noteBookGuid":0,"bgColor":101,"paperTexture":"0","stickTop":true,"deleted":1,"updateTime":1726552036840,"pageMargins":null,"symbolCnf":{"a":1}},null],
	"tags":[],"resources":[{"guid":"r1","noteGuid":"n1","mime":"png","resourceKey":"k","domainAddr":"d","resourceSize":"282","category":3,"taskStatus":2,"fileID":null}],
	"updateCount":22234,"chunkHighUsn":"22234","currentTime":null,
	"delete":{"noteBooks":[{"guid":"b2","auid":"x","createTime":null}],"notes":["n2",{"guid":"n3"},{"guid":null},null],"resources":null},
	"remove":{"noteBooks":[],"notes":[{"guid":"n4","updateSequenceNum":22233}],"resources":["r2"]}}`
	c := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		p, reply := readParams(t, w, r)
		jsonEqual(t, p, `{"type":0,"afterUsn":5,"maxEntries":200,"syncProtocolVersion":200}`)
		reply(ok(data))
	})
	got, err := c.SyncChunk(context.Background(), 5, 0)
	if err != nil {
		t.Fatal(err)
	}
	want := &SyncChunk{
		NoteBooks:    []NoteBook{{GUID: "b1", USN: 2, Name: "n", ParentGUID: "-1", Sort: 2, Deleted: 1}, {GUID: "b3", Sort: 16.5}, {GUID: "b4"}},
		Notes:        []Note{{GUID: "n1", USN: 51, NoteBookGUID: "0", BgColor: "101", PaperTexture: "0", StickTop: 1, Deleted: 1, UpdateTime: 1726552036840}},
		Resources:    []Resource{{GUID: "r1", NoteGUID: "n1", Mime: "png", ResourceKey: "k", DomainAddr: "d", ResourceSize: 282, Category: 3}},
		UpdateCount:  22234,
		ChunkHighUSN: 22234,
		DeletedGUIDs: GuidSet{NoteBooks: []string{"b2"}, Notes: []string{"n2", "n3"}},
		RemovedGUIDs: GuidSet{Notes: []string{"n4"}, Resources: []string{"r2"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("\n得到 %+v\n期望 %+v", got, want)
	}
	if _, err := decodeSyncChunk([]byte("null")); err == nil {
		t.Error("data 为 null 应报错")
	}
}

func TestPush(t *testing.T) {
	var got map[string]any
	hits := 0
	c := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		hits++
		p, reply := readParams(t, w, r)
		got = p
		reply(ok(`{"currentTime":"x","updateCount":22229,"noteBooks":[],"notes":[{"guid":"n1","auid":null,"updateSequenceNum":22229}],"resources":[{"guid":"r1","auid":"a","updateSequenceNum":"22228"}],"tags":[]}`))
	})
	ctx := context.Background()
	res, err := c.Push(ctx, 7, ChangeSet{
		CreateResources: []Resource{{GUID: "r1", NoteGUID: "n1", Name: "a.png", Mime: "png", ResourceKey: "m", DomainAddr: storage, ResourceSize: 3, ResType: 1, Category: 3, FileID: "m"}},
		UpdateNotes:     []NotePatch{{"guid": "n1", "title": "t"}},
		TrashNotes:      []string{"n2"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.UpdateCount != 22229 || res.USN["n1"] != 22229 || res.USN["r1"] != 22228 {
		t.Errorf("%+v", res)
	}
	jsonEqual(t, got, `{"type":0,"lastUpdateCount":7,
	"createSync":{"type":0,"lastUpdateCount":7,"noteBooks":[],"notes":[],"tags":[],"resources":[{"guid":"r1","noteGuid":"n1","name":"a.png","mime":"png","resourceKey":"m","domainAddr":"`+storage+`","resourceSize":3,"resType":1,"category":3,"sort":0,"fileID":"m","createTime":0,"updateTime":0,"deleted":1}]},
	"updateSync":{"type":0,"lastUpdateCount":7,"noteBooks":[],"notes":[{"guid":"n1","title":"t"}],"tags":[],"resources":[]},
	"deleteSync":{"type":0,"lastUpdateCount":7,"delete":{"noteBooks":[],"notes":[],"tags":[],"resources":[]},"remove":{"noteBooks":[],"notes":["n2"],"tags":[],"resources":[]}}}`)

	if _, err := c.Push(ctx, 8, ChangeSet{CreateNotes: []NotePatch{{"guid": "n3"}}}); err != nil {
		t.Fatal(err)
	}
	jsonEqual(t, got, `{"type":0,"lastUpdateCount":8,"createSync":{"type":0,"lastUpdateCount":8,"noteBooks":[],"notes":[{"guid":"n3"}],"tags":[],"resources":[]}}`)

	before := hits
	if _, err := c.Push(ctx, 1, ChangeSet{UpdateNotes: []NotePatch{}}); !errors.Is(err, ErrEmptyChangeSet) {
		t.Error(err)
	}
	for _, cs := range []ChangeSet{
		{UpdateNotes: []NotePatch{{"guid": "n", "deleted": DeletedExpunged}}},
		{CreateResources: []Resource{{Deleted: DeletedExpunged}}},
	} {
		if _, err := c.Push(ctx, 1, cs); !errors.Is(err, ErrExpunge) {
			t.Error(err)
		}
	}
	if hits != before {
		t.Error("不应发出请求")
	}
}

func TestMoveRestore(t *testing.T) {
	var paths []string
	c := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		p, reply := readParams(t, w, r)
		if r.URL.Path == "/note-api/service/recover" {
			jsonEqual(t, p, `{"type":0,"lastUpdateCount":3,"notes":["a"],"documents":[]}`)
		} else {
			item := p["syncUp"].([]any)[0].(map[string]any)
			if item["guid"] != "a" || item["noteBookGuid"] != "0" || item["attrUpdateTime"].(float64) <= 0 || p["lastUpdateCount"] != 3.0 {
				t.Error(p)
			}
		}
		reply(ok(`[{"guid":"a","updateSequenceNum":4}]`))
	})
	ctx := context.Background()
	err := errors.Join(c.MoveNotes(ctx, 3, "0", []string{"a"}), c.RestoreNotes(ctx, 3, []string{"a"}),
		c.MoveNotes(ctx, 3, "0", nil), c.RestoreNotes(ctx, 3, nil))
	if err != nil || !slices.Equal(paths, []string{"/note-api/note/update/v2", "/note-api/service/recover"}) {
		t.Error(err, paths)
	}
}

func TestNoteBooksAndTrash(t *testing.T) {
	want := map[string]string{
		"/note-api/noteBook/create": `{"lastUpdateCount":3,"syncUp":[{"guid":"b","name":"乙(甲/乙)","nameNew":"乙","createTime":5,"updateTime":6,
			"iconColor":"yellow","parentGuid":"a","sort":17.5,"deleted":1}]}`,
		"/note-api/noteBook/update":               `{"lastUpdateCount":3,"syncUp":[{"guid":"a","name":"丙","nameNew":"丙","updateTime":7},{"guid":"b","name":"乙(丙/乙)","nameNew":"乙","updateTime":7}]}`,
		"/note-api/noteBook/expungeNoCascade":     `{"lastUpdateCount":3,"list":["a","b"],"moveToGuid":"0"}`,
		"/note-api/noteBook/getList":              `{"maxEntries":100000}`,
		"/note-api/service/getRecentlyDeleted/v2": `{"type":0,"beforeUsn":9007199254740991,"maxEntries":200}`,
	}
	trash := `{"notes":[{"guid":"n","updateSequenceNum":9,"title":"t","content":null,"deleted":0,"tags":null}],"documents":null}`
	hits := 0
	c := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		hits++
		p, reply := readParams(t, w, r)
		body, found := want[r.URL.Path]
		if !found {
			t.Fatal("意外路径", r.URL.Path)
		}
		jsonEqual(t, p, body)
		switch {
		case strings.HasSuffix(r.URL.Path, "getList"):
			reply(ok(`[{"guid":"a","updateSequenceNum":4,"nameNew":"甲","sort":18.5}]`))
		case strings.Contains(r.URL.Path, "Recently"):
			reply(ok(trash))
		case strings.HasSuffix(r.URL.Path, "Cascade"):
			reply(ok(`{"updateCount":5,"noteBooks":[{"guid":"a","updateSequenceNum":5}],"notes":[]}`))
		default:
			reply(ok(`[{"guid":"b","auid":null,"updateSequenceNum":4}]`))
		}
	})
	ctx := context.Background()
	err := errors.Join(
		c.CreateNoteBook(ctx, 3, NoteBook{GUID: "b", Name: "乙(甲/乙)", NameNew: "乙", CreateTime: 5, UpdateTime: 6, IconColor: "yellow", ParentGUID: "a", Sort: 17.5}),
		c.RenameNoteBooks(ctx, 3, []NoteBook{{GUID: "a", Name: "丙", NameNew: "丙", UpdateTime: 7}, {GUID: "b", Name: "乙(丙/乙)", NameNew: "乙", UpdateTime: 7}}),
		c.DeleteNoteBooks(ctx, 3, []string{"a", "b"}, "0"),
		c.RenameNoteBooks(ctx, 3, nil), c.DeleteNoteBooks(ctx, 3, nil, "0"))
	if err != nil || hits != 3 {
		t.Fatal(err, hits)
	}
	if books, err := c.NoteBooks(ctx); err != nil || len(books) != 1 || books[0].Sort != 18.5 {
		t.Error(books, err)
	}
	notes, err := c.RecentlyDeleted(ctx, MaxUSN, 200)
	if err != nil || len(notes) != 1 || notes[0].GUID != "n" || notes[0].USN != 9 {
		t.Error(notes, err)
	}
	trash = `{"notes":null,"documents":null}`
	if notes, err := c.RecentlyDeleted(ctx, MaxUSN, 200); err != nil || len(notes) != 0 {
		t.Error(notes, err)
	}
	trash = "null"
	if _, err := c.RecentlyDeleted(ctx, MaxUSN, 200); err == nil {
		t.Error("data 为 null 应报错")
	}
}

func testImage(t *testing.T, w, h int) []byte {
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

type cloud struct {
	t                  *testing.T
	log                []string
	files              map[string][]byte
	asPart, needUpload bool
	uploadURL          string
	uploadCode         string
}

func (f *cloud) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	action := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
	f.log = append(f.log, action)
	if strings.HasPrefix(r.URL.Path, "/api/file/webdisk/") { // 存储服务器
		h := r.Header
		if r.Host != "clouddisk-test.vivo.com.cn" || h.Get("token") != "" || h.Get("openId") != "" {
			f.t.Error("存储请求的主机或头不对")
		}
		file, fh, err := r.FormFile("file")
		if err != nil {
			f.t.Fatal(err)
		}
		data, _ := io.ReadAll(file)
		f.files[action] = data
		if h.Get("x-yun-ststoken") != "STS" || h.Get("x-yun-openid") != testOpenID || h.Get("x-yun-metaid") != "META" ||
			h.Get("x-yun-checksum") != md5Hex(data) || h.Get("x-yun-checksumVersion") != "2" || fh.Filename == "" {
			f.t.Error("x-yun 头不对", h)
		}
		code := "0"
		if action == "upload.do" && f.uploadCode != "" {
			code = f.uploadCode
		}
		io.WriteString(w, `{"code":`+code+`,"data":{"success":true,"version":179825908810926660}}`)
		return
	}
	if r.Header.Get("token") != testToken {
		f.t.Error("缺少 token")
	}
	p, _ := readParams(f.t, w, r)
	switch action {
	case "preUpload.do":
		for k, want := range map[string]any{"name": `截"图.png`, "metaType": 1.0, "mimeType": "image/png", "width": 1200.0, "height": 600.0,
			"source": "SKETCH", "category": "NOTES", "requestFrom": "SKETCH_NOTES", "relateFlag": 1.0, "checkSumVersion": "2", "rotate": 0.0, "duration": 0.0} {
			if p[k] != want {
				f.t.Errorf("preUpload %s = %v", k, p[k])
			}
		}
		json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": map[string]any{
			"needUpload": f.needUpload, "metaId": "META", "needAsPart": f.asPart, "partSize": 8388608,
			"thumbnail": map[string]any{"shouldCreate": true, "width": 1080, "height": 720, "quality": 70},
			"uploadUrl": f.uploadURL,
		}})
	case "getStsToken.do":
		jsonEqual(f.t, p, `{"tokenType":1}`)
		io.WriteString(w, `{"code":0,"data":{"stsToken":"STS","stsRemaining":"3600000"}}`)
	case "confirmUpload.do":
		jsonEqual(f.t, p, `{"metaId":"META","partIdx":"","mode":1,"checkSum":"`+md5Hex(f.files["upload.do"])+`","checkSumVersion":2}`)
		io.WriteString(w, `{"code":0}`)
	default:
		f.t.Error("意外请求", r.URL.Path)
	}
}

func TestUpload(t *testing.T) {
	img := testImage(t, 1200, 600)
	up := Upload{Name: `截"图.png`, MimeType: "image/png", Data: img}
	run := func(f cloud) (*cloud, *Resource, error) {
		f.t, f.files = t, map[string][]byte{}
		if f.uploadURL == "" {
			f.uploadURL = storage
		}
		r, err := newTest(t, f.ServeHTTP).UploadImage(context.Background(), up)
		return &f, r, err
	}

	f, r, err := run(cloud{needUpload: true})
	if err != nil {
		t.Fatal(err)
	}
	want := Resource{Name: up.Name, Mime: "png", ResourceKey: "META", DomainAddr: storage, FileID: "META",
		ResourceSize: int64(len(img)), ResType: 1, Category: 3, Deleted: 1}
	if *r != want {
		t.Errorf("%+v", r)
	}
	// stsToken 只取一次。
	if !slices.Equal(f.log, []string{"preUpload.do", "getStsToken.do", "thumbUpload.do", "upload.do"}) {
		t.Error(f.log)
	}
	if !bytes.Equal(f.files["upload.do"], img) {
		t.Error("原图内容不符")
	}
	if cfg, err := png.DecodeConfig(bytes.NewReader(f.files["thumbUpload.do"])); err != nil || cfg.Width != 540 || cfg.Height != 270 {
		t.Error("缩略图尺寸", cfg.Width, cfg.Height, err)
	}

	if f, _, err = run(cloud{needUpload: true, uploadCode: "25999"}); err != nil || f.log[len(f.log)-1] != "confirmUpload.do" {
		t.Error(err, f.log)
	}
	if f, _, err = run(cloud{}); err != nil || f.files["upload.do"] != nil {
		t.Error("秒传不应上传原图", err, f.log)
	}
	if _, _, err = run(cloud{needUpload: true, uploadCode: "29001"}); err == nil {
		t.Error("上传失败应报错")
	}
	if f, _, err = run(cloud{needUpload: true, asPart: true}); !errors.Is(err, ErrLargeFile) || len(f.log) != 1 {
		t.Error(err, f.log)
	}
	for _, bad := range []string{"http://a.vivo.com.cn", "https://evil.com", "https://vivo.com.cn.evil.com", "https://evilvivo.com.cn", "https://x@a.vivo.com.cn"} {
		if f, _, err = run(cloud{needUpload: true, uploadURL: bad}); err == nil || len(f.log) != 1 {
			t.Error(bad, err, f.log)
		}
	}
}

func TestDownload(t *testing.T) {
	var sts, hits int
	var mode string
	c := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "getStsToken.do") {
			sts++
			io.WriteString(w, `{"code":0,"data":{"stsToken":"S+T","stsRemaining":3600000}}`)
			return
		}
		hits++
		q := r.URL.Query()
		if q.Get("stsToken") != "S+T" || r.Header.Get("token") != "" || r.Host != "clouddisk-test.vivo.com.cn" {
			t.Error("下载请求不对", r.URL)
		}
		switch {
		case mode == "expired" && hits == 1:
			w.WriteHeader(403)
		case mode == "401":
			w.WriteHeader(401)
		case mode == "jsonerr":
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"code":29001,"msg":"x"}`)
		case mode == "redirect":
			http.Redirect(w, r, "https://evil.example.com/", 302)
		default:
			if strings.Contains(r.URL.Path, "/thumb/") {
				if r.URL.Path != "/api/file/webdisk/thumb/KEY/w108h108" || q.Get("openId") != testOpenID {
					t.Error(r.URL)
				}
			} else if r.URL.Path != "/api/file/webdisk/source/KEY" || q.Has("openId") {
				t.Error(r.URL)
			}
			w.Header().Set("Content-Type", "image/png")
			io.WriteString(w, "0123456789")
		}
	})
	ctx := context.Background()
	res := Resource{ResourceKey: "KEY", DomainAddr: storage}
	for _, thumb := range []bool{false, true} {
		data, ct, err := c.Download(ctx, res, thumb)
		if err != nil || string(data) != "0123456789" || ct != "image/png" {
			t.Fatal(ct, err)
		}
	}
	if sts != 1 {
		t.Error("stsToken 应缓存", sts)
	}
	mode, hits = "expired", 0
	if _, _, err := c.Download(ctx, res, false); err != nil || sts != 2 {
		t.Error("应换 token 重试", err, sts)
	}
	for _, m := range []string{"401", "jsonerr", "redirect"} {
		mode = m
		_, _, err := c.Download(ctx, res, false)
		if err == nil || strings.Contains(err.Error(), "S+T") || strings.Contains(err.Error(), "SECRET") {
			t.Error(m, err)
		}
		var ae *APIError
		if m == "401" && (!errors.As(err, &ae) || ae.Code != CodeUnauthorized) {
			t.Error(err)
		}
	}
	mode, c.maxDownload = "", 9
	if _, _, err := c.Download(ctx, res, false); err == nil {
		t.Error("超限应报错")
	}
	hits = 0
	if _, _, err := c.Download(ctx, Resource{ResourceKey: "KEY", DomainAddr: "table"}, false); err == nil || hits != 0 {
		t.Error("不受信任的地址不应请求", err)
	}
}

func TestThumb(t *testing.T) {
	if makeThumb(testImage(t, 100, 100)) != nil || makeThumb([]byte("not an image")) != nil {
		t.Error("应返回 nil")
	}
	var b bytes.Buffer
	jpeg.Encode(&b, image.NewGray(image.Rect(0, 0, 300, 900)), nil)
	plain := b.Bytes()
	cfg, err := png.DecodeConfig(bytes.NewReader(makeThumb(plain)))
	if err != nil || cfg.Width != 180 || cfg.Height != 540 {
		t.Error(cfg.Width, cfg.Height, err)
	}
	// 插入 EXIF Orientation=6。
	exif := append([]byte{0xFF, 0xD8, 0xFF, 0xE1, 0, 34}, "Exif\x00\x00II*\x00\x08\x00\x00\x00\x01\x00\x12\x01\x03\x00\x01\x00\x00\x00\x06\x00\x00\x00\x00\x00\x00\x00"...)
	rotated := append(exif, plain[2:]...)
	if jpegRotated(plain) || !jpegRotated(rotated) || makeThumb(rotated) != nil {
		t.Error("EXIF 方向判断错误")
	}
}

// 服务端直接断开连接：只读接口重试一次，写入接口不重试。
func TestRetryOnClosedConnection(t *testing.T) {
	hits := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits[r.URL.Path]++
		if r.Header.Get("Accept") == "" {
			t.Error("缺少 Accept")
		}
		if hits[r.URL.Path] == 1 {
			conn, _, _ := w.(http.Hijacker).Hijack()
			conn.Close()
			return
		}
		io.WriteString(w, `{"code":0,"data":{"updateCount":7}}`)
	}))
	defer srv.Close()
	c := NewClient("t", "o")
	c.BaseURL = srv.URL
	if n, err := c.UpdateCount(context.Background()); err != nil || n != 7 {
		t.Fatal(n, err)
	}
	if err := c.RestoreNotes(context.Background(), 1, []string{"g"}); err == nil || hits["/service/recover"] != 1 {
		t.Fatal("写入接口不应重试", err, hits)
	}
}
