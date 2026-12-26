package vivo

// 附件上传与下载（vivo 云服务），见 docs/API.md 第 7 节。

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/draw"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"path"
	"strings"
	"time"
)

// ErrLargeFile：文件超过普通上传上限，需要分片上传（本程序未实现）。
var ErrLargeFile = errors.New("不支持的大文件：需要分片上传")

const (
	metaPath  = "/api/suite/web/meta/"
	stsMargin = time.Minute
	// 服务端返回该 code 表示需调用 confirmUpload 确认。
	codeNeedConfirm = 25999

	thumbMaxSide = 540      // 与网页端缩略图一致
	thumbMaxArea = 50 << 20 // 超过该像素数不解码，避免占用过多内存
)

// storageURL 校验服务端给出的存储地址：只允许 https 的 *.vivo.com.cn，避免把凭证发到别处。
func storageURL(addr string) (string, error) {
	u, err := url.Parse(addr)
	if err != nil || !allowedHost(u) || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("附件存储地址不受信任")
	}
	return strings.TrimRight(u.String(), "/"), nil
}

func allowedHost(u *url.URL) bool {
	return u.Scheme == "https" && u.User == nil && strings.HasSuffix(strings.ToLower(u.Hostname()), ".vivo.com.cn")
}

func safeRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 5 || !allowedHost(req.URL) {
		return http.ErrUseLastResponse
	}
	return nil
}

// stsToken 返回缓存的或新取的存储令牌。stsRemaining 单位是毫秒。
func (c *Client) stsToken(ctx context.Context) (string, error) {
	c.stsMu.Lock()
	defer c.stsMu.Unlock()
	// Round(0) 去掉单调时钟，电脑睡眠后也能正确判断过期。
	now := time.Now().Round(0)
	if c.sts != "" && now.Before(c.stsExpire) {
		return c.sts, nil
	}
	p := metaPath + "getStsToken.do"
	data, err := c.call(ctx, c.CloudURL, p, map[string]any{"tokenType": 1})
	if err != nil {
		return "", err
	}
	var r struct {
		Token     string `json:"stsToken"`
		Remaining int64  `json:"stsRemaining"`
	}
	if err := decodeObj(data, &r); err != nil || r.Token == "" {
		return "", fmt.Errorf("%s: %w", p, errFormat)
	}
	c.sts, c.stsExpire = r.Token, now.Add(time.Duration(r.Remaining)*time.Millisecond-stsMargin)
	return c.sts, nil
}

// dropSTS 丢弃失效的缓存；已被别的 goroutine 换新时保留新值。
func (c *Client) dropSTS(old string) {
	c.stsMu.Lock()
	defer c.stsMu.Unlock()
	if c.sts == old {
		c.sts = ""
	}
}

var imageExt = map[string]string{"image/png": "png", "image/jpeg": "jpg", "image/gif": "gif", "image/webp": "webp", "image/bmp": "bmp"}

