package syncer

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"vivonote/internal/store"
	"vivonote/internal/syncer/fakevivo"
	"vivonote/internal/vivo"
)

type env struct {
	t      *testing.T
	st     *store.Store
	eng    *Engine
	srv    *fakevivo.Server
	events []string // 收到的变更通知，"*" 为整体刷新
	states []State
}

func g(i int) string { return fmt.Sprintf("%032x", i) }

func newEnv(t *testing.T) *env {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	v := &env{t: t, st: st, eng: New(st), srv: fakevivo.New()}
	v.eng.SetHooks(func(s State) { v.states = append(v.states, s) }, func(gs []string) {
		if len(gs) == 0 {
			gs = []string{"*"}
		}
		v.events = append(v.events, gs...)
	})
	v.eng.SetClient(v.srv)
	return v
}

// sync 同步执行一轮（不启动后台协程）。
func (v *env) sync() {
	v.t.Helper()
	v.eng.run(context.Background())
	if s := v.eng.State(); s.Error != "" {
		v.t.Fatalf("同步出错: %s", s.Error)
	}
}

func (v *env) save(guid string, title, content *string) *store.Note {
	v.t.Helper()
	n, conflict, _, err := v.st.Save(guid, v.note(guid).RemoteRev, title, content)
	v.check(err)
	if conflict != nil {
		v.t.Fatal("不应产生冲突副本")
	}
	return n
}

func (v *env) check(err error) {
	v.t.Helper()
	if err != nil {
		v.t.Fatal(err)
	}
}

func (v *env) note(guid string) *store.Note {
	v.t.Helper()
	n, err := v.st.Note(guid)
	v.check(err)
	return n
}

func (v *env) all() []*store.Note {
	v.t.Helper()
	l, err := v.st.List(store.Query{Scope: "all"})
	v.check(err)
	return l
}

// copyOf 找到唯一的冲突副本。
func (v *env) copyOf(title string) *store.Note {
	v.t.Helper()
	var found *store.Note
	for _, n := range v.all() {
		if strings.HasSuffix(n.Title, "（电脑冲突副本）") {
			if found != nil {
				v.t.Fatal("冲突副本不止一份")
			}
			found = v.note(n.GUID)
		}
	}
	if found == nil {
		v.t.Fatal("没有冲突副本")
	}
	if found.Title != title+"（电脑冲突副本）" {
		v.t.Fatalf("副本标题 %q", found.Title)
	}
	return found
}

func (v *env) noCopy() {
	v.t.Helper()
	for _, n := range v.all() {
		if strings.HasSuffix(n.Title, "副本）") {
			v.t.Fatal("不应产生冲突副本")
		}
	}
}

func (v *env) remote(guid, title, content string) {
	v.t.Helper()
	n, c, ok := v.srv.Get(guid)
	if !ok || n.Title != title || c != content {
		v.t.Fatalf("服务端 = %q %q（存在=%v），应为 %q %q", n.Title, c, ok, title, content)
	}
}

// settled 检查本地没有待推送内容，且再同步一轮不会有任何变化或写入。
func (v *env) settled() {
	v.t.Helper()
	if p := v.eng.State().Pending; p != 0 {
		v.t.Fatalf("仍有 %d 条待推送", p)
	}
	push := v.srv.CallCount("push")
	v.events = nil
	v.sync()
	v.sync()
	if len(v.events) != 0 || v.srv.CallCount("push") != push {
		v.t.Fatalf("应已稳定，却有通知 %v、新增推送 %d", v.events, v.srv.CallCount("push")-push)
	}
}

func p(s string) *string { return &s }

