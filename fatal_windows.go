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

// confirmBox 弹出「是 / 否」对话框，默认选否。
func confirmBox(message string) bool {
	text, _ := windows.UTF16PtrFromString(message)
	title, _ := windows.UTF16PtrFromString("原子笔记")
	const idYes = 6
	id, _ := windows.MessageBox(0, text, title, windows.MB_YESNO|windows.MB_ICONWARNING|windows.MB_DEFBUTTON2|windows.MB_SETFOREGROUND)
	return id == idYes
}
