package syncer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"strconv"
	"sync"
	"time"

	"vivonote/internal/store"
	"vivonote/internal/vivo"
)

const (
	chunkSize      = 200
	contentWorkers = 4
	maxConflicts   = 3 // 同一笔记遇到 50000 的最多次数
)

// errRepull 表示写入成功，但必须先拉取才能继续推送。
var errRepull = errors.New("需要重新拉取")

// round 是一轮完整同步：拉取到最新，再推送本地改动。
func (e *Engine) round(ctx context.Context, api vivo.API) error {
	conflicts := map[string]int{}
	once := map[string]bool{} // 移动、恢复每轮只做一次，结果由拉取确认
	for {
		if err := e.pull(ctx, api); err != nil {
			return err
		}
		guid, err := e.push(ctx, api, once)
		switch {
		case err == nil:
			return nil
		case errors.Is(err, errRepull):
		case apiCode(err) == vivo.CodeConflict:
			if conflicts[guid]++; conflicts[guid] >= maxConflicts {
				n, e2 := e.st.Note(guid)
				if e2 != nil {
					return local(e2)
				}
				e.noteFailed(e.pushRetry, guid, n.Rev, err)
			}
		default:
			return err
		}
	}
}

// pull 拉取到最新，并补齐正文。
func (e *Engine) pull(ctx context.Context, api vivo.API) error {
	isFirst, err := e.pullChunks(ctx, api)
	if err != nil {
		return err
	}
	if err := e.backfill(ctx, api); err != nil {
		return err
	}
	if err := e.fetchContents(ctx, api, isFirst); err != nil {
		return err
	}
	if isFirst {
		return local(e.st.SetMetaInt("firstDone", 1))
	}
	return nil
}

// backfill 只需成功一次（含旧版本升级后）：补上首次同步前就在回收站的笔记（增量同步只给 guid），
// 并修正旧版本丢掉小数的笔记本排序值。必须在 pullChunks 之后：此时已永久删除的笔记不会出现在列表里，
// 取列表之后才发生的变更，序号大于 lastUSN，会由下次拉取处理。
func (e *Engine) backfill(ctx context.Context, api vivo.API) error {
	done, err := e.st.MetaInt("backfilled")
	if err != nil {
		return local(err)
	}
	if done != 0 || time.Now().Before(e.backfillAt) {
		return nil
	}
	e.setSyncing()
	err = e.backfillAll(ctx, api)
	if err == nil {
		return local(e.st.SetMetaInt("backfilled", 1))
	}
	if apiCode(err) == vivo.CodeUnauthorized || isLocal(err) || ctx.Err() != nil {
		return err
	}
	// 只是补充数据，这个接口异常时不能一直挡住正常同步
	if isNetwork(err) {
		e.backfillAt = time.Now().Add(e.t.noteRetryMin)
		return err
	}
	log.Println("补拉回收站失败，稍后重试:", logText(err))
	e.backfillAt = time.Now().Add(e.t.noteRetry)
	return nil
}

func (e *Engine) backfillAll(ctx context.Context, api vivo.API) error {
	books, err := api.NoteBooks(ctx)
	if err != nil {
		return err
	}
	ch, err := e.st.FixSorts(books)
	if err != nil {
		return local(err)
	}
	e.noteChanges(ch)
	for before := int64(vivo.MaxUSN); ; {
		notes, err := api.RecentlyDeleted(ctx, before, chunkSize)
		if err != nil {
			return err
		}
		ch, err := e.st.AddTrash(notes)
		if err != nil {
			return local(err)
		}
		e.noteChanges(ch)
		low := before
		for _, n := range notes {
			low = min(low, n.USN)
		}
		if low == before || low <= 0 { // 空页，或没有更早的了
			return nil
		}
		before = low
	}
}