func TestFirstSyncAndIncremental(t *testing.T) {
	v := newEnv(t)
	v.srv.ChunkSize = 7
	v.srv.PutBook(g(900), "工作")
	for i := 1; i <= 40; i++ {
		v.srv.Put(g(i), fmt.Sprint("标题", i), fmt.Sprintf("<p>正文%d</p>", i))
	}
	v.srv.Edit(g(41), func(n *vivo.Note, c *string) { n.Title, n.EncryptType, *c = "密", 1, "密文" })
	v.srv.Edit(g(3), func(n *vivo.Note, c *string) { n.NoteBookGUID = g(900) })
	v.srv.Edit(g(4), func(n *vivo.Note, c *string) { n.Deleted = 0 })
	v.sync()
	if n := len(v.all()); n != 40 { // 40 - 回收站 1 + 加密 1
		t.Fatalf("笔记数 %d", n)
	}
	if v.srv.CallCount("chunk") < 6 {
		t.Error("应分块翻页")
	}
	if n := v.note(g(7)); n.Content != "<p>正文7</p>" || !n.Ready || n.Digest != "正文7" {
		t.Errorf("正文不对: %+v", n)
	}
	if n := v.note(g(41)); n.Ready || n.Content != "" {
		t.Error("加密笔记不应取正文")
	}
	books, _, _, _, err := v.st.Notebooks()
	v.check(err)
	if len(books) != 1 || books[0].Count != 1 || books[0].Name != "工作" {
		t.Errorf("笔记本 %+v", books)
	}
	var last *Progress
	for _, s := range v.states {
		if s.FirstSync != nil {
			last = s.FirstSync
		}
	}
	if last == nil || last.Done != 41 || last.Total != 41 || v.eng.State().FirstSync != nil {
		t.Errorf("首次同步进度 %+v", last)
	}
	v.settled()

	// 增量：只取变化的一条
	c := v.srv.CallCount("content")
	v.srv.Put(g(7), "新标题", "<p>新正文</p>")
	v.sync()
	if n := v.note(g(7)); n.Title != "新标题" || n.Content != "<p>新正文</p>" || n.Dirty != 0 {
		t.Errorf("增量未生效: %+v", n)
	}
	if d := v.srv.CallCount("content") - c; d != 1 {
		t.Errorf("取了 %d 次正文", d)
	}
	if fmt.Sprint(v.events) != fmt.Sprint([]string{g(7)}) {
		t.Errorf("通知 %v", v.events)
	}
	// 远端删除
	v.srv.Edit(g(7), func(n *vivo.Note, _ *string) { n.Deleted = 0 })
	v.srv.Edit(g(8), func(n *vivo.Note, _ *string) { n.Deleted = -1 })
	v.sync()
	if v.note(g(7)).Deleted != 0 || len(v.all()) != 38 {
		t.Error("远端删除未生效")
	}
	v.settled()
}

func TestContentResume(t *testing.T) {
	v := newEnv(t)
	for i := 1; i <= 20; i++ {
		v.srv.Put(g(i), "", fmt.Sprintf("<p>%d</p>", i))
	}
	var n atomic.Int32
	v.srv.Hook = func(op, _ string) error {
		if op == "content" && n.Add(1) > 8 {
			return fakevivo.NetErr
		}
		return nil
	}
	v.eng.run(context.Background())
	if s := v.eng.State(); s.Online || s.Error == "" {
		t.Fatalf("应处于离线状态: %+v", s)
	}
	done, total, _ := v.st.ContentProgress()
	if done == 0 || done == total || total != 20 {
		t.Fatalf("进度 %d/%d", done, total)
	}
	v.srv.Hook = nil
	before := v.srv.CallCount("content")
	v.sync()
	if d := v.srv.CallCount("content") - before; d != 20-done {
		t.Errorf("续传取了 %d 条，应为 %d", d, 20-done)
	}
	if done, _, _ := v.st.ContentProgress(); done != 20 {
		t.Error("续传未完成")
	}
	v.settled()
}

// 服务端异常返回空正文时，不能当作真实内容，更不能让用户在空白上编辑后覆盖云端。
func TestSuspectEmptyContent(t *testing.T) {
	v := newEnv(t)
	v.srv.Edit(g(1), func(n *vivo.Note, c *string) { n.ContentDigest = "有内容" })
	v.eng.run(context.Background())
	if v.note(g(1)).Ready || v.eng.State().Error == "" {
		t.Error("空正文应视为失败")
	}
	if _, _, _, err := v.st.Save(g(1), 0, nil, p("x")); err != store.ErrNotReady {
		t.Error("正文未就绪时不可编辑", err)
	}
}

