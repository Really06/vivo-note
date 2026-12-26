package vivo

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHistory(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "detail") {
			io.WriteString(w, `{"code":0,"data":{"guid":"v1","title":null,"content":"<p>旧</p>","versionTime":5}}`)
			return
		}
		io.WriteString(w, `{"code":0,"data":{"resourceList":[],"historyRecordList":[{"guid":"v1","title":"甲","content":null,"deviceInfo":"手机","versionTime":5,"resources":[]},{"guid":"v0","versionTime":"3"}]}}`)
	}))
	defer srv.Close()
	c := NewClient("t", "o")
	c.BaseURL = srv.URL
	list, err := c.History(context.Background(), "n")
	if err != nil || len(list) != 2 || list[0].DeviceInfo != "手机" || list[1].VersionTime != 3 {
		t.Fatalf("%+v %v", list, err)
	}
	v, err := c.HistoryDetail(context.Background(), "v1")
	if err != nil || v.Content != "<p>旧</p>" {
		t.Fatalf("%+v %v", v, err)
	}
}
