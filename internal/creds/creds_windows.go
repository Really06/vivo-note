// Package creds 用 Windows DPAPI（当前用户）加密保存登录凭证。
package creds

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

type Creds struct {
	Token  string `json:"token"`
	OpenID string `json:"openId"`
	// LoggedAt 是取得这个 token 的时间（毫秒），用来推算到期。
	LoggedAt int64 `json:"loggedAt,omitempty"`
}

var entropy = []byte("vivonote-v1")

func blob(b []byte) *windows.DataBlob {
	return &windows.DataBlob{Size: uint32(len(b)), Data: &b[0]}
}

func take(out *windows.DataBlob) []byte {
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	return append([]byte(nil), unsafe.Slice(out.Data, out.Size)...)
}

func Save(path string, c Creds) error {
	if c.Token == "" || c.OpenID == "" {
		return errors.New("凭证为空")
	}
	plain, err := json.Marshal(c)
	if err != nil {
		return err
	}
	var out windows.DataBlob
	if err := windows.CryptProtectData(blob(plain), nil, blob(entropy), 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, take(&out), 0o600)
}

// Load 在没有保存过凭证时返回 os.ErrNotExist。
func Load(path string) (c Creds, err error) {
	enc, err := os.ReadFile(path)
	if err != nil {
		return c, err
	}
	if len(enc) == 0 {
		return c, os.ErrNotExist
	}
	var out windows.DataBlob
	if err = windows.CryptUnprotectData(blob(enc), nil, blob(entropy), 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out); err != nil {
		return c, err
	}
	return c, json.Unmarshal(take(&out), &c)
}
