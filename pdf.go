package main

import (
	"bytes"
	"context"
	"errors"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows/registry"

	"vivonote/internal/service"
)

var (
	resURL  = regexp.MustCompile(`src="/res/([0-9A-Za-z]{16,64})"`)
	pdfPage = regexp.MustCompile(`/Type\s*/Page[^s]`)

	errNoBrowser = errors.New("没有找到 Microsoft Edge，请改用「打印」并选择“另存为 PDF”")
)

// pageNumbers 只在超过一页时加上。
const pageNumbers = `<style>@page{@bottom-center{content:counter(page) " / " counter(pages);font:9pt "Segoe UI",sans-serif;color:#8e8e93}}</style></head>`

// ExportPDF 把界面排好版的文档存为 PDF；取消返回 false。
func (s *Shell) ExportPDF(guid, html string) (bool, error) {
	p, err := s.app.Dialog.SaveFile().SetFilename(service.ExportName(s.svc, guid)+".pdf").AddFilter("PDF", "*.pdf").
		AttachToWindow(s.window()).PromptForSingleSelection()
	if err != nil || p == "" {
		return false, err
	}
	if !strings.EqualFold(filepath.Ext(p), ".pdf") {
		p += ".pdf"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	data, err := s.renderPDF(ctx, html)
	if err != nil {
		log.Println("导出 PDF 失败:", err)
		if errors.Is(err, errNoBrowser) {
			return false, err
		}
		return false, errors.New("生成 PDF 失败，可改用「打印」并选择“另存为 PDF”")
	}
	if err := os.WriteFile(p, data, 0o644); err != nil {
		return false, errors.New("保存失败，文件可能正被其他程序打开")
	}
	return true, nil
}

// renderPDF 用系统自带的 Edge 在后台把文档转成 PDF。文档和图片只写到临时目录，用完即删。
func (s *Shell) renderPDF(ctx context.Context, html string) ([]byte, error) {
	edge := findEdge()
	if edge == "" {
		return nil, errNoBrowser
	}
	dir, err := os.MkdirTemp(s.dataDir, "pdf-")
	if err != nil {
		return nil, err
	}
	defer func() { go removeSoon(dir) }()
	n := 0
	html = resURL.ReplaceAllStringFunc(html, func(m string) string {
		guid := resURL.FindStringSubmatch(m)[1]
		data, _, err := service.ReadRes(ctx, s.svc, guid)
		if err != nil {
			log.Printf("导出 PDF：图片 %s 读取失败 (%T)", guid, err)
			return ""
		}
		n++
		if os.WriteFile(filepath.Join(dir, guid), data, 0o600) != nil {
			return ""
		}
		return `src="` + guid + `"`
	})
	out, err := runEdge(ctx, edge, dir, html)
	if err == nil && len(pdfPage.FindAll(out, 2)) > 1 {
		out, err = runEdge(ctx, edge, dir, strings.Replace(html, "</head>", pageNumbers, 1))
	}
	return out, err
}

func runEdge(ctx context.Context, edge, dir, html string) ([]byte, error) {
	run, err := os.MkdirTemp(dir, "run-")
	if err != nil {
		return nil, err
	}
	page, out := filepath.Join(dir, "page.html"), filepath.Join(run, "out.pdf")
	if err := os.WriteFile(page, []byte(html), 0o600); err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, edge, "--headless=new", "--disable-gpu", "--no-first-run", "--disable-extensions", "--disable-sync",
		"--user-data-dir="+filepath.Join(run, "profile"), "--no-pdf-header-footer", "--print-to-pdf="+out, "file:///"+filepath.ToSlash(page))
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if err := cmd.Run(); err != nil {
		return nil, err
	}
	// 启动进程会先退出，由后台进程写文件，要等到写完
	for {
		if b, err := os.ReadFile(out); err == nil && bytes.Contains(b[max(0, len(b)-32):], []byte("%%EOF")) {
			return b, nil
		}
		select {
		case <-ctx.Done():
			return nil, errors.New("等待 Edge 生成 PDF 超时")
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func findEdge() string {
	const key = `SOFTWARE\Microsoft\Windows\CurrentVersion\App Paths\msedge.exe`
	for _, root := range []registry.Key{registry.LOCAL_MACHINE, registry.CURRENT_USER} {
		if k, err := registry.OpenKey(root, key, registry.QUERY_VALUE); err == nil {
			p, _, err := k.GetStringValue("")
			k.Close()
			if _, e := os.Stat(p); err == nil && e == nil {
				return p
			}
		}
	}
	return ""
}

// removeSoon 删除临时目录；Edge 退出前可能还占用着，重试几次。
func removeSoon(dir string) {
	for range 20 {
		if os.RemoveAll(dir) == nil {
			return
		}
		time.Sleep(time.Second)
	}
	log.Println("未能删除 PDF 临时目录，下次启动时清理")
}

// cleanPDFTemp 清理上次异常退出留下的临时目录。
func cleanPDFTemp(dataDir string) {
	left, _ := filepath.Glob(filepath.Join(dataDir, "pdf-*"))
	for _, d := range left {
		if fi, err := os.Stat(d); err == nil && time.Since(fi.ModTime()) > 10*time.Minute { // 较新的可能正由另一个实例使用
			_ = os.RemoveAll(d)
		}
	}
}
