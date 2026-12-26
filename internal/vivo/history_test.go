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

func TestReportVersion(t *testing.T) {
	c := newTest(t, func(w http.ResponseWriter, r *http.Request) {
		m, reply := readParams(t, w, r)
		if r.URL.Path != "/note-api/history/note/report/v2" {
			t.Error(r.URL.Path)
		}
		x := m["createList"].([]any)[0].(map[string]any)
		rec := x["resources"].([]any)
		if len(rec) != 1 || rec[0].(map[string]any)["resourceGuid"] != "rec" || rec[0].(map[string]any)["guid"] == "rec" {
			t.Errorf("只有录音需要完整信息: %v", rec)
		}
		delete(x, "resources")
		jsonEqual(t, m, `{"lastUpdateCount":7,"deviceInfo":"桌面版","noteGuid":"n","createList":[{"guid":"v","noteGuid":"n","deleted":1,"auid":"",
			"title":"a","content":"bc","contentDigest":"摘要","contentMd5":"900150983cd24fb0d6963f7d28e17f72","versionTime":9,"resourceGuids":["img","rec"],"restoreTime":0}]}`)
		reply(ok("true"))
	})
	err := c.ReportVersion(context.Background(), 7, "n", Version{GUID: "v", Title: "a", Content: "bc", Digest: "摘要", VersionTime: 9,
		Resources: []Resource{{GUID: "img", Category: 3}, {GUID: "rec", Category: 5}}})
	if err != nil {
		t.Fatal(err)
	}
}
