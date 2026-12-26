package agent

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"

	"vivonote/internal/bridge"
	"vivonote/internal/store"
)

// 权限等级。
const (
	levelRead  = "read"
	levelBasic = "basic"
	levelFull  = "full"
)

// 开放范围。
const (
	scopeAll    = "all"
	scopeOnly   = "only"
	scopeExcept = "except"
)

// Config 存于 mcp.json。
type Config struct {
	Enabled   bool     `json:"enabled"`
	Level     string   `json:"level"`
	Scope     string   `json:"scope"`
	Notebooks []string `json:"notebooks"` // 笔记本 guid，"0" = 未分类
}

func defaultConfig() Config { return Config{Level: levelRead, Scope: scopeAll, Notebooks: []string{}} }

func (c *Config) validate() error {
	if !slices.Contains([]string{levelRead, levelBasic, levelFull}, c.Level) {
		return errors.New("未知的权限等级")
	}
	if !slices.Contains([]string{scopeAll, scopeOnly, scopeExcept}, c.Scope) {
		return errors.New("未知的开放范围")
	}
	books := []string{}
	for _, b := range c.Notebooks {
		if b != "" && !slices.Contains(books, b) {
			books = append(books, b)
		}
	}
	c.Notebooks = books
	return nil
}

func (c *Config) filter() *store.BookFilter {
	if c.Scope == scopeAll {
		return nil
	}
	return &store.BookFilter{Except: c.Scope == scopeExcept, Books: c.Notebooks}
}

func configPath(dir string) string { return filepath.Join(dir, "mcp.json") }

// loadConfig 在文件不存在时返回默认值；损坏时返回默认值（关闭 + 只读）和错误。
func loadConfig(dir string) (Config, error) {
	b, err := os.ReadFile(configPath(dir))
	if errors.Is(err, os.ErrNotExist) {
		return defaultConfig(), nil
	}
	var c Config
	if err == nil {
		err = json.Unmarshal(b, &c)
	}
	if err == nil {
		err = c.validate()
	}
	if err != nil {
		return defaultConfig(), err
	}
	return c, nil
}

func saveConfig(dir string, c Config) error {
	b, _ := json.MarshalIndent(c, "", "  ")
	return writeAtomic(configPath(dir), b)
}

func writeAtomic(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		os.Remove(f.Name())
	}
	return err
}

// Enabled 读取磁盘上的总开关，供 mcp 子进程在连不上主程序时判断原因。
func Enabled(dataDir string) bool {
	c, _ := loadConfig(dataDir)
	return c.Enabled
}

// ErrDisabled 返回“总开关已关闭”的错误。
func ErrDisabled() *bridge.Error {
	return fail(bridge.CodeDisabled, "原子笔记的 MCP 功能已关闭，未执行。请让用户在原子笔记的「设置 → MCP」中打开。")
}

func (a *Agent) setConfig(c Config) (Status, error) {
	if err := c.validate(); err != nil {
		return a.status(), err
	}
	a.saving.Lock()
	defer a.saving.Unlock()
	err := saveConfig(a.opt.DataDir, c)
	if err != nil {
		err = errors.New("设置无法写入磁盘，请检查磁盘空间或文件权限")
		if c.Enabled {
			return a.status(), err
		}
		// 关闭总开关必须立即生效，哪怕没能存盘。
	}
	a.mu.Lock()
	reset := !c.Enabled || c.Level != a.cfg.Level
	a.cfg, a.problem = c, ""
	a.mu.Unlock()
	if reset {
		a.resetGrants()
	}
	a.applyServer()
	a.emitStatus()
	return a.status(), err
}
