package syncer

import (
	"bytes"
	"image"
	_ "image/gif" // 注册解码器，用于读取尺寸
	_ "image/jpeg"
	_ "image/png"
	"net/http"
)

// imageSize 读取图片尺寸，不支持的格式返回 0。
func imageSize(data []byte) (w, h int) {
	c, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return 0, 0
	}
	return c.Width, c.Height
}

func mimeType(data []byte) string { return http.DetectContentType(data) }
