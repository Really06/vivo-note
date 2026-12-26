// devexport 供本机开发测试：把已保存的凭证以环境变量形式传给子进程，不打印、不落盘。
// 用法：go run ./cmd/devexport node research/tools/xxx.mjs
package main

import (
	"log"
	"os"
	"os/exec"
	"path/filepath"

	"vivonote/internal/creds"
	"vivonote/internal/setup"
)

func main() {
	c, err := creds.Load(filepath.Join(setup.DataDir(), "cred.bin"))
	if err != nil {
		log.Fatal(err)
	}
	cmd := exec.Command(os.Args[1], os.Args[2:]...)
	cmd.Env = append(os.Environ(), "VIVO_TOKEN="+c.Token, "VIVO_OPENID="+c.OpenID, "VIVONOTE_DATA="+setup.DataDir())
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		log.Fatal(err)
	}
}