// pullChunks 拉取元数据到最新。isFirst 表示首次同步还没有完成。
func (e *Engine) pullChunks(ctx context.Context, api vivo.API) (isFirst bool, err error) {
	last, err := e.st.LastUSN()
	if err != nil {
		return isFirst, local(err)
	}
	first, err := e.st.MetaInt("firstDone")
	if err != nil {
		return isFirst, local(err)
	}
	isFirst = first == 0
	count, err := api.UpdateCount(ctx)
	if err != nil {
		return isFirst, err
	}
	if count < last {
		return isFirst, local(errors.New("云端序号小于本地记录，可能换了账号，已停止同步"))
	}
	for last < count {
		e.setSyncing()
		c, err := api.SyncChunk(ctx, last, chunkSize)
		if err != nil {
			return isFirst, err
		}
		next := c.ChunkHighUSN
		if next <= last { // 没有更多变更。只有整页为空才能推进到 updateCount
			if !emptyChunk(c) {
				return isFirst, local(errors.New("云端返回的同步序号异常"))
			}
			next = max(c.UpdateCount, last)
		}
		ch, err := e.st.ApplyChunk(last, next, c)
		if err != nil {
			return isFirst, local(err)
		}
		e.noteChanges(ch)
		if isFirst {
			if err := e.reportProgress(); err != nil {
				return isFirst, err
			}
		}
		if next == last {
			break
		}
		last, count = next, c.UpdateCount
	}
	return isFirst, nil
}

func emptyChunk(c *vivo.SyncChunk) bool {
	d, r := c.DeletedGUIDs, c.RemovedGUIDs
	return len(c.Notes)+len(c.NoteBooks)+len(c.Resources)+len(d.Notes)+len(d.NoteBooks)+len(d.Resources)+
		len(r.Notes)+len(r.NoteBooks)+len(r.Resources) == 0
}

func (e *Engine) reportProgress() error {
	done, total, err := e.st.ContentProgress()
	if err != nil {
		return local(err)
	}
	e.setProgress(done, total)
	return nil
}

// fetchContents 下载待补的正文。每条单独落库，中断后下一轮继续。
func (e *Engine) fetchContents(ctx context.Context, api vivo.API, report bool) error {
	all, err := e.st.ContentTasks()
	if err != nil {
		return local(err)
	}
	tasks := make(chan store.ContentTask, len(all))
	need := map[string]bool{}
	for _, t := range all {
		need[t.GUID] = true
		if !waiting(e.contentRetry, t.GUID, t.USN) {
			tasks <- t
		}
	}
	for g := range e.contentRetry { // 已不需要的记录
		if !need[g] {
			delete(e.contentRetry, g)
		}
	}
	close(tasks)
	n := len(tasks)
	if n == 0 {
		return nil
	}
	e.setSyncing()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	type result struct {
		t       store.ContentTask
		content string
		err     error
	}
	results := make(chan result, n)
	var wg sync.WaitGroup
	for range min(contentWorkers, n) {
		wg.Go(func() {
			for t := range tasks {
				if ctx.Err() != nil {
					return
				}
				c, err := api.GetContent(ctx, t.GUID)
				results <- result{t, c, err}
			}
		})
	}
	go func() { wg.Wait(); close(results) }()

	var fatal error
	fail := func(err error) {
		if fatal == nil {
			fatal = err
			cancel()
		}
	}
	for r := range results {
		if r.err == nil {
			ch, err := e.st.Resolve(r.t, r.content)
			if errors.Is(err, store.ErrSuspectContent) {
				e.noteFailed(e.contentRetry, r.t.GUID, r.t.USN, local(err))
				continue
			}
			if err != nil {
				fail(local(err))
				continue
			}
			delete(e.contentRetry, r.t.GUID)
			e.noteChanges(ch)
			if report {
				if err := e.reportProgress(); err != nil {
					fail(err)
				}
			}
			continue
		}
		if fatal == nil && e.noteError(e.contentRetry, r.t.GUID, r.t.USN, r.err) {
			fail(r.err)
		}
	}
	if fatal == nil {
		fatal = ctx.Err()
	}
	return fatal
}

