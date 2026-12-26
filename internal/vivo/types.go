// Package vivo 是 vivo 原子笔记网页接口的客户端。接口说明见 docs/API.md。
package vivo

import (
	"context"
	"encoding/json"
	"fmt"
)

// Deleted 取值（与直觉相反）。
const (
	DeletedExpunged = -1 // 永久删除
	DeletedTrash    = 0  // 回收站
	DeletedNormal   = 1  // 正常
)

const (
	CodeUnauthorized = 401   // 重新登录
	CodeConflict     = 50000 // lastUpdateCount 过期
	CodeDuplicate    = 50300 // 唯一键冲突

	CodeDuplicateVersion = 50303 // 这个历史版本已经上报过
)

// APIError 是服务端返回的业务错误（code != 0）。
type APIError struct {
	Path string
	Code int
	Msg  string
}

func (e *APIError) Error() string { return fmt.Sprintf("%s: [%d] %s", e.Path, e.Code, e.Msg) }

// Note 只列出程序会用到的字段。服务端很多字段可能为 null，解码时按零值处理。
type Note struct {
	GUID              string  `json:"guid"`
	USN               int64   `json:"updateSequenceNum"`
	Title             string  `json:"title"`
	ContentDigest     string  `json:"contentDigest"`
	NoteBookGUID      string  `json:"noteBookGuid"` // "0" = 未分类
	CreateTime        int64   `json:"createTime"`
	UpdateTime        int64   `json:"updateTime"`
	ContentUpdateTime int64   `json:"contentUpdateTime"`
	AttrUpdateTime    int64   `json:"attrUpdateTime"`
	Type              int     `json:"type"` // 1 普通，100 手写，其它未知
	EncryptType       int     `json:"encryptType"`
	StickTop          int     `json:"stickTop"`
	StickTopTime      int64   `json:"stickTopTime"`
	BgColor           FlexStr `json:"bgColor"`
	PaperTexture      FlexStr `json:"paperTexture"`
	Deleted           int     `json:"deleted"`
}

// FlexStr 接受 JSON 字符串、数字或 null。
type FlexStr string

func (f *FlexStr) UnmarshalJSON(b []byte) error {
	if string(b) == "null" {
		*f = ""
		return nil
	}
	if len(b) > 0 && b[0] == '"' {
		var s string
		err := json.Unmarshal(b, &s)
		*f = FlexStr(s)
		return err
	}
	*f = FlexStr(b)
	return nil
}

type NoteBook struct {
	GUID       string  `json:"guid"`
	USN        int64   `json:"updateSequenceNum"`
	Name       string  `json:"name"`    // 可能带路径/编码，显示用 NameNew
	NameNew    string  `json:"nameNew"` // 显示名
	IconColor  string  `json:"iconColor"`
	ParentGUID string  `json:"parentGuid"` // "-1" = 顶层
	Sort       float64 `json:"sort"`       // 可能是小数，如 16.5
	CreateTime int64   `json:"createTime"`
	UpdateTime int64   `json:"updateTime"`
	Deleted    int     `json:"deleted"`
}

// TopParent 是顶层笔记本的 ParentGUID。
const TopParent = "-1"

// Resource 是笔记附件。Category：3 图片 4 涂鸦 5 录音 6 音频 7 视频 8 文档 9 表格。
type Resource struct {
	GUID         string `json:"guid"`
	USN          int64  `json:"updateSequenceNum,omitempty"`
	NoteGUID     string `json:"noteGuid"`
	Name         string `json:"name"`
	Mime         string `json:"mime"`
	ResourceKey  string `json:"resourceKey"`
	DomainAddr   string `json:"domainAddr"`
	ResourceSize int64  `json:"resourceSize"`
	ResType      int    `json:"resType"`
	Category     int    `json:"category"`
	Sort         int    `json:"sort"`
	FileID       string `json:"fileID,omitempty"`
	ClientType   string `json:"clientType,omitempty"` // 只有新建表格时提交 "table"
	CreateTime   int64  `json:"createTime"`
	UpdateTime   int64  `json:"updateTime"`
	Deleted      int    `json:"deleted"`
}

