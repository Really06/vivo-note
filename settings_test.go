package main

import (
	"bytes"
	"encoding/binary"
	"os"
	"strings"
	"testing"
	"unicode/utf16"
)

// 发新版要同时改 settings.go、winres.json 并重新生成 syso，漏改会让安装包和关于页的版本不一致。
func TestVersionInSync(t *testing.T) {
	j, err := os.ReadFile("winres/winres.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{`"FileVersion": "` + version + `"`, `"ProductVersion": "` + version + `"`,
		`"file_version": "` + version + `.0"`, `"product_version": "` + version + `.0"`, `"version": "` + version + `.0"`} {
		if !strings.Contains(string(j), s) {
			t.Errorf("winres/winres.json 缺少 %s", s)
		}
	}
	syso, err := os.ReadFile("rsrc_windows_amd64.syso")
	if err != nil {
		t.Fatal(err)
	}
	var want []byte
	for _, c := range utf16.Encode([]rune("ProductVersion\x00")) {
		want = binary.LittleEndian.AppendUint16(want, c)
	}
	i := bytes.Index(syso, want)
	if i < 0 {
		t.Fatal("syso 里没有版本信息")
	}
	rest := bytes.TrimLeft(syso[i+len(want):], "\x00")
	var got []uint16
	for ; len(rest) >= 2 && binary.LittleEndian.Uint16(rest) != 0; rest = rest[2:] {
		got = append(got, binary.LittleEndian.Uint16(rest))
	}
	if g := string(utf16.Decode(got)); g != version {
		t.Errorf("syso 的版本是 %q，应为 %q，请重新生成", g, version)
	}
}