func TestPushEdit(t *testing.T) {
	v := newEnv(t)
	v.srv.Put(g(1), "甲", "<p>一</p>")
	v.sync()
	v.save(g(1), nil, p("<p>二</p>"))
	if v.eng.State().Pending != 1 {
		t.Error("待推送数应为 1")
	}
	v.srv.Hook = func(op, _ string) error { return nil }
	v.sync()
	v.remote(g(1), "甲", "<p>二</p>")
	if usn, _ := v.st.LastUSN(); usn != 2 {
		t.Errorf("连续序号应直接推进 lastUSN，得到 %d", usn)
	}
	v.settled()
	// 相同内容与仅 style 空白差异都不算改动
	if _, _, changed, _ := v.st.Save(g(1), 1, p("甲"), p("<p>二</p>")); changed {
		t.Error("内容相同不应写入")
	}
	// 只改标题、置顶、移动、删除、恢复
	v.srv.PutBook(g(900), "本")
	v.sync()
	v.save(g(1), p("乙"), nil)
	v.check(v.st.SetStick(g(1), true))
	v.check(v.st.Move(g(1), g(900)))
	v.sync()
	v.remote(g(1), "乙", "<p>二</p>")
	if n, _, _ := v.srv.Get(g(1)); n.StickTop != 1 || n.StickTopTime == 0 || n.NoteBookGUID != g(900) {
		t.Errorf("置顶/移动未推送 %+v", n)
	}
	v.settled()
	v.check(v.st.SetBgColor(g(1), "103"))
	v.sync()
	if n, _, _ := v.srv.Get(g(1)); n.BgColor != "103" {
		t.Errorf("底色未推送 %+v", n)
	}
	v.settled()
	v.srv.PutResource(vivo.Resource{GUID: g(500), NoteGUID: g(1)}) // 级联使序号不连续
	v.sync()
	v.check(v.st.Trash(g(1)))
	v.sync()
	if n, _, _ := v.srv.Get(g(1)); n.Deleted != 0 {
		t.Error("应已进回收站")
	}
	v.settled()
	v.check(v.st.Restore(g(1)))
	v.sync()
	if n, _, _ := v.srv.Get(g(1)); n.Deleted != 1 || v.note(g(1)).Deleted != 1 {
		t.Error("应已恢复")
	}
	v.settled()
	v.remote(g(1), "乙", "<p>二</p>")
}

// 推送请求进行中用户继续编辑：新内容不能丢，也不能被清掉待推送标记。
func TestEditDuringPush(t *testing.T) {
	v := newEnv(t)
	v.srv.Put(g(1), "", "<p>一</p>")
	v.sync()
	v.save(g(1), nil, p("<p>二</p>"))
	once := false
	v.srv.After = func(op, _ string) error {
		if !once {
			once = true
			v.save(g(1), nil, p("<p>三</p>"))
			if v.eng.State().Pending != 1 {
				t.Error("应保持待推送")
			}
		}
		return nil
	}
	v.sync()
	v.remote(g(1), "", "<p>三</p>")
	if v.srv.CallCount("push") != 2 {
		t.Errorf("推送 %d 次", v.srv.CallCount("push"))
	}
	v.noCopy()
	v.settled()
}

func TestConflictCopy(t *testing.T) {
	v := newEnv(t)
	v.srv.Put(g(1), "题", "<p>原</p>")
	v.sync()
	v.save(g(1), nil, p("<p>电脑</p>"))
	v.srv.Put(g(1), "题", "<p>手机</p>")
	v.sync()
	if n := v.note(g(1)); n.Content != "<p>手机</p>" {
		t.Errorf("原笔记应为手机版: %q", n.Content)
	}
	v.remote(g(1), "题", "<p>手机</p>")
	c := v.copyOf("题")
	v.remote(c.GUID, "题（电脑冲突副本）", "<p>电脑</p>")
	v.settled()
}

