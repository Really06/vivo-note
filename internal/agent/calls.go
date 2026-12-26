package agent

import (
	"bufio"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"
)

const maxCallLog = 2 << 20

// CallRecord 是一条调用记录。不含正文、搜索词原文。
type CallRecord struct {
	ID       string `json:"id"`
	Time     int64  `json:"time"`
	Client   string `json:"client"`
	Tool     string `json:"tool"`
	Title    string `json:"title"`
	Summary  string `json:"summary"`
	Result   string `json:"result"` // ok denied timeout error unknown
	Message  string `json:"message"`
	Undoable bool   `json:"undoable"`
	Undone   bool   `json:"undone"`
}

// callLine 是文件中的一行：start 在执行前写入，end 在结束后写入，undo 表示已撤销。
type callLine struct {
	Op      string `json:"op"`
	ID      string `json:"id"`
	Time    int64  `json:"time,omitempty"`
	Client  string `json:"client,omitempty"`
	Tool    string `json:"tool,omitempty"`
	Title   string `json:"title,omitempty"`
	Summary string `json:"summary,omitempty"`
	Result  string `json:"result,omitempty"`
	Message string `json:"message,omitempty"`
}

// callLog 是 mcp-calls.jsonl 及轮换出的 mcp-calls.old.jsonl，内存中保有同样的内容。
type callLog struct {
	path, old string
	limit     int64

	mu   sync.Mutex
	list []*CallRecord // 旧的在前；Result 为空表示进行中
}

func openCallLog(dir string) *callLog {
	l := &callLog{path: filepath.Join(dir, "mcp-calls.jsonl"), old: filepath.Join(dir, "mcp-calls.old.jsonl"), limit: maxCallLog}
	l.load()
	for _, r := range slices.Clone(l.list) { // 上次没来得及写结果
		if r.Result == "" {
			l.finish(&CallRecord{ID: r.ID, Result: "unknown", Message: "程序在执行期间退出，结果未知"})
		}
	}
	return l
}

// load 从两个文件重建内存列表。
func (l *callLog) load() {
	l.list = nil
	byID := map[string]*CallRecord{}
	for _, p := range []string{l.old, l.path} {
		f, err := os.Open(p)
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(f)
		sc.Buffer(nil, 1<<20)
		for sc.Scan() {
			var v callLine
			if json.Unmarshal(sc.Bytes(), &v) != nil { // 断电时可能留下半行
				continue
			}
			r := byID[v.ID]
			switch {
			case v.Op == "start" && r == nil:
				r = &CallRecord{ID: v.ID, Time: v.Time, Client: v.Client, Tool: v.Tool}
				byID[v.ID] = r
				l.list = append(l.list, r)
			case v.Op == "end" && r != nil:
				r.Title, r.Summary, r.Result, r.Message = v.Title, v.Summary, v.Result, v.Message
			case v.Op == "undo" && r != nil:
				r.Undone = true
			}
		}
		f.Close()
	}
}

func (l *callLog) append(lines ...callLine) {
	if fi, err := os.Stat(l.path); err == nil && fi.Size() >= l.limit {
		if err := os.Rename(l.path, l.old); err != nil {
			log.Println("轮换 MCP 调用记录失败:", err)
		} else {
			l.load()
		}
	}
	var data []byte
	for _, v := range lines {
		b, _ := json.Marshal(v)
		data = append(append(data, b...), '\n')
	}
	f, err := os.OpenFile(l.path, os.O_CREATE|os.O_APPEND|os.O_RDWR, 0o600)
	if err == nil {
		if fi, e := f.Stat(); e == nil && fi.Size() > 0 { // 上次断电留下的半行，另起一行
			last := make([]byte, 1)
			if _, e := f.ReadAt(last, fi.Size()-1); e == nil && last[0] != '\n' {
				data = append([]byte{'\n'}, data...)
			}
		}
		_, err = f.Write(data)
		if e := f.Close(); err == nil {
			err = e
		}
	}
	if err != nil {
		log.Println("写入 MCP 调用记录失败:", err)
	}
}

func (l *callLog) find(id string) *CallRecord {
	for i := len(l.list) - 1; i >= 0; i-- {
		if l.list[i].ID == id {
			return l.list[i]
		}
	}
	return nil
}

func (l *callLog) start(id, client, tool string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	r := &CallRecord{ID: id, Time: time.Now().UnixMilli(), Client: client, Tool: tool}
	l.append(callLine{Op: "start", ID: id, Time: r.Time, Client: client, Tool: tool})
	l.list = append(l.list, r)
}

// finish 写入结果，只采用 v 的 ID、Title、Summary、Result、Message。
func (l *callLog) finish(v *CallRecord) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.append(callLine{Op: "end", ID: v.ID, Title: v.Title, Summary: v.Summary, Result: v.Result, Message: v.Message})
	if r := l.find(v.ID); r != nil {
		r.Title, r.Summary, r.Result, r.Message = v.Title, v.Summary, v.Result, v.Message
	}
}

func (l *callLog) undone(id string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.append(callLine{Op: "undo", ID: id})
	if r := l.find(id); r != nil {
		r.Undone = true
	}
}

// page 返回已结束的调用，新的在前。
func (l *callLog) page(offset, limit int) (items []CallRecord, total int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	items = []CallRecord{}
	for i := len(l.list) - 1; i >= 0; i-- {
		if l.list[i].Result == "" {
			continue
		}
		if total >= offset && len(items) < limit {
			items = append(items, *l.list[i])
		}
		total++
	}
	return
}

// clear 清空记录，进行中的保留。
func (l *callLog) clear() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, p := range []string{l.path, l.old} {
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	l.list = slices.DeleteFunc(l.list, func(r *CallRecord) bool { return r.Result != "" })
	var lines []callLine
	for _, r := range l.list {
		lines = append(lines, callLine{Op: "start", ID: r.ID, Time: r.Time, Client: r.Client, Tool: r.Tool})
	}
	if len(lines) > 0 {
		l.append(lines...)
	}
	return nil
}
