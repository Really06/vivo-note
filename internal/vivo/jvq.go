package vivo

// /v2 接口的 jvq_param / jvq_response 加密信封，移植自 research/lib/jvq.mjs。
//
//	base64url(
//	  u16  2+8+len(header)
//	  u64  crc32(header)
//	  header: u16 协议=32 | u16 magic=203 | u16 keyVersion=1 | u8 encType=65
//	          u8 len | token | iv[16] | u16 rsaLen | RSA_PKCS1v1.5(aesKey)
//	  AES-128-CBC/PKCS7(JSON)
//	)
//
// 响应布局相同，用发起请求的同一组 key/iv 解密。

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/pem"
	"errors"
	"hash/crc32"
	"math/big"
	"strings"
)

const (
	jvqProtocol   = 32
	jvqMagic      = 203
	jvqKeyVersion = 1
	jvqEncType    = 65
	jvqToken      = "com.android.notes"
)

// 服务端公钥（笔记模块专用，不要与待办模块的混用）。
const jvqPublicKeyPEM = `-----BEGIN PUBLIC KEY-----
MIIBIjANBgkqhkiG9w0BAQEFAAOCAQ8AMIIBCgKCAQEAvDIrvLpx++MEO5xeVy6y
UJrYi5zKLdq9MNNvbLGvLgF7YL9VI9gPWPJR2t5vIKVGhL83s/8Mp7/ZQ80TnNzD
haXfAkSOm6nplmar1HFuZryJ5CrY+aW45sLJP764h7i/CEMOj2CpxKgnGAxS8IMu
r90F2ffhkRLrSCJxolrSS2jFYi3B7NfX/DiOsh5refr6UFiO2emogzmuG2eyCal0
P5gmgLZCXLmxeg9SIT+VG2r2wwFHQjittJZFVlDB4505SltBGzNv3aYI4V6JKALv
VryxIgWS7KWAiBwxEOJVbEZgseyT44kCSop9wuDWPqxEjRFENROH5zEpp2x8i0sE
qQIDAQAB
-----END PUBLIC KEY-----`

var jvqPublicKey = func() *rsa.PublicKey {
	block, _ := pem.Decode([]byte(jvqPublicKeyPEM))
	key, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		panic("vivo: 内置公钥无效: " + err.Error())
	}
	return key.(*rsa.PublicKey)
}()

// session 是一次请求的 AES 密钥与 IV，只用于这一对请求/响应，因此并发安全。
type session struct{ key, iv []byte }

// randomASCII 生成 n 个随机 [0-9A-Z] 字符。
func randomASCII(n int) ([]byte, error) {
	const alphabet = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	out := make([]byte, n)
	for i := range out {
		v, err := rand.Int(rand.Reader, big.NewInt(int64(len(alphabet))))
		if err != nil {
			return nil, err
		}
		out[i] = alphabet[v.Int64()]
	}
	return out, nil
}

// seal 加密请求，返回 jvq_param 与解密响应所需的 session。
func seal(pub *rsa.PublicKey, plain []byte) (string, session, error) {
	key, err := randomASCII(16)
	if err != nil {
		return "", session{}, err
	}
	iv, err := randomASCII(16)
	if err != nil {
		return "", session{}, err
	}
	wrapped, err := rsa.EncryptPKCS1v15(rand.Reader, pub, key)
	if err != nil {
		return "", session{}, err
	}
	s := session{key, iv}
	env, err := s.envelope(wrapped, plain)
	return env, s, err
}

// envelope 按固定布局组装信封；wrapped 是 RSA 加密后的 AES 密钥。
func (s session) envelope(wrapped, plain []byte) (string, error) {
	block, err := aes.NewCipher(s.key)
	if err != nil {
		return "", err
	}
	be := binary.BigEndian
	header := be.AppendUint16(nil, jvqProtocol)
	header = be.AppendUint16(header, jvqMagic)
	header = be.AppendUint16(header, jvqKeyVersion)
	header = append(header, jvqEncType, byte(len(jvqToken)))
	header = append(header, jvqToken...)
	header = append(header, s.iv...)
	header = be.AppendUint16(header, uint16(len(wrapped)))
	header = append(header, wrapped...)

	pad := aes.BlockSize - len(plain)%aes.BlockSize
	body := append(bytes.Clone(plain), bytes.Repeat([]byte{byte(pad)}, pad)...)
	cipher.NewCBCEncrypter(block, s.iv).CryptBlocks(body, body)

	out := be.AppendUint16(nil, uint16(2+8+len(header)))
	out = be.AppendUint64(out, uint64(crc32.ChecksumIEEE(header)))
	out = append(out, header...)
	out = append(out, body...)
	return base64.RawURLEncoding.EncodeToString(out), nil
}

var errEnvelope = errors.New("加密信封无法解析")

// open 解密 jvq_response。
func (s session) open(env string) ([]byte, error) {
	// 请求是 base64url，但线上响应实测为标准 base64（含 + / =），两种都接受。
	env = strings.NewReplacer("+", "-", "/", "_").Replace(strings.TrimRight(env, "="))
	b, err := base64.RawURLEncoding.DecodeString(env)
	if err != nil || len(b) < 18 || binary.BigEndian.Uint16(b[12:]) != jvqMagic {
		return nil, errEnvelope
	}
	o := 18 + int(b[17]) + aes.BlockSize // rsaLen 的偏移
	if len(b) < o+2 {
		return nil, errEnvelope
	}
	start := o + 2 + int(binary.BigEndian.Uint16(b[o:]))
	if len(b) <= start || (len(b)-start)%aes.BlockSize != 0 {
		return nil, errEnvelope
	}
	block, err := aes.NewCipher(s.key)
	if err != nil {
		return nil, err
	}
	body := b[start:]
	cipher.NewCBCDecrypter(block, s.iv).CryptBlocks(body, body)
	pad := int(body[len(body)-1])
	if pad < 1 || pad > aes.BlockSize || !bytes.Equal(body[len(body)-pad:], bytes.Repeat([]byte{byte(pad)}, pad)) {
		return nil, errEnvelope
	}
	return body[:len(body)-pad], nil
}