func TestNoFalseConflict(t *testing.T) {
	v := newEnv(t)
	v.srv.PutBook(g(900), "本")
	for i := 1; i <= 4; i++ {
		v.srv.Put(g(i), "题", `<p style="text-align:left;">原</p>`)
	}
	v.sync()
	edited := "<p>改</p>"
	for i := 1; i <= 4; i++ {
		v.save(g(i), nil, &edited)
	}
	v.srv.Edit(g(1), func(n *vivo.Note, _ *string) { n.NoteBookGUID = g(900) })                   // 仅移动
	v.srv.Put(g(2), "题", edited)                                                                  // 改成同样内容
	v.srv.Edit(g(3), func(_ *vivo.Note, c *string) { *c = `<p style="text-align: left;">原</p>` }) // 官方编辑器重存
	v.srv.Edit(g(4), func(n *vivo.Note, _ *string) { n.Title = "新题" })                            // 只改标题
	v.sync()
	v.noCopy()
	for i := 1; i <= 3; i++ {
		v.remote(g(i), "题", edited)
	}
	v.remote(g(4), "新题", edited)
	if n := v.note(g(1)); n.Book != g(900) {
		t.Error("应采用远端的笔记本")
	}
	v.settled()
}

func TestRemoteGoneLocalEdited(t *testing.T) {
	for _, deleted := range []int{0, -1} {
		v := newEnv(t)
		v.srv.Put(g(1), "题", "<p>原</p>")
		v.sync()
		v.save(g(1), nil, p("<p>电脑</p>"))
		v.srv.Edit(g(1), func(n *vivo.Note, _ *string) { n.Deleted = deleted })
		v.sync()
		c := v.copyOf("题")
		v.remote(c.GUID, c.Title, "<p>电脑</p>")
		if n := v.note(g(1)); n.Deleted != deleted || n.Content != "<p>原</p>" {
			t.Errorf("原笔记 %+v", n)
		}
		if n, _, _ := v.srv.Get(g(1)); n.Deleted != deleted {
			t.Error("不应改动已删除的远端笔记")
		}
		v.settled()
	}
}

// 拉取之后、推送之前手机又改了别的笔记：收到 50000 后重新拉取再推，且不漏掉手机的改动。
func TestStaleBaselineRetry(t *testing.T) {
	v := newEnv(t)
	v.srv.Put(g(1), "", "<p>一</p>")
	v.srv.Put(g(2), "", "<p>二</p>")
	v.sync()
	v.save(g(1), nil, p("<p>电脑</p>"))
	left := 2
	v.srv.Hook = func(op, _ string) error {
		if op == "push" && left > 0 {
			left--
			v.srv.Put(g(2), "", fmt.Sprintf("<p>手机%d</p>", left))
		}
		return nil
	}
	v.sync()
	v.remote(g(1), "", "<p>电脑</p>")
	if v.note(g(2)).Content != "<p>手机0</p>" {
		t.Error("漏掉了手机的改动")
	}
	v.noCopy()
	v.settled()

	// 一直冲突：3 次后放弃该笔记，不死循环、不丢改动
	v.save(g(1), nil, p("<p>再改</p>"))
	left = 1 << 30
	before := v.srv.CallCount("push")
	v.eng.run(context.Background())
	if d := v.srv.CallCount("push") - before; d != 3 || v.eng.State().Error == "" || v.eng.State().Pending != 1 {
		t.Errorf("推送 %d 次，状态 %+v", d, v.eng.State())
	}
	left = 0
	v.eng.SyncNow()
	v.sync()
	v.remote(g(1), "", "<p>再改</p>")
}

