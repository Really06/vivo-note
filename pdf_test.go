package main

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"vivonote/internal/service"
	"vivonote/internal/store"
	"vivonote/internal/syncer"
)

// 需要本机有 Edge。设 PDF_HTML / PDF_OUT 可把任意文档转出来人工检查。
func TestRenderPDF(t *testing.T) {
	if findEdge() == "" {
		t.Skip("没有 Edge")
	}
	s := &Shell{dataDir: t.TempDir()}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if in := os.Getenv("PDF_HTML"); in != "" {
		html, err := os.ReadFile(in)
		if err != nil {
			t.Fatal(err)
		}
		out, err := s.renderPDF(ctx, string(html))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(os.Getenv("PDF_OUT"), out, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	for n, want := range map[int]int{1: 1, 200: 2} { // 超过一页的至少两页
		out, err := s.renderPDF(ctx, "<!doctype html><html><head><meta charset=utf-8><title>x</title></head><body>"+strings.Repeat("<p>段落</p>", n)+"</body></html>")
		if err != nil {
			t.Fatal(err)
		}
		if got := len(pdfPage.FindAll(out, 2)); got != want {
			t.Errorf("%d 段：%d 页", n, got)
		}
	}
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	s.svc = service.New(st, syncer.New(st), service.Hooks{})
	n, _ := st.Create("")
	img, err := s.svc.AddImage(n.GUID, "", "", "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==")
	if err != nil {
		t.Fatal(err)
	}
	out, err := s.renderPDF(ctx, `<!doctype html><html><head></head><body><img src="/res/`+img.GUID+`" width="50"><img src="/res/00000000000000000000000000000000"></body></html>`)
	if err != nil || !strings.Contains(string(out), "/Subtype /Image") {
		t.Error("图片应嵌入，缺失的图片不影响导出", err)
	}
	time.Sleep(3 * time.Second) // 等 Edge 退出，好让临时目录能删掉
}
