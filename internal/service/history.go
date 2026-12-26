package service

import (
	"context"
	"errors"
	"log"
	"slices"
	"strings"
	"time"

	"vivonote/internal/vivo"
)

type (
	HistoryItem struct {
		GUID   string `json:"guid"`
		Time   int64  `json:"time"`
		Source string `json:"source"`
	}
	HistoryDetail struct {
		Title   string `json:"title"`
		Content string `json:"content"`
	}
)

var errHistory = errors.New("暂时无法读取历史版本，请确认已登录并联网")

func (s *Service) historian(guid string) (vivo.Historian, error) {
	n, err := s.st.Note(guid)
	if err != nil {
		return nil, err
	}
	if n.IsNew() {
		return nil, errors.New("笔记还没有上传，没有历史版本")
	}
	h, ok := s.eng.Client().(vivo.Historian)
	if !ok {
		return nil, errHistory
	}
	return h, nil
}

// ListHistory 返回云端保存的历史版本，新的在前。
func (s *Service) ListHistory(guid string) ([]HistoryItem, error) {
	h, err := s.historian(guid)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	list, err := h.History(ctx, guid)
	if err != nil {
		log.Println("读取历史版本列表失败:", err)
		return nil, errHistory
	}
	slices.SortStableFunc(list, func(a, b vivo.Version) int { return int(b.VersionTime/1000 - a.VersionTime/1000) })
	out := make([]HistoryItem, 0, len(list))
	for _, v := range list {
		out = append(out, HistoryItem{v.GUID, v.VersionTime, strings.TrimSpace(v.DeviceInfo)})
	}
	return out, nil
}

// GetHistory 返回某个历史版本。versionGUID 必须属于该笔记。
func (s *Service) GetHistory(guid, versionGUID string) (*HistoryDetail, error) {
	h, err := s.historian(guid)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	v, err := h.HistoryDetail(ctx, versionGUID)
	if err != nil {
		log.Println("读取历史版本失败:", err)
		return nil, errHistory
	}
	return &HistoryDetail{v.Title, v.Content}, nil
}
