package syncer

import (
	"context"
	"log"
	"time"

	"vivonote/internal/store"
	"vivonote/internal/vivo"
)

const historyBatch = 5 // 每轮最多上报几条笔记，避免拖住后面的同步

// reportHistory 上报到期的历史版本。它只是附加功能，失败不影响同步状态，下次再试。
func (e *Engine) reportHistory(ctx context.Context, api vivo.API) {
	h, ok := api.(vivo.Historian)
	if !ok {
		return
	}
	guids, err := e.st.DueHistory(time.Now(), e.leaving, historyBatch)
	if err != nil {
		log.Println("读取待上报的历史版本失败:", err)
		return
	}
	for _, g := range guids {
		t, err := e.st.History(g)
		if err != nil {
			log.Println("读取待上报的历史版本失败:", err)
			return
		}
		if t == nil {
			continue
		}
		err = e.reportNote(ctx, h, t)
		switch {
		case err == nil:
			err = e.st.HistoryDone(t)
		case ctx.Err() != nil:
			return
		case isNetwork(err), apiCode(err) == vivo.CodeUnauthorized:
			log.Println("历史版本暂未上报:", logText(err))
			return
		default:
			log.Printf("笔记 %s 的历史版本上报失败: %s", g, logText(err))
			err = e.st.HistoryFailed(t)
		}
		if err != nil {
			log.Println("更新历史版本记录失败:", err)
			return
		}
	}
}

// reportNote 依次上报改动前和改动后的内容，与前一版相同的跳过。上报可能晚于手机之后的编辑，所以只看这次改动之前的版本。
func (e *Engine) reportNote(ctx context.Context, h vivo.Historian, t *store.HistoryTask) error {
	list, err := h.History(ctx, t.NoteGUID)
	if err != nil {
		return err
	}
	var last vivo.Version
	for _, v := range list {
		if v.VersionTime > last.VersionTime && v.VersionTime <= t.Now.VersionTime {
			last = v
		}
	}
	if b := t.Before; b != nil { // 排在前一版之后、这次改动之前
		b.VersionTime = min(max(b.VersionTime, last.VersionTime+1), t.Now.VersionTime-1)
	}
	usn, err := e.st.LastUSN()
	if err != nil {
		return err
	}
	for _, v := range []*vivo.Version{t.Before, t.Now} {
		if v == nil || v.Sum() == last.ContentMD5 {
			continue
		}
		if err := h.ReportVersion(ctx, usn, t.NoteGUID, *v); err != nil && apiCode(err) != vivo.CodeDuplicateVersion {
			return err
		}
		last = vivo.Version{ContentMD5: v.Sum()}
	}
	return nil
}
