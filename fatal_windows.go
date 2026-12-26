package main

import (
	"log"
	"os"

	"golang.org/x/sys/windows"
)

// fatal 在界面启动前出错时用系统对话框说明原因再退出。
func fatal(what string, err error) {
	log.Println(what+":", err)
	text, _ := windows.UTF16PtrFromString(what + "：\n" + err.Error())
	title, _ := windows.UTF16PtrFromString("原子笔记")
	_, _ = windows.MessageBox(0, text, title, windows.MB_ICONERROR)
	os.Exit(1)
}
