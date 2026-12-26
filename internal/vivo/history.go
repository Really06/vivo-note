package vivo

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"fmt"
)

// Version 是笔记的一个历史版本。列表里不含正文。
type Version struct {
	GUID        string `json:"guid"`
	Title       string `json:"title"`
	Content     string `json:"content"`
	ContentMD5  string `json:"contentMd5"`
	DeviceInfo  string `json:"deviceInfo"`
	VersionTime int64  `json:"versionTime"`

	// 只用于上报
	Digest    string     `json:"-"`
	Resources []Resource `json:"-"` // 正文引用的附件
}

// Sum 是官方用来判断两个版本是否相同的 contentMd5。
func (v *Version) Sum() string {
	s := md5.Sum([]byte(v.Title + v.Content))
	return hex.EncodeToString(s[:])
}

// Historian 是可选能力，不属于同步引擎依赖的 API。
type Historian interface {
	History(ctx context.Context, noteGUID string) ([]Version, error)
	HistoryDetail(ctx context.Context, versionGUID string) (*Version, error)
	// ReportVersion 新增一个历史版本，不改动笔记，也不产生新的同步序号。每条笔记云端只留时间最新的 10 个。
	// GUID 已存在时返回 Code=CodeDuplicateVersion。
	ReportVersion(ctx context.Context, lastUpdateCount int64, noteGUID string, v Version) error
}

var _ Historian = (*Client)(nil)

// History 返回笔记的历史版本，新的在前。
func (c *Client) History(ctx context.Context, noteGUID string) ([]Version, error) {
	const path = "/history/note/list/v2"
	data, err := c.api(ctx, path, map[string]any{"noteGuid": noteGUID})
	if err != nil {
		return nil, err
	}
	var r struct {
		List []json.RawMessage `json:"historyRecordList"`
	}
	if json.Unmarshal(data, &r) != nil {
		return nil, fmt.Errorf("%s: %w", path, errFormat)
	}
	list, err := decodeList[Version](r.List)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, errFormat)
	}
	return list, nil
}

// HistoryDetail 返回某个版本的完整内容。
func (c *Client) HistoryDetail(ctx context.Context, versionGUID string) (*Version, error) {
	const path = "/history/note/detail/v2"
	data, err := c.api(ctx, path, map[string]any{"guid": versionGUID})
	if err != nil {
		return nil, err
	}
	var v Version
	if err := decodeObj(data, &v); err != nil || v.GUID == "" {
		return nil, fmt.Errorf("%s: %w", path, errFormat)
	}
	return &v, nil
}

// deviceInfo 是显示在历史版本列表里的来源。
const deviceInfo = "桌面版"

// ReportVersion 见 Historian。
func (c *Client) ReportVersion(ctx context.Context, lastUpdateCount int64, noteGUID string, v Version) error {
	guids, records := []string{}, []map[string]any{}
	for _, r := range v.Resources {
		guids = append(guids, r.GUID)
		if r.Category == 5 { // 录音需带完整信息，与官方一致
			records = append(records, map[string]any{
				"guid": fmt.Sprintf("%x", md5.Sum([]byte(v.GUID+r.GUID))), "resourceGuid": r.GUID, "noteGuid": noteGUID, "name": r.Name, "mime": r.Mime,
				"resourceKey": r.ResourceKey, "domainAddr": r.DomainAddr, "resourceSize": r.ResourceSize, "resType": r.ResType,
				"category": r.Category, "sort": r.Sort, "createTime": r.CreateTime, "updateTime": r.UpdateTime,
				"deleted": DeletedNormal, "syncProtocolVersion": 0,
			})
		}
	}
	_, err := c.api(ctx, "/history/note/report/v2", map[string]any{
		"lastUpdateCount": lastUpdateCount, "deviceInfo": deviceInfo, "noteGuid": noteGUID,
		"createList": []map[string]any{{
			"guid": v.GUID, "noteGuid": noteGUID, "deleted": DeletedNormal, "auid": "", "title": v.Title, "content": v.Content,
			"contentDigest": v.Digest, "contentMd5": v.Sum(), "versionTime": v.VersionTime,
			"resourceGuids": guids, "resources": records, "restoreTime": 0,
		}},
	})
	return err
}
