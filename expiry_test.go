package main

import (
	"testing"
	"time"

	"vivonote/internal/syncer"
)

func TestExpiry(t *testing.T) {
	var sent []string
	visible := false
	e := &expiry{visible: func() bool { return visible }, notify: func(title, _ string) { sent = append(sent, title) }, changed: func(LoginInfo) {}}
	start := time.Date(2026, 12, 25, 21, 0, 0, 0, time.Local)
	e.check(start)
	e.set(start)
	at := func(days float64) time.Time { return start.Add(time.Duration(days * 24 * float64(time.Hour))) }
	expect := func(what string, n int) {
		t.Helper()
		if len(sent) != n {
			t.Errorf("%s：通知 %v", what, sent)
		}
	}
	e.check(at(10))
	expect("还早", 0)
	visible = true
	e.check(at(11.5))
	expect("窗口开着由界面提醒", 0)
	visible = false
	e.check(at(11.5))
	e.check(at(11.6))
	expect("同一天一次", 1)
	e.check(at(12.5))
	expect("第二天再提醒", 2)
	e.onState(syncer.State{NeedLogin: true})
	e.onState(syncer.State{NeedLogin: true})
	expect("失效只通知一次", 3)
	e.check(at(14.5))
	expect("失效后不再重复提醒到期", 3)
	e.set(at(15))
	if e.info(at(15)).Soon {
		t.Error("重新登录后应重置")
	}
	e.onState(syncer.State{NeedLogin: true})
	expect("新的失效", 4)
	for d, want := range map[time.Duration]string{50 * time.Hour: "约 2 天后", 30 * time.Minute: "约 1 小时后", 71 * time.Hour: "约 3 天后"} {
		if got := leftText(d); got != want {
			t.Error(d, got)
		}
	}
}
