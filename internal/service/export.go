package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"vivonote/internal/notemd"
	"vivonote/internal/store"
)

const attachDir = "附件"

// ReadRes 读取附件原文件（必要时下载），返回内容和文件名。
func ReadRes(ctx context.Context, s *Service, guid string) ([]byte, string, error) {
	r, err := s.st.Resource(guid)
	if err != nil {
		return nil, "", err
	}
	data, err := s.res.load(ctx, r, false)
	return data, r.Name, err
}

// ExportResult 是导出的统计。
type ExportResult struct {
	Notes, Skipped, MissingImages int
}

// Export 把全部正常笔记导出为 Markdown：按笔记本分目录，图片放在「附件」目录。加密和正文未下载的笔记跳过。
func Export(ctx context.Context, s *Service, dir string, progress func(done, total int)) (res ExportResult, err error) {
	notes, err := s.st.List(store.Query{Scope: "all"})
	if err != nil {
		return res, err
	}
	folders, err := bookFolders(s.st)
	if err != nil {
		return res, err
	}
	used := map[string]bool{}
	saved := map[string]string{} // 附件 blob → 文件名
	for i, item := range notes {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		progress(i, len(notes))
		n, err := s.st.Note(item.GUID)
		if err != nil {
			return res, err
		}
		if n.Encrypt != 0 || !n.Ready {
			res.Skipped++
			continue
		}
		folder := folders[n.Book]
		if folder == "" {
			folder = "未分类"
		}
		rs, err := s.st.NoteResources(n)
		if err != nil {
			return res, err
		}
		up := strings.Repeat("../", strings.Count(folder, "/")+1)
		image := func(filename, guid string) string {
			for _, r := range rs {
				if r.Name != filename && (guid == "" || r.GUID != guid) {
					continue
				}
				name, ok := saved[r.Blob]
				if !ok {
					data, err := s.res.load(ctx, &r, false)
					if err != nil {
						log.Printf("导出：附件 %s 读取失败 (%T)", r.GUID, err)
						break
					}
					name = unique(used, attachDir+"/"+safeName(r.Name, r.GUID), "")
					if err := writeFile(filepath.Join(dir, filepath.FromSlash(name)), data, time.UnixMilli(r.CreateTime)); err != nil {
						log.Println("导出：写入附件失败:", err)
						break
					}
					saved[r.Blob] = name
				}
				return up + pathEscaper.Replace(name)
			}
			res.MissingImages++
			return ""
		}
		title := strings.TrimSpace(n.Title)
		if title == "" {
			title, _, _ = strings.Cut(strings.TrimSpace(n.Digest), "\n")
		}
		body := notemd.ToMarkdown(n.Content, notemd.Options{Image: image})
		if t := strings.TrimSpace(n.Title); t != "" {
			body = "# " + t + "\n\n" + body
		}
		const layout = "2006-01-02 15:04:05"
		body = fmt.Sprintf("---\ncreated: %s\nupdated: %s\n---\n\n%s",
			time.UnixMilli(n.CreateTime).Format(layout), time.UnixMilli(n.UpdateTime).Format(layout), body)
		file := unique(used, folder+"/"+safeName(title, "无标题"), ".md")
		if err := writeFile(filepath.Join(dir, filepath.FromSlash(file)), []byte(body), time.UnixMilli(n.UpdateTime)); err != nil {
			return res, err
		}
		res.Notes++
	}
	progress(len(notes), len(notes))
	if res.Notes == 0 {
		return res, errors.New("没有可导出的笔记")
	}
	return res, nil
}

var pathEscaper = strings.NewReplacer(" ", "%20", "(", "%28", ")", "%29")

// bookFolders 返回笔记本 guid 到目录路径（以 / 分隔）的对应。
func bookFolders(st *store.Store) (map[string]string, error) {
	books, _, _, _, err := st.Notebooks()
	if err != nil {
		return nil, err
	}
	by := map[string]store.Notebook{}
	for _, b := range books {
		by[b.GUID] = b
	}
	out := map[string]string{}
	for _, b := range books {
		p := ""
		seen := map[string]bool{}
		for cur, ok := b, true; ok && !seen[cur.GUID]; cur, ok = by[cur.Parent] {
			seen[cur.GUID] = true
			p = path.Join(safeName(cur.Name, "未命名笔记本"), p)
		}
		if p == attachDir {
			p += "_"
		}
		out[b.GUID] = p
	}
	return out, nil
}

