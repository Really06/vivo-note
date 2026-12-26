package vivo

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/binary"
	"hash/crc32"
	"testing"
)

// 固定向量由 research/lib/jvq.mjs 生成：key="0123456789ABCDEF"、iv="FEDCBA9876543210"、
// RSA 密文固定为字节 0..255（公钥属于服务端，无法交叉解密这部分）。
const (
	vectorPlain = `{"code":0,"msg":"成功","data":"<p>中文😀</p>","ok":true}`
	vectorJS    = "ATUAAAAAaz3-7wAgAMsAAUERY29tLmFuZHJvaWQubm90ZXNGRURDQkE5ODc2NTQzMjEwAQAAAQIDBAUGBwgJCgsMDQ4PEBESExQVFhcYGRobHB0eHyAhIiMkJSYnKCkqKywtLi8wMTIzNDU2Nzg5Ojs8PT4_QEFCQ0RFRkdISUpLTE1OT1BRUlNUVVZXWFlaW1xdXl9gYWJjZGVmZ2hpamtsbW5vcHFyc3R1dnd4eXp7fH1-f4CBgoOEhYaHiImKi4yNjo-QkZKTlJWWl5iZmpucnZ6foKGio6SlpqeoqaqrrK2ur7CxsrO0tba3uLm6u7y9vr_AwcLDxMXGx8jJysvMzc7P0NHS09TV1tfY2drb3N3e3-Dh4uPk5ebn6Onq6-zt7u_w8fLz9PX29_j5-vv8_f7_g24R0Ro5kWppa32VjO9S7zsZ1H4fuFi3Js0Sq9lK4tqieUdGbGWmeVsfqmMvlO_wzm2KbR2j746_oLoAOYWXvA"
)

func TestEnvelopeMatchesJS(t *testing.T) {
	s := session{[]byte("0123456789ABCDEF"), []byte("FEDCBA9876543210")}
	wrapped := make([]byte, 256)
	for i := range wrapped {
		wrapped[i] = byte(i)
	}
	got, err := s.envelope(wrapped, []byte(vectorPlain))
	if err != nil || got != vectorJS {
		t.Fatalf("信封与 JS 实现不一致: %v\n%s", err, got)
	}
	plain, err := s.open(vectorJS)
	if err != nil || string(plain) != vectorPlain {
		t.Fatalf("解密 JS 信封: %v %q", err, plain)
	}
}

func TestSealLayout(t *testing.T) {
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	env, s, err := seal(&priv.PublicKey, []byte(`{"a":1}`))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := base64.RawURLEncoding.DecodeString(env)
	headerLen := int(binary.BigEndian.Uint16(b))
	header := b[10:headerLen]
	if headerLen != 10+8+len(jvqToken)+16+2+256 || binary.BigEndian.Uint64(b[2:]) != uint64(crc32.ChecksumIEEE(header)) {
		t.Fatal("头长度或 CRC 错误")
	}
	key, err := rsa.DecryptPKCS1v15(nil, priv, header[len(header)-256:])
	if err != nil || string(key) != string(s.key) {
		t.Fatalf("AES 密钥: %v", err)
	}
	if plain, err := s.open(env + "=="); err != nil || string(plain) != `{"a":1}` {
		t.Fatalf("往返: %v %q", err, plain)
	}
	for _, bad := range []string{"", "!!!", env[:40], env[:len(env)-3]} {
		if _, err := s.open(bad); err == nil {
			t.Errorf("损坏的信封应报错: %d 字节", len(bad))
		}
	}
	// 内置公钥可用。
	if _, _, err := seal(jvqPublicKey, []byte("{}")); err != nil || jvqPublicKey.Size() != 256 {
		t.Fatalf("内置公钥: %v", err)
	}
}

// 线上响应实测使用标准 base64（含 + / =）。
func TestOpenStdBase64(t *testing.T) {
	s := session{[]byte("0123456789ABCDEF"), []byte("FEDCBA9876543210")}
	for n := range 64 {
		plain := bytes.Repeat([]byte{byte(n), 0xff}, n+1)
		env, err := s.envelope(bytes.Repeat([]byte{0xfb}, 256), plain)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := base64.RawURLEncoding.DecodeString(env)
		got, err := s.open(base64.StdEncoding.EncodeToString(raw))
		if err != nil || !bytes.Equal(got, plain) {
			t.Fatalf("长度 %d: %v", n, err)
		}
	}
}
