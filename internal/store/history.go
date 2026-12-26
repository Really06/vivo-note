package store

import (
	"database/sql"
	"errors"
	"time"

	"vivonote/internal/vivo"
)

// 云端每条笔记只留最新 10 个历史版本，所以把一段时间内的编辑合并成一版，避免挤掉手机留下的版本。
const (
	HistoryIdle = 10 * time.Minute // 停止编辑多久后上报（与官方网页端相同）
	HistoryMax  = 30 * time.Minute // 连续编辑时最多多久上报一次
	historyTry  = 5                // 被服务端拒绝几次后放弃
)

// history 是已推送、但还没上报历史版本的内容，每条笔记最多一行。before_* 是这段编辑开始前的内容，before_id 为空表示没有。
// id 在上报前就定下：没收到结果而重报时，服务端据此识别重复。
const schemaHistory = `
CREATE TABLE history (
	guid TEXT PRIMARY KEY,
	id TEXT NOT NULL, title TEXT NOT NULL, content TEXT NOT NULL, time INTEGER NOT NULL,
	before_id TEXT NOT NULL, before_title TEXT NOT NULL, before_content TEXT NOT NULL, before_time INTEGER NOT NULL,
	since INTEGER NOT NULL, pushed INTEGER NOT NULL, -- 这段编辑第一次和最近一次推送的时间
	tries INTEGER NOT NULL
);
`

// HistoryTask 是一条笔记待上报的历史版本。
type HistoryTask struct {
	NoteGUID    string
	Before, Now *vivo.Version // Before 可能为 nil
}

// addHistory 在标题或正文推送成功后记下要上报的版本。before 是推送前的基线。
func addHistory(tx *sql.Tx, sent *Note, before *Note) error {
	beforeID := NewGUID()
	if before.IsNew() || before.BaseTitle == "" && isBlank(before.BaseContent) {
		beforeID, before = "", &Note{}
	}
	t := now()
	_, err := tx.Exec(`INSERT INTO history VALUES(?,?,?,?,?,?,?,?,?,?,?,0)
		ON CONFLICT(guid) DO UPDATE SET id=excluded.id,title=excluded.title,content=excluded.content,time=excluded.time,pushed=excluded.pushed,tries=0`,
		sent.GUID, NewGUID(), sent.Title, sent.Content, sent.UpdateTime,
		beforeID, before.BaseTitle, before.BaseContent, sent.UpdateTime-1000, t, t)
	return err
}

func dropHistory(tx *sql.Tx, guid string) error {
	_, err := tx.Exec("DELETE FROM history WHERE guid=?", guid)
	return err
}

// DueHistory 返回到了上报时间的笔记，最多 max 条，早的在前。all 表示不等编辑停下（退出前）。
func (s *Store) DueHistory(at time.Time, all bool, max int) ([]string, error) {
	t := at.UnixMilli()
	return queryStrings(s.db, `SELECT guid FROM history WHERE tries=0 AND (? OR since<=?) OR pushed+(?<<tries)<=? ORDER BY pushed,guid LIMIT ?`,
		all, t-HistoryMax.Milliseconds(), HistoryIdle.Milliseconds(), t, max)
}

// History 读取一条笔记待上报的版本，没有则返回 nil。
func (s *Store) History(guid string) (*HistoryTask, error) {
	h, now, before := &HistoryTask{NoteGUID: guid}, &vivo.Version{}, &vivo.Version{}
	err := s.db.QueryRow("SELECT id,title,content,time,before_id,before_title,before_content,before_time FROM history WHERE guid=?", guid).
		Scan(&now.GUID, &now.Title, &now.Content, &now.VersionTime, &before.GUID, &before.Title, &before.Content, &before.VersionTime)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	h.Now = now
	if before.GUID != "" {
		h.Before = before
	}
	for _, v := range []*vivo.Version{h.Before, h.Now} {
		if v == nil {
			continue
		}
		v.Digest = Digest(v.Content)
		rs, err := referenced(s.db, guid, v.Content)
		if err != nil {
			return nil, err
		}
		for _, r := range rs {
			v.Resources = append(v.Resources, r.Resource)
		}
	}
	return h, nil
}

// HistoryDone 在上报成功后清除记录。
func (s *Store) HistoryDone(h *HistoryTask) error {
	return s.tx(func(tx *sql.Tx) error {
		_, err := tx.Exec("DELETE FROM history WHERE guid=? AND id=?", h.NoteGUID, h.Now.GUID)
		return err
	})
}

// HistoryFailed 记录一次被拒绝的上报：间隔加倍后再试，次数用完则放弃（笔记本身不受影响）。
func (s *Store) HistoryFailed(h *HistoryTask) error {
	return s.tx(func(tx *sql.Tx) error {
		if _, err := tx.Exec("UPDATE history SET tries=tries+1 WHERE guid=? AND id=?", h.NoteGUID, h.Now.GUID); err != nil {
			return err
		}
		_, err := tx.Exec("DELETE FROM history WHERE guid=? AND tries>=?", h.NoteGUID, historyTry)
		return err
	})
}