// SyncChunk 是 /sync/getSyncChunk/v2 的一页。chunk 里的笔记不含正文，正文用 GetContent 取。
type SyncChunk struct {
	NoteBooks    []NoteBook `json:"noteBooks"`
	Notes        []Note     `json:"notes"`
	Resources    []Resource `json:"resources"`
	UpdateCount  int64      `json:"updateCount"`
	ChunkHighUSN int64      `json:"chunkHighUsn"`
	// Delete = 永久删除的 guid，Remove = 移入回收站的 guid。元素可能是字符串或带 guid 的对象，由客户端统一为字符串。
	DeletedGUIDs GuidSet `json:"-"`
	RemovedGUIDs GuidSet `json:"-"`
}

type GuidSet struct{ NoteBooks, Notes, Resources []string }

// NotePatch 是新建/更新笔记的字段。更新时只放 guid 和要改的字段，未放的字段服务端保留原值。
type NotePatch map[string]any

// ChangeSet 对应一次 combineSync。本程序刻意不支持永久删除。
type ChangeSet struct {
	CreateNotes     []NotePatch
	UpdateNotes     []NotePatch
	CreateResources []Resource
	TrashNotes      []string // 移入回收站
}

// PushResult 是写入后的新序号。
type PushResult struct {
	UpdateCount int64
	USN         map[string]int64 // guid -> 新 updateSequenceNum
}

type Upload struct {
	Name, MimeType string
	Width, Height  int
	Data           []byte
}

// MaxUSN 是 RecentlyDeleted 首页的 beforeUSN（JS 的 MAX_SAFE_INTEGER）。
const MaxUSN = 1<<53 - 1

// API 是同步引擎依赖的接口；*Client 实现它，测试用假实现。
// 所有写方法都必须传入调用方的同步基线 lastUpdateCount，过期时返回 Code=CodeConflict 的 *APIError。
type API interface {
	UpdateCount(ctx context.Context) (int64, error)
	SyncChunk(ctx context.Context, afterUSN int64, maxEntries int) (*SyncChunk, error)
	GetContent(ctx context.Context, noteGUID string) (string, error)
	Push(ctx context.Context, lastUpdateCount int64, cs ChangeSet) (*PushResult, error)
	MoveNotes(ctx context.Context, lastUpdateCount int64, noteBookGUID string, guids []string) error
	RestoreNotes(ctx context.Context, lastUpdateCount int64, guids []string) error
	// RecentlyDeleted 返回回收站中序号小于 beforeUSN 的一页笔记（不含正文），没有更多时为空。首页传 MaxUSN。
	RecentlyDeleted(ctx context.Context, beforeUSN int64, maxEntries int) ([]Note, error)
	// NoteBooks 返回全部笔记本。
	NoteBooks(ctx context.Context) ([]NoteBook, error)
	CreateNoteBook(ctx context.Context, lastUpdateCount int64, b NoteBook) error
	// RenameNoteBooks 提交各笔记本的 Name、NameNew、UpdateTime，其它字段不变。
	RenameNoteBooks(ctx context.Context, lastUpdateCount int64, books []NoteBook) error
	// DeleteNoteBooks 删除笔记本，其中的笔记移到 moveTo（"0" = 未分类）。guids 须包含全部子孙。
	DeleteNoteBooks(ctx context.Context, lastUpdateCount int64, guids []string, moveTo string) error
	// UploadImage 上传图片文件，返回已填好 ResourceKey/DomainAddr/FileID/Size/Mime/ResType/Category 的资源；GUID、NoteGUID、时间由调用方填。
	UploadImage(ctx context.Context, up Upload) (*Resource, error)
	// Download 下载附件。thumb 为真时取缩略图。返回内容和 Content-Type。
	Download(ctx context.Context, r Resource, thumb bool) ([]byte, string, error)
}