// UploadImage 上传图片：preUpload → getStsToken → 缩略图（可选）与原图。
func (c *Client) UploadImage(ctx context.Context, up Upload) (*Resource, error) {
	if len(up.Data) == 0 {
		return nil, errors.New("图片为空")
	}
	mimeType := up.MimeType
	if mimeType == "" {
		mimeType = http.DetectContentType(up.Data)
	}
	ext := imageExt[mimeType]
	if ext == "" {
		ext = strings.ToLower(strings.TrimPrefix(path.Ext(up.Name), "."))
	}
	if ext == "" {
		_, ext, _ = strings.Cut(mimeType, "/")
	}
	name := up.Name
	if name == "" {
		name = "image." + ext
	}
	width, height := up.Width, up.Height
	if width <= 0 || height <= 0 {
		if cfg, _, err := image.DecodeConfig(bytes.NewReader(up.Data)); err == nil {
			width, height = cfg.Width, cfg.Height
		}
	}

	p := metaPath + "preUpload.do"
	data, err := c.call(ctx, c.CloudURL, p, map[string]any{
		"name": name, "fileSize": len(up.Data), "checkSum": md5Hex(up.Data), "clientCreateTime": time.Now().UnixMilli(),
		"width": width, "height": height, "metaType": 1, "mimeType": mimeType, "duration": 0, "rotate": 0,
		"source": "SKETCH", "category": "NOTES", "requestFrom": "SKETCH_NOTES", "relateFlag": 1, "checkSumVersion": "2",
	})
	if err != nil {
		return nil, err
	}
	var pre struct {
		MetaID     string `json:"metaId"`
		UploadURL  string `json:"uploadUrl"`
		NeedUpload bool   `json:"needUpload"`
		NeedAsPart bool   `json:"needAsPart"`
		Thumbnail  *struct {
			ShouldCreate bool `json:"shouldCreate"`
		} `json:"thumbnail"`
	}
	if json.Unmarshal(data, &pre) != nil || pre.MetaID == "" {
		return nil, fmt.Errorf("%s: %w", p, errFormat)
	}
	if pre.NeedUpload && pre.NeedAsPart {
		return nil, ErrLargeFile
	}
	domain, err := storageURL(pre.UploadURL)
	if err != nil {
		return nil, err
	}

	if pre.Thumbnail != nil && pre.Thumbnail.ShouldCreate {
		thumb, thumbName, thumbType := up.Data, name, mimeType
		if small := makeThumb(up.Data); small != nil {
			thumb, thumbName, thumbType = small, "IMG_Thumb.png", "image/png"
		}
		// 缩略图是可选步骤（网页端同样忽略其失败），只在调用方取消时中止。
		_ = c.putFile(ctx, domain, "thumbUpload.do", 3, pre.MetaID, thumbName, thumbType, thumb)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
	if pre.NeedUpload { // false 表示秒传
		if err := c.putFile(ctx, domain, "upload.do", 1, pre.MetaID, name, mimeType, up.Data); err != nil {
			return nil, err
		}
	}
	return &Resource{
		Name: name, Mime: ext, ResourceKey: pre.MetaID, DomainAddr: pre.UploadURL, FileID: pre.MetaID,
		ResourceSize: int64(len(up.Data)), ResType: 1, Category: 3, Deleted: DeletedNormal,
	}, nil
}

func md5Hex(b []byte) string {
	sum := md5.Sum(b)
	return hex.EncodeToString(sum[:])
}

// putFile 以 multipart 上传一个文件。存储服务器只收 x-yun-* 头，不带账号 token。
func (c *Client) putFile(ctx context.Context, domain, action string, confirmMode int, metaID, filename, mimeType string, data []byte) error {
	sts, err := c.stsToken(ctx)
	if err != nil {
		return err
	}
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	escape := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\r", "", "\n", "")
	part, err := w.CreatePart(textproto.MIMEHeader{
		"Content-Disposition": {`form-data; name="file"; filename="` + escape.Replace(filename) + `"`},
		"Content-Type":        {escape.Replace(mimeType)},
	})
	if err != nil {
		return err
	}
	part.Write(data) // 写入内存缓冲区，不会失败
	w.Close()

	name := "/api/file/webdisk/" + action
	reqCtx, cancel := context.WithTimeout(ctx, transferTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, domain+name, &body)
	if err != nil {
		return fmt.Errorf("%s: 接口地址无效", name)
	}
	sum := md5Hex(data)
	req.Header.Set("Content-Type", w.FormDataContentType())
	req.Header.Set("Origin", "https://pc.vivo.com.cn") // 不带 Origin 时返回 200 空响应，文件并未保存 [实测]
	req.Header.Set("x-yun-ststoken", sts)
	req.Header.Set("x-yun-openid", c.openID)
	req.Header.Set("x-yun-metaid", metaID)
	req.Header.Set("x-yun-checksum", sum)
	req.Header.Set("x-yun-checksumVersion", "2")
	res, _, err := c.send(req, name, maxAPIResponse, noRedirect)
	if err == nil {
		_, err = c.result(name, res)
	}
	var ae *APIError
	if errors.As(err, &ae) && ae.Code == codeNeedConfirm {
		_, err = c.call(ctx, c.CloudURL, metaPath+"confirmUpload.do", map[string]any{
			"metaId": metaID, "partIdx": "", "mode": confirmMode, "checkSum": sum, "checkSumVersion": 2,
		})
		return err
	}
	if err != nil {
		c.dropSTS(sts)
	}
	return err
}

// Download 下载附件原图或缩略图，返回内容和 Content-Type。
func (c *Client) Download(ctx context.Context, r Resource, thumb bool) ([]byte, string, error) {
	domain, err := storageURL(r.DomainAddr)
	if err != nil {
		return nil, "", err
	}
	if r.ResourceKey == "" {
		return nil, "", errors.New("附件缺少 resourceKey")
	}
	ctx, cancel := context.WithTimeout(ctx, transferTimeout)
	defer cancel()
	for retried := false; ; retried = true {
		sts, err := c.stsToken(ctx)
		if err != nil {
			return nil, "", err
		}
		key, q := url.PathEscape(r.ResourceKey), url.Values{"stsToken": {sts}}
		addr := domain + "/api/file/webdisk/source/" + key
		if thumb {
			addr = domain + "/api/file/webdisk/thumb/" + key + "/w108h108"
			q.Set("openId", c.openID)
		}
		data, contentType, err := c.fetchFile(ctx, addr+"?"+q.Encode())
		if err == nil {
			return data, contentType, nil
		}
		// 令牌可能提前失效：换一个重试一次。
		var ae *APIError
		var he *httpError
		if stale := errors.As(err, &ae) || (errors.As(err, &he) && he.status == http.StatusForbidden); !stale || retried {
			return nil, "", err
		}
		c.dropSTS(sts)
	}
}

func (c *Client) fetchFile(ctx context.Context, addr string) ([]byte, string, error) {
	const name = "下载附件"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, addr, nil)
	if err != nil {
		return nil, "", errors.New(name + ": 地址无效")
	}
	data, header, err := c.send(req, name, c.maxDownload, safeRedirect)
	if err != nil {
		return nil, "", err
	}
	contentType := header.Get("Content-Type")
	// 存储服务器可能用 200 + JSON 报错。
	if strings.Contains(contentType, "json") && len(data) < 4096 {
		var probe struct {
			Code json.RawMessage `json:"code"`
		}
		if json.Unmarshal(data, &probe) == nil && probe.Code != nil {
			if _, err := c.result(name, data); err != nil {
				return nil, "", err
			}
		}
	}
	return data, contentType, nil
}