// 推送成功但响应丢失：下次拉取回来的是自己的内容，不算冲突；期间的新编辑继续推送。
func TestLostResponse(t *testing.T) {
	v := newEnv(t)
	v.srv.Put(g(1), "", "<p>一</p>")
	v.sync()
	v.save(g(1), nil, p("<p>二</p>"))
	n, err := v.st.Create("")
	v.check(err)
	v.save(n.GUID, p("新建"), p("<p>a</p>"))
	v.srv.After = func(op, guid string) error { return fakevivo.NetErr }
	v.eng.run(context.Background()) // 第一条已写入，响应丢失
	v.eng.run(context.Background()) // 第二条同样
	if v.eng.State().Online {
		t.Error("应为离线")
	}
	v.save(g(1), nil, p("<p>三</p>"))
	v.save(n.GUID, nil, p("<p>b</p>"))
	v.srv.After = nil
	v.sync()
	v.noCopy()
	v.remote(g(1), "", "<p>三</p>")
	v.remote(n.GUID, "新建", "<p>b</p>")
	if len(v.srv.GUIDs()) != 2 {
		t.Errorf("服务端笔记 %v", v.srv.GUIDs())
	}
	v.settled()
}

// RemoteRev 只在远端版本替换本地文字时变化；正文补完要带 guid 通知。
func TestRemoteRev(t *testing.T) {
	v := newEnv(t)
	v.srv.PutBook(g(900), "本")
	v.srv.Put(g(1), "题", "<p>一</p>")
	v.sync()
	if !slices.Contains(v.events, "*") || !slices.Contains(v.events, g(1)) {
		t.Errorf("通知 %v", v.events)
	}
	rev := v.note(g(1)).RemoteRev
	v.save(g(1), p("新题"), p("<p>二</p>"))
	v.check(v.st.Move(g(1), g(900)))
	v.sync()
	v.settled()
	v.srv.Edit(g(1), func(n *vivo.Note, _ *string) { n.StickTop = 1 })
	v.sync()
	if got := v.note(g(1)).RemoteRev; got != rev {
		t.Errorf("本地保存、推送、回流及远端改属性不应改变 RemoteRev: %d → %d", rev, got)
	}
	v.srv.Put(g(1), "新题", "<p>三</p>")
	v.sync()
	if got := v.note(g(1)).RemoteRev; got != rev+1 {
		t.Errorf("RemoteRev = %d，应为 %d", got, rev+1)
	}
	v.save(g(1), nil, p("<p>电脑</p>"))
	v.srv.Edit(g(1), func(n *vivo.Note, _ *string) { n.Deleted = 0 })
	v.sync()
	if got := v.note(g(1)).RemoteRev; got != rev+2 {
		t.Errorf("远端删除撤回本地文字后 RemoteRev = %d，应为 %d", got, rev+2)
	}
}

func TestCreate(t *testing.T) {
	v := newEnv(t)
	n, err := v.st.Create("")
	v.check(err)
	v.save(n.GUID, nil, p("<p><br></p>"))
	v.sync()
	if v.srv.CallCount("push") != 0 || v.eng.State().Pending != 0 {
		t.Error("空笔记不应上传")
	}
	v.save(n.GUID, nil, p("<p>有内容</p>"))
	v.sync()
	v.remote(n.GUID, "", "<p>有内容</p>")
	v.settled()
	// 空白新笔记删除：直接消失，不上传
	e, _ := v.st.Create("")
	v.check(v.st.Trash(e.GUID))
	if _, err := v.st.Note(e.GUID); err != store.ErrNotFound {
		t.Error("空白新笔记应直接删除", err)
	}
	// 有内容的新笔记删除：上传后进回收站，之后可恢复
	m, _ := v.st.Create("")
	v.save(m.GUID, p("x"), nil)
	v.check(v.st.Trash(m.GUID))
	v.sync()
	if r, _, ok := v.srv.Get(m.GUID); !ok || r.Deleted != 0 || r.Title != "x" {
		t.Errorf("应在云端回收站 %+v %v", r, ok)
	}
	v.check(v.st.Restore(m.GUID))
	v.sync()
	if r, _, _ := v.srv.Get(m.GUID); r.Deleted != 1 {
		t.Errorf("应已恢复 %+v", r)
	}
	// 上传前就撤销删除
	u, _ := v.st.Create("")
	v.save(u.GUID, p("z"), nil)
	v.check(v.st.Trash(u.GUID))
	v.check(v.st.Restore(u.GUID))
	v.sync()
	if r, _, ok := v.srv.Get(u.GUID); !ok || r.Deleted != 1 {
		t.Errorf("应正常上传 %+v %v", r, ok)
	}
	// 正在上传时删除：随后移入回收站
	k, _ := v.st.Create("")
	v.save(k.GUID, p("y"), nil)
	v.srv.Hook = func(op, guid string) error {
		if op == "push" && guid == k.GUID && v.note(k.GUID).Deleted == 1 {
			v.check(v.st.Trash(k.GUID))
		}
		return nil
	}
	v.sync()
	if r, _, ok := v.srv.Get(k.GUID); !ok || r.Deleted != 0 {
		t.Errorf("应已进回收站 %+v %v", r, ok)
	}
	v.settled()
}

