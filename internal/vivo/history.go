package vivo

import (
	"context"
	"encoding/json"
	"fmt"
)

// Version 是笔记的一个历史版本。列表里不含正文。
type Version struct {
	GUID        string `json:"guid"`
	Title       string `json:"title"`
	Content     string `json:"content"`
	DeviceInfo  string `json:"deviceInfo"`
	VersionTime int64  `json:"versionTime"`
}

// Historian 是可选能力，不属于同步引擎依赖的 API。
type Historian interface {
	History(ctx context.Context, noteGUID string) ([]Version, error)
	HistoryDetail(ctx context.Context, versionGUID string) (*Version, error)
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