// push 依次推送有改动的笔记，返回出错（或需要重新拉取）时所在的笔记。单条笔记被拒绝不影响其它笔记。
func (e *Engine) push(ctx context.Context, api vivo.API, once map[string]bool) (string, error) {
	guids, err := e.st.Dirty()
	if err != nil {
		return "", local(err)
	}
	dirty := map[string]bool{}
	for _, g := range guids {
		dirty[g] = true
	}
	for g := range e.pushRetry {
		if !dirty[g] {
			delete(e.pushRetry, g)
		}
	}
	for _, g := range guids {
		for more := true; more; {
			n, err := e.st.Note(g)
			if errors.Is(err, store.ErrNotFound) {
				break
			}
			if err != nil {
				return g, local(err)
			}
			if !n.Pending() && !(n.IsNew() && n.Deleted != vivo.DeletedNormal) || n.NeedContent() || waiting(e.pushRetry, g, n.Rev) {
				break
			}
			e.setSyncing()
			more, err = e.pushStep(ctx, api, n, once)
			if ctx.Err() != nil {
				return g, ctx.Err()
			}
			switch {
			case err == nil:
				delete(e.pushRetry, g)
			case errors.Is(err, errRepull), apiCode(err) == vivo.CodeConflict, errors.As(err, new(storeError)):
				return g, err
			case e.noteError(e.pushRetry, g, n.Rev, err):
				return g, err
			default:
				more = false
			}
		}
	}
	return "", nil
}

// pushStep 推送笔记的一类改动。more 表示应重新读取该笔记，看是否还有别的改动。
func (e *Engine) pushStep(ctx context.Context, api vivo.API, n *store.Note, once map[string]bool) (more bool, err error) {
	base, err := e.st.LastUSN()
	if err != nil {
		return false, dbErr(err)
	}
	normal := n.Deleted == vivo.DeletedNormal
	baseNormal := n.BaseDeleted == vivo.DeletedNormal
	switch {
	case n.IsNew() && !normal && n.Blank:
		return false, dbErr(e.st.DropNew(n))
	case !normal && !baseNormal:
		ch, err := e.st.SplitTrashed(n.GUID)
		e.noteChanges(ch)
		return false, dbErr(err)
	case normal && !baseNormal:
		if once["restore"+n.GUID] {
			return false, nil
		}
		once["restore"+n.GUID] = true
		if err := api.RestoreNotes(ctx, base, []string{n.GUID}); err != nil {
			return false, err
		}
		return false, errRepull
	case n.IsNew() || n.Dirty&(store.DirtyText|store.DirtyStick|store.DirtyBg) != 0:
		return e.pushFields(ctx, api, n, base)
	case n.Dirty&store.DirtyBook != 0 && normal:
		if once["move"+n.GUID] {
			return false, nil
		}
		once["move"+n.GUID] = true
		if err := api.MoveNotes(ctx, base, n.Book, []string{n.GUID}); err != nil {
			return false, err
		}
		return false, errRepull
	case !normal:
		res, err := api.Push(ctx, base, vivo.ChangeSet{TrashNotes: []string{n.GUID}})
		if err != nil {
			return false, err
		}
		return e.finish(n, store.DirtyDeleted, res)
	}
	return false, nil
}

// pushFields 新建笔记，或更新标题、正文、置顶。
func (e *Engine) pushFields(ctx context.Context, api vivo.API, n *store.Note, base int64) (more bool, err error) {
	var cs vivo.ChangeSet
	fields := n.Dirty & (store.DirtyText | store.DirtyStick | store.DirtyBg)
	if n.Dirty&store.DirtyContent != 0 {
		// 图片必须全部上传成功，才能推送引用它们的正文。
		rs, err := e.st.UnsentResources(n)
		if err != nil {
			return false, dbErr(err)
		}
		for _, r := range rs {
			if r.ResourceKey == "" {
				if err := e.upload(ctx, api, &r); err != nil {
					return false, err
				}
			}
			if r.Category == store.CategoryTable {
				r.ClientType = "table"
			}
			cs.CreateResources = append(cs.CreateResources, r.Resource)
		}
	}
	if n.IsNew() {
		fields = store.DirtyNew
		cs.CreateNotes = []vivo.NotePatch{createPatch(n)}
	} else {
		cs.UpdateNotes = []vivo.NotePatch{updatePatch(n)}
	}
	ok, err := e.st.BeginPush(n)
	if err != nil {
		return false, dbErr(err)
	}
	if !ok { // 上传图片期间又被编辑，用新内容重来
		return true, nil
	}
	res, err := api.Push(ctx, base, cs)
	if err != nil {
		if apiCode(err) == vivo.CodeConflict { // 其它错误不能确定是否已写入，保留记录，由拉取确认
			if err := e.st.AbortPush(n.GUID); err != nil {
				return false, dbErr(err)
			}
		}
		return false, err
	}
	return e.finish(n, fields, res)
}