func imgTag(name string) string { return `<vnote-image filename="` + name + `"></vnote-image>` }

func TestImage(t *testing.T) {
	v := newEnv(t)
	v.srv.Put(g(1), "", "<p>一</p>")
	v.srv.Put(g(2), "", "<p>二</p>")
	v.sync()
	img := g(700)
	name := "IMG_20261225_202212400_guid(" + img + ").png"
	v.check(v.st.WriteBlob(img, false, []byte("\x89PNG\r\n\x1a\n....")))
	v.check(v.st.AddImage(g(1), img, name, "png", 12))
	content := "<p>一</p>" + imgTag(name)
	if n := v.save(g(1), nil, &content); n.Thumb != img {
		t.Errorf("thumb = %q", n.Thumb)
	}
	v.save(g(2), nil, p("<p>二改</p>"))
	uploaded := ""
	v.srv.Hook = func(op, arg string) error {
		if op == "upload" {
			uploaded = arg
			return &vivo.APIError{Path: "upload", Code: 23000}
		}
		return nil
	}
	v.eng.run(context.Background())
	v.remote(g(1), "", "<p>一</p>")  // 图片失败，正文不推
	v.remote(g(2), "", "<p>二改</p>") // 不影响别的笔记
	if s := v.eng.State(); s.Pending != 1 || !strings.Contains(s.Error, "云空间不足") {
		t.Errorf("状态 %+v", s)
	}
	v.srv.Hook = nil
	v.eng.SyncNow()
	v.sync()
	v.remote(g(1), "", content)
	if r := v.srv.Resource(img); r == nil || r.NoteGUID != g(1) || r.ResourceKey == "" || r.Name != name || uploaded != name {
		t.Errorf("资源 %+v，上传名 %q", r, uploaded)
	}
	v.settled()

	// 冲突副本有自己的资源记录，名称不变，正文不必改写
	mine := content + "<p>电脑</p>"
	v.save(g(1), nil, &mine)
	v.srv.Put(g(1), "", content+"<p>手机</p>")
	v.sync()
	c := v.copyOf("")
	r := v.srv.Resource(c.Thumb)
	if c.Content != mine || c.Thumb == img || r == nil || r.NoteGUID != c.GUID || r.Name != name || r.ResourceKey != v.srv.Resource(img).ResourceKey {
		t.Errorf("副本附件 %+v", r)
	}
	// 跨笔记粘贴同一图片
	pasted := "<p>二</p>" + imgTag(name)
	n := v.save(g(2), nil, &pasted)
	v.sync()
	if r := v.srv.Resource(n.Thumb); r == nil || r.NoteGUID != g(2) || n.Content != pasted {
		t.Errorf("粘贴的附件 %+v", r)
	}
	v.settled()
}

