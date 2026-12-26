// Package setup 决定数据目录，并实现安装程序调用的辅助命令（见 installer/VivoNote.iss）。
package setup

import (
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows/registry"
)

const (
	exeName  = "VivoNote.exe"
	dataName = "data"
	regDir   = "DataDir"
)

var regKey = `Software\VivoNote` // 测试时替换

// DataDir 返回数据目录：安装版是安装目录下的 data；开发构建沿用安装版登记的位置；都没有时用旧位置。
func DataDir() string {
	if d := os.Getenv("VIVONOTE_DATA"); d != "" { // 仅供本机调试
		return d
	}
	if exe, err := os.Executable(); err == nil {
		// 装在公共位置时，本机其他账户看得到这个文件夹但打不开，应使用自己的位置
		if d := filepath.Join(filepath.Dir(exe), dataName); isDir(d) && (strings.EqualFold(d, registered()) || readable(d)) {
			return d
		}
	}
	if d := registered(); d != "" && isDir(filepath.Dir(d)) {
		return d
	}
	return legacyDir()
}

// legacyDir 是没有安装程序时（0.4.0 及以前）的数据目录。
func legacyDir() string { return filepath.Join(os.Getenv("LOCALAPPDATA"), "VivoNote") }

func registered() string {
	k, err := registry.OpenKey(registry.CURRENT_USER, regKey, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer k.Close()
	d, _, _ := k.GetStringValue(regDir)
	return d
}

func register(dir string) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, regKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	return k.SetStringValue(regDir, dir)
}

func isDir(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.IsDir()
}

func readable(dir string) bool {
	_, err := os.ReadDir(dir)
	return err == nil
}

func hasNotes(dir string) bool {
	fi, err := os.Stat(filepath.Join(dir, "notes.db"))
	return err == nil && fi.Mode().IsRegular()
}