func (e *Engine) finish(n *store.Note, fields int, res *vivo.PushResult) (more bool, err error) {
	contiguous, err := e.st.FinishPush(n, fields, res)
	if err != nil {
		return false, dbErr(err)
	}
	e.noteChanges(store.Changes{Notes: []string{n.GUID}}) // “待同步”标记变化
	if !contiguous {
		return false, errRepull
	}
	return true, nil
}

func (e *Engine) upload(ctx context.Context, api vivo.API, r *store.Resource) error {
	data, err := e.st.ReadBlob(r.Blob, false)
	if errors.Is(err, os.ErrNotExist) {
		return local(errors.New("待上传的图片文件已丢失"))
	}
	if err != nil {
		return local(fmt.Errorf("读取待上传的图片失败: %w", err))
	}
	w, h := imageSize(data)
	up, err := api.UploadImage(ctx, vivo.Upload{Name: r.Name, MimeType: mimeType(data), Width: w, Height: h, Data: data})
	if err != nil {
		return err
	}
	if up == nil || up.ResourceKey == "" {
		return local(errors.New("图片上传未返回资源标识"))
	}
	if err := e.st.SetUploaded(r.GUID, up); err != nil {
		return dbErr(err)
	}
	r.ResourceKey, r.DomainAddr, r.FileID, r.ResourceSize = up.ResourceKey, up.DomainAddr, up.FileID, up.ResourceSize
	r.Mime, r.ResType, r.Category = up.Mime, up.ResType, up.Category
	return nil
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// numOrStr 与官方一致：bgColor 能写成数字时传数字。
func numOrStr(s string) any {
	if _, err := strconv.Atoi(s); err == nil {
		return json.Number(s)
	}
	return s
}

func createPatch(n *store.Note) vivo.NotePatch {
	return vivo.NotePatch{
		"guid": n.GUID, "title": n.Title, "content": n.Content, "contentDigest": store.Digest(n.Content), "conflictTime": nil,
		"createTime": n.CreateTime, "updateTime": n.UpdateTime, "contentUpdateTime": n.UpdateTime, "attrUpdateTime": n.UpdateTime,
		"stickTop": b2i(n.Stick), "stickTopTime": n.StickTime, "importantLevel": 0, "noteBookGuid": n.Book, "deleted": vivo.DeletedNormal, "type": 1,
		"symbolCnf": "", "paperTexture": n.Paper, "bgColor": numOrStr(n.BgColor), "pageMargins": "[0,16,0,16]",
		"syncProtocolVersion": 0, "isAiNote": 0, "encryptType": 0,
	}
}

func updatePatch(n *store.Note) vivo.NotePatch {
	p := vivo.NotePatch{"guid": n.GUID}
	if n.Dirty&store.DirtyText != 0 {
		p["updateTime"] = n.UpdateTime
	}
	if n.Dirty&store.DirtyTitle != 0 {
		p["title"], p["attrUpdateTime"] = n.Title, n.UpdateTime
	}
	if n.Dirty&store.DirtyContent != 0 {
		p["content"], p["contentDigest"], p["contentUpdateTime"] = n.Content, store.Digest(n.Content), n.UpdateTime
	}
	if n.Dirty&store.DirtyStick != 0 {
		p["stickTop"], p["stickTopTime"], p["attrUpdateTime"] = b2i(n.Stick), n.StickTime, time.Now().UnixMilli()
	}
	if n.Dirty&store.DirtyBg != 0 {
		p["bgColor"], p["attrUpdateTime"] = numOrStr(n.BgColor), time.Now().UnixMilli()
	}
	return p
}