// 缩略图取正文中第一张能对应到的未删除图片；文件名要反转义，兼容 guid 写法，附件可晚于正文到达。
func TestThumb(t *testing.T) {
	v := newEnv(t)
	res := func(i, note, category int, name string) {
		v.srv.PutResource(vivo.Resource{GUID: g(i), NoteGUID: g(note), Name: name, ResourceKey: "k", Category: category})
	}
	res(500, 1, 3, "已从正文移除.png")
	res(501, 1, 5, "录音.m4a")
	res(502, 1, 4, "a&b.png")
	res(503, 1, 3, "c.png")
	v.srv.Put(g(1), "", imgTag("不存在.png")+`<vnote-audio filename="录音.m4a"></vnote-audio>`+imgTag("a&amp;b.png")+imgTag("c.png"))
	res(504, 2, 3, "旧.png")
	v.srv.Put(g(2), "", `<vnote-image guid="`+g(504)+`"></vnote-image>`)
	v.srv.Put(g(3), "", imgTag("晚到.png"))
	res(506, 4, 3, "晚到.png") // 普通文件名不跨笔记匹配
	v.sync()
	for i, want := range map[int]string{1: g(502), 2: g(504), 3: ""} {
		if n := v.note(g(i)); n.Thumb != want {
			t.Errorf("笔记 %d thumb = %q", i, n.Thumb)
		}
	}
	rs, err := v.st.NoteResources(v.note(g(1)))
	if v.check(err); len(rs) != 4 {
		t.Errorf("应返回全部未删除附件: %d", len(rs))
	}
	v.events = nil
	res(505, 3, 3, "晚到.png")
	v.sync()
	if v.note(g(3)).Thumb != g(505) || !slices.Contains(v.events, g(3)) {
		t.Error("附件到达后应更新缩略图并通知")
	}
	v.settled()
}

func TestOfflineAndUnauthorized(t *testing.T) {
	v := newEnv(t)
	v.srv.Put(g(1), "", "<p>一</p>")
	v.sync()
	v.save(g(1), nil, p("<p>二</p>"))
	v.srv.Hook = func(string, string) error { return fakevivo.NetErr }
	v.eng.run(context.Background())
	if s := v.eng.State(); s.Online || s.Pending != 1 || s.NeedLogin {
		t.Errorf("断网状态 %+v", s)
	}
	v.srv.Hook = func(string, string) error { return fakevivo.Unauthorized() }
	v.eng.run(context.Background())
	if s := v.eng.State(); !s.NeedLogin || s.Pending != 1 {
		t.Errorf("401 状态 %+v", s)
	}
	n := v.srv.CallCount("count")
	v.eng.run(context.Background())
	if v.srv.CallCount("count") != n {
		t.Error("需要登录时不应再请求")
	}
	v.srv.Hook = nil
	v.eng.SetClient(v.srv)
	v.sync()
	v.remote(g(1), "", "<p>二</p>")
	if s := v.eng.State(); !s.Online || s.NeedLogin || !s.LoggedIn {
		t.Errorf("恢复后状态 %+v", s)
	}
	v.settled()
}

// 服务端对每个请求都报不明错误时，应中止而不是逐条碰壁，之后能恢复。
func TestServerBroken(t *testing.T) {
	v := newEnv(t)
	for i := 1; i <= 30; i++ {
		v.srv.Put(g(i), "", "<p>x</p>")
	}
	v.srv.Hook = func(op, _ string) error {
		if op == "content" {
			time.Sleep(20 * time.Millisecond)
			return errors.New("HTTP 502")
		}
		return nil
	}
	v.eng.run(context.Background())
	if n := v.srv.CallCount("content"); n > 10 {
		t.Errorf("请求了 %d 次", n)
	}
	v.srv.Hook = nil
	v.eng.SyncNow()
	v.sync()
	v.settled()
}

func fast(e *Engine) {
	e.t = timing{debounce: 30 * time.Millisecond, debounceMax: 200 * time.Millisecond, pollOpen: 50 * time.Millisecond, pollClosed: time.Hour,
		backoffMin: 20 * time.Millisecond, backoffMax: 50 * time.Millisecond, flush: time.Second, noteRetryMin: time.Millisecond, noteRetry: time.Millisecond}
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatal("等待超时: " + what)
}