var (
	badChars = regexp.MustCompile(`[<>:"/\\|?*\x00-\x1f\x{200b}\x{feff}]+`)
	reserved = regexp.MustCompile(`(?i)^(con|prn|aux|nul|com\d|lpt\d)(\.|$)`)
)

// safeName 把任意文字变成合法的 Windows 文件名。
func safeName(s, fallback string) string {
	s = strings.Join(strings.Fields(badChars.ReplaceAllString(s, " ")), " ")
	if r := []rune(s); len(r) > 60 {
		if ext := path.Ext(s); len(ext) > 1 && len(ext) < 6 {
			s = string(r[:55]) + ext
		} else {
			s = string(r[:60])
		}
	}
	s = strings.Trim(s, " .")
	if s == "" {
		return fallback
	}
	if reserved.MatchString(s) {
		s = "_" + s
	}
	return s
}

// unique 返回不重复的路径；Windows 不区分大小写。
func unique(used map[string]bool, base, ext string) string {
	if ext == "" {
		ext = path.Ext(base)
		base = strings.TrimSuffix(base, ext)
	}
	name := base + ext
	for i := 2; used[strings.ToLower(name)]; i++ {
		name = fmt.Sprintf("%s (%d)%s", base, i, ext)
	}
	used[strings.ToLower(name)] = true
	return name
}

func writeFile(p string, data []byte, t time.Time) error {
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(p, data, 0o644); err != nil {
		return err
	}
	_ = os.Chtimes(p, t, t)
	return nil
}

// ExportNote 把一条笔记导出为 Markdown（md）或纯文本（txt）文件。Markdown 的图片放在同名的「.assets」目录里。
func ExportNote(ctx context.Context, s *Service, guid, file, format string) error {
	n, err := s.st.Note(guid)
	if err != nil {
		return err
	}
	if n.Encrypt != 0 || !n.Ready {
		return errors.New("这条笔记无法导出")
	}
	title := strings.TrimSpace(n.Title)
	if format == "txt" {
		text := n.Plain
		if title != "" {
			text = title + "\n\n" + text
		}
		return writeFile(file, []byte(strings.ReplaceAll(text, "\n", "\r\n")+"\r\n"), time.UnixMilli(n.UpdateTime))
	}
	rs, err := s.st.NoteResources(n)
	if err != nil {
		return err
	}
	assets := strings.TrimSuffix(filepath.Base(file), filepath.Ext(file)) + ".assets"
	used := map[string]bool{}
	body := notemd.ToMarkdown(n.Content, notemd.Options{Image: func(filename, guid string) string {
		for _, r := range rs {
			if r.Name != filename && (guid == "" || r.GUID != guid) {
				continue
			}
			data, err := s.res.load(ctx, &r, false)
			if err != nil {
				log.Printf("导出：附件 %s 读取失败 (%T)", r.GUID, err)
				return ""
			}
			name := unique(used, safeName(r.Name, r.GUID), "")
			if err := writeFile(filepath.Join(filepath.Dir(file), assets, name), data, time.UnixMilli(r.CreateTime)); err != nil {
				log.Println("导出：写入附件失败:", err)
				return ""
			}
			return pathEscaper.Replace(assets + "/" + name)
		}
		return ""
	}})
	if title != "" {
		body = "# " + title + "\n\n" + body
	}
	return writeFile(file, []byte(body), time.UnixMilli(n.UpdateTime))
}

// ExportName 返回导出单条笔记时建议的文件名（不含扩展名）。
func ExportName(s *Service, guid string) string {
	n, err := s.st.Note(guid)
	if err != nil {
		return "笔记"
	}
	title := strings.TrimSpace(n.Title)
	if title == "" {
		title, _, _ = strings.Cut(strings.TrimSpace(n.Digest), "\n")
	}
	return safeName(title, "笔记")
}
