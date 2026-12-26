package syncer

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"vivonote/internal/store"
	"vivonote/internal/syncer/fakevivo"
	"vivonote/internal/vivo"
)

// versions 返回云端版本的正文，新的在前。
func (v *env) versions(guid string) string {
	var out []string
	for _, x := range v.srv.Versions[guid] {
		out = append(out, x.Content)
	}
	return strings.Join(out, " ")
}

func (v *env) wantVersions(what, guid, want string) {
	v.t.Helper()
	if got := v.versions(guid); got != want {
		v.t.Errorf("%s：历史版本为 %q，应为 %q", what, got, want)
	}
}

// due 返回 d 之后到期的条数。
func (v *env) due(d time.Duration) int {
	v.t.Helper()
	l, err := v.st.DueHistory(time.Now().Add(d), false, 100)
	v.check(err)
	return len(l)
}

// leave 执行一轮退出前的同步，不等编辑停下就上报。
func (v *env) leave() {
	v.eng.leaving = true
	v.eng.run(context.Background())
	v.eng.leaving = false
}

func TestHistoryReport(t *testing.T) {
	v := newEnv(t)
	v.srv.Put(g(1), "甲", "原文")
	v.sync()
	if v.due(24*time.Hour) != 0 {
		t.Error("没有在电脑上编辑过，不应上报")
	}
	// 一段编辑合并成一版，并补上云端没有的原文
	v.save(g(1), nil, p("改一"))
	v.sync()
	v.save(g(1), nil, p("改二"))
	v.sync()
	if v.srv.CallCount("history")+v.srv.CallCount("report") != 0 {
		t.Error("编辑刚停下，不应上报")
	}
	if v.due(store.HistoryIdle-time.Minute) != 0 || v.due(store.HistoryIdle+time.Minute) != 1 {
		t.Error("应在停止编辑 10 分钟后到期")
	}
	v.leave()
	v.wantVersions("合并", g(1), "改二 原文")
	if v.due(24*time.Hour) != 0 {
		t.Error("上报后应清除记录")
	}
	// 再改：云端最新一版就是改动前的内容，不重复
	v.save(g(1), nil, p("改三"))
	v.sync()
	v.leave()
	v.wantVersions("再次编辑", g(1), "改三 改二 原文")
	// 改完又改回去，不产生新版本
	v.save(g(1), nil, p("改四"))
	v.sync()
	v.save(g(1), nil, p("改三"))
	v.sync()
	v.leave()
	v.wantVersions("改回原样", g(1), "改三 改二 原文")
	// 手机改过但没有留下版本：补上手机的内容
	v.srv.Put(g(1), "甲", "手机改")
	v.sync()
	v.save(g(1), nil, p("改五"))
	v.sync()
	v.leave()
	v.wantVersions("手机改过", g(1), "改五 手机改 改三 改二 原文")
	// 置顶等属性不算内容改动
	v.check(v.st.SetStick(g(1), true))
	v.sync()
	if v.due(24*time.Hour) != 0 {
		t.Error("置顶不应产生历史版本")
	}
	// 新建的笔记没有原文
	n, err := v.st.Create("")
	v.check(err)
	v.save(n.GUID, p("新"), p("内容"))
	v.sync()
	v.leave()
	v.wantVersions("新建", n.GUID, "内容")
	v.settled()
}