func saveNow(t *testing.T, st *store.Store, guid string, title, content *string) {
	t.Helper()
	n, err := st.Note(guid)
	if err == nil {
		_, _, _, err = st.Save(guid, n.RemoteRev, title, content)
	}
	if err != nil {
		t.Fatal(err)
	}
}

func TestLoop(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	srv := fakevivo.New()
	srv.Put(g(1), "", "<p>一</p>")
	var offline atomic.Bool
	srv.Hook = func(string, string) error {
		if offline.Load() {
			return fakevivo.NetErr
		}
		return nil
	}
	e := New(st)
	fast(e)
	e.SetWindowOpen(true)
	e.Start(context.Background())
	time.Sleep(20 * time.Millisecond)
	if srv.CallCount("count") != 0 {
		t.Error("未登录不应请求")
	}
	e.SetClient(srv)
	content := func(guid string) string {
		n, err := st.Note(guid)
		if err != nil {
			return ""
		}
		return n.Content
	}
	remote := func() string { _, c, _ := srv.Get(g(1)); return c }
	waitFor(t, "首次同步", func() bool { return content(g(1)) == "<p>一</p>" })
	srv.Put(g(1), "", "<p>手机</p>")
	waitFor(t, "轮询", func() bool { return content(g(1)) == "<p>手机</p>" })
	saveNow(t, st, g(1), nil, p("<p>电脑</p>"))
	e.LocalChanged()
	waitFor(t, "推送", func() bool { return remote() == "<p>电脑</p>" })
	offline.Store(true)
	waitFor(t, "离线", func() bool { return !e.State().Online })
	saveNow(t, st, g(1), nil, p("<p>离线</p>"))
	e.LocalChanged()
	offline.Store(false)
	waitFor(t, "恢复", func() bool { return e.State().Online && remote() == "<p>离线</p>" })
	// 退出前推完
	e.SetWindowOpen(false)
	saveNow(t, st, g(1), nil, p("<p>退出</p>"))
	e.Stop()
	if remote() != "<p>退出</p>" {
		t.Error("退出前应推送完")
	}
	e.Stop() // 可重复调用
}

func TestStopTimeout(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	e := New(st)
	fast(e)
	e.t.flush = 100 * time.Millisecond
	n, _ := st.Create("")
	saveNow(t, st, n.GUID, p("x"), nil)
	e.SetClient(hang{fakevivo.New()})
	e.Start(context.Background())
	start := time.Now()
	e.Stop()
	if d := time.Since(start); d > time.Second {
		t.Errorf("退出用了 %v", d)
	}
	if e.State().Pending != 1 {
		t.Error("未推送的改动应保留")
	}
}

type hang struct{ *fakevivo.Server }

func (hang) UpdateCount(ctx context.Context) (int64, error) { <-ctx.Done(); return 0, ctx.Err() }

// 新表格：资源记录与正文在同一次提交，不走文件上传。
func TestTable(t *testing.T) {
	v := newEnv(t)
	v.srv.Put(g(1), "", "<p>一</p>")
	v.sync()
	v.check(v.st.AddTable(g(1), g(60), "TABLE_1_guid(x)"))
	v.save(g(1), nil, p(`<p>一</p><vnote-table filename="TABLE_1_guid(x)"><table-tr><table-td>a</table-td></table-tr></vnote-table>`))
	pushes := v.srv.CallCount("push")
	v.sync()
	if v.srv.CallCount("upload") != 0 || v.srv.CallCount("push") != pushes+1 {
		t.Error("应只提交一次且不上传文件")
	}
	r := v.srv.Resource(g(60))
	if r == nil || r.Category != 9 || r.ResType != 2 || r.ResourceKey != g(60) || r.DomainAddr != "table" || r.Mime != "table" || r.ClientType != "table" || r.NoteGUID != g(1) {
		t.Errorf("%+v", r)
	}
	v.settled()
}