// makeThumb 把图片缩小为 PNG。返回 nil 表示应直接用原图：
// 无法解码、本来就小、像素过多，或 JPEG 带旋转标记（标准库不处理 EXIF）。
func makeThumb(data []byte) []byte {
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || max(cfg.Width, cfg.Height) <= thumbMaxSide || int64(cfg.Width)*int64(cfg.Height) > thumbMaxArea {
		return nil
	}
	if format == "jpeg" && jpegRotated(data) {
		return nil
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	b := img.Bounds()
	sw, sh := b.Dx(), b.Dy()
	src := image.NewRGBA(image.Rect(0, 0, sw, sh))
	draw.Draw(src, src.Bounds(), img, b.Min, draw.Src)

	dw, dh := thumbMaxSide, max(1, sh*thumbMaxSide/sw)
	if sh > sw {
		dw, dh = max(1, sw*thumbMaxSide/sh), thumbMaxSide
	}
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	// 区域平均缩小。
	for y := range dh {
		y0, y1 := y*sh/dh, max((y+1)*sh/dh, y*sh/dh+1)
		for x := range dw {
			x0, x1 := x*sw/dw, max((x+1)*sw/dw, x*sw/dw+1)
			var sum [4]int
			for sy := y0; sy < y1; sy++ {
				for i := src.PixOffset(x0, sy); i < src.PixOffset(x1, sy); i++ {
					sum[i&3] += int(src.Pix[i])
				}
			}
			n, o := (x1-x0)*(y1-y0), dst.PixOffset(x, y)
			for k, v := range sum {
				dst.Pix[o+k] = uint8(v / n)
			}
		}
	}
	var out bytes.Buffer
	if png.Encode(&out, dst) != nil {
		return nil
	}
	return out.Bytes()
}

// jpegRotated 判断 EXIF 方向标记是否要求旋转或翻转。
func jpegRotated(d []byte) bool {
	for i := 2; i+4 <= len(d) && d[i] == 0xFF && d[i+1] != 0xDA; {
		n := int(binary.BigEndian.Uint16(d[i+2:]))
		if n < 2 || i+2+n > len(d) {
			break
		}
		if t, ok := bytes.CutPrefix(d[i+4:i+2+n], []byte("Exif\x00\x00")); ok && d[i+1] == 0xE1 && len(t) >= 8 {
			var order binary.ByteOrder = binary.BigEndian
			if t[0] == 'I' {
				order = binary.LittleEndian
			}
			ifd := int(order.Uint32(t[4:]))
			if ifd < 8 || ifd > len(t)-2 {
				return false
			}
			for e, k := ifd+2, int(order.Uint16(t[ifd:])); k > 0 && e+12 <= len(t); e, k = e+12, k-1 {
				if order.Uint16(t[e:]) == 0x0112 {
					return order.Uint16(t[e+8:]) > 1
				}
			}
			return false
		}
		i += 2 + n
	}
	return false
}