func TestHistoryFailures(t *testing.T) {
	v := newEnv(t)
	v.srv.Put(g(1), "甲", "原文")
	v.sync()
	edit := func(s string) {
		v.save(g(1), nil, &s)
		v.sync()
	}
	ok := func(what string) {
		t.Helper()
		if s := v.eng.State(); s.Error != "" || !s.Online || s.NeedLogin || s.Pending != 0 {
			t.Errorf("%s：历史版本出错不应影响同步状态 %+v", what, s)
		}
	}
	// 断网：留着，恢复后上报
	edit("改一")
	v.srv.Hook = func(op, _ string) error {
		if op == "history" || op == "report" {
			return fakevivo.NetErr
		}
		return nil
	}
	v.leave()
	ok("断网")
	v.srv.Hook = nil
	// 已写入但没收到结果：重报不会多出一版
	v.srv.After = func(op, _ string) error {
		if op == "report" {
			return fakevivo.NetErr
		}
		return nil
	}
	v.leave()
	v.leave()
	v.srv.After = nil
	v.leave()
	v.wantVersions("重报", g(1), "改一 原文")
	if v.due(24*time.Hour) != 0 {
		t.Error("重报成功后应清除记录")
	}
	// 服务端拒绝：间隔加倍，几次后放弃，不影响笔记
	edit("改二")
	v.srv.Hook = func(op, _ string) error {
		if op == "report" {
			return &vivo.APIError{Path: "fake", Code: 20000}
		}
		return nil
	}
	v.leave()
	ok("被拒绝")
	if v.due(store.HistoryIdle+time.Minute) != 0 || v.due(2*store.HistoryIdle+time.Minute) != 1 {
		t.Error("被拒绝后应延长间隔")
	}
	h, err := v.st.History(g(1))
	v.check(err)
	for range 4 {
		v.check(v.st.HistoryFailed(h))
	}
	if v.due(24*time.Hour) != 0 {
		t.Error("多次被拒绝后应放弃")
	}
	v.srv.Hook = nil
	v.remote(g(1), "甲", "改二")
	// 推送成功但没收到结果，由拉取确认：同样要上报
	v.save(g(1), nil, p("改三"))
	v.srv.After = func(op, _ string) error { return fakevivo.NetErr }
	v.eng.run(context.Background())
	v.srv.After = nil
	v.sync()
	v.leave()
	v.wantVersions("推送结果丢失", g(1), "改三 改二 改一 原文")
}

func TestHistoryDropped(t *testing.T) {
	v := newEnv(t)
	for i, change := range []func(*vivo.Note, *string){
		func(n *vivo.Note, c *string) { n.EncryptType, *c = 1, "密文" },
		func(n *vivo.Note, _ *string) { n.Deleted = vivo.DeletedExpunged },
	} {
		id := g(i + 1)
		v.srv.Put(id, "甲", "原文")
		v.sync()
		v.save(id, nil, p("改"))
		v.sync()
		if v.due(time.Hour) != 1 {
			t.Fatal("应有待上报的版本")
		}
		v.srv.Edit(id, change)
		v.sync()
		if v.due(time.Hour) != 0 {
			t.Error("加密或永久删除后不应再保留、上报明文", i)
		}
	}
}

// 隔了一段时间才上报，期间手机又改过：电脑的版本排在中间，不丢也不重复。
func TestHistoryLate(t *testing.T) {
	v := newEnv(t)
	v.srv.Put(g(1), "甲", "原文")
	v.sync()
	v.save(g(1), nil, p("电脑改"))
	v.sync()
	v.srv.Put(g(1), "甲", "手机改")
	v.check(v.srv.ReportVersion(context.Background(), 0, g(1), vivo.Version{GUID: "phone", Title: "甲", Content: "手机改", VersionTime: time.Now().Add(time.Hour).UnixMilli()}))
	v.sync()
	v.leave()
	v.wantVersions("晚上报", g(1), "手机改 电脑改 原文")
	v.remote(g(1), "甲", "手机改")
}

// 编辑很多笔记时分批上报；退出时也会上报。
func TestHistoryBatchAndStop(t *testing.T) {
	v := newEnv(t)
	for i := range historyBatch + 2 {
		v.srv.Put(g(i+1), "甲", "原文")
	}
	v.sync()
	for i := range historyBatch + 2 {
		v.save(g(i+1), nil, p(fmt.Sprint("改", i)))
	}
	v.sync()
	v.leave()
	if n := v.due(time.Hour); n != 2 {
		t.Errorf("应剩 2 条，实际 %d", n)
	}
	v.eng.Start(context.Background())
	v.eng.Stop()
	if n := v.due(time.Hour); n != 0 {
		t.Errorf("退出时应上报剩下的，还有 %d 条", n)
	}
}
