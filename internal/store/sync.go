package store

import (
	"database/sql"
	"errors"
	"slices"
	"strconv"

	"vivonote/internal/vivo"
)

// maxDepth 是沿上级查找笔记本的最多层数，防止数据成环。官方最多 3 级。
const maxDepth = 10

// Changes 收集一次写入影响到界面的内容。
type Changes struct {
	Notes []string
	All   bool // 笔记本有变化，需整体刷新
}

func (c *Changes) add(guids ...string) { c.Notes = append(c.Notes, guids...) }

// visible 是界面能看到的部分，用来判断是否需要通知。
func (n *Note) visible() Note {
	return Note{Title: n.Title, Content: n.Content, Book: n.Book, Stick: n.Stick, Deleted: n.Deleted, UpdateTime: n.UpdateTime,
		BgColor: n.BgColor, Type: n.Type, Encrypt: n.Encrypt, Ready: n.Ready, Digest: n.Digest, Blank: n.Pending()}
}

// putRemote 写回同步造成的修改；标题或正文因此变化时递增 RemoteRev。
func putRemote(tx *sql.Tx, n *Note, before Note) error {
	if n.Title != before.Title || n.Content != before.Content {
		n.RemoteRev++
	}
	return putNote(tx, n)
}

// ApplyChunk 把一页远端变更写入本地，并在同一事务把 lastUSN 从 after 推进到 next。
func (s *Store) ApplyChunk(after, next int64, c *vivo.SyncChunk) (ch Changes, err error) {
	err = s.tx(func(tx *sql.Tx) error {
		last, err := getMetaInt(tx, "lastUSN")
		if err != nil {
			return err
		}
		if last != after {
			return errors.New("同步位置已变化")
		}
		if err := applyBooks(tx, c, &ch); err != nil {
			return err
		}
		for i := range c.Resources {
			if err := applyResource(tx, &c.Resources[i], &ch); err != nil {
				return err
			}
		}
		for _, g := range c.RemovedGUIDs.Resources {
			if err := resourceGone(tx, g, vivo.DeletedTrash, &ch); err != nil {
				return err
			}
		}
		for _, g := range c.DeletedGUIDs.Resources {
			if err := resourceGone(tx, g, vivo.DeletedExpunged, &ch); err != nil {
				return err
			}
		}
		for i := range c.Notes {
			if err := applyNote(tx, &c.Notes[i], &ch); err != nil {
				return err
			}
		}
		for _, g := range c.RemovedGUIDs.Notes {
			if err := applyGone(tx, g, vivo.DeletedTrash, &ch); err != nil {
				return err
			}
		}
		for _, g := range c.DeletedGUIDs.Notes {
			if err := applyGone(tx, g, vivo.DeletedExpunged, &ch); err != nil {
				return err
			}
		}
		return setMeta(tx, "lastUSN", strconv.FormatInt(next, 10))
	})
	return
}

func applyBooks(tx *sql.Tx, c *vivo.SyncChunk, ch *Changes) error {
	gone := append(append([]string{}, c.DeletedGUIDs.NoteBooks...), c.RemovedGUIDs.NoteBooks...)
	for _, b := range c.NoteBooks {
		if !isNormal(b.Deleted) {
			gone = append(gone, b.GUID)
			continue
		}
		name := b.NameNew
		if name == "" {
			name = b.Name
		}
		if _, err := tx.Exec("INSERT OR REPLACE INTO notebooks(guid,usn,name,parent,color,sort) VALUES(?,?,?,?,?,?)",
			b.GUID, b.USN, name, b.ParentGUID, b.IconColor, b.Sort); err != nil {
			return err
		}
		ch.All = true
	}
	// 笔记本已不存在时，云端把其中的笔记移到最近的、仍存在的上级；没有则为未分类。
	target := map[string]string{}
	for _, g := range gone {
		to, err := liveParent(tx, g, gone)
		if err != nil {
			return err
		}
		target[g] = to
	}
	for _, g := range gone {
		ch.All = true
		if _, err := tx.Exec("DELETE FROM notebooks WHERE guid=?", g); err != nil {
			return err
		}
		// 正常笔记的新位置随后由云端给出，这里只处理云端不会告知的两种：
		// 尚未推送的“移动到该笔记本”（含新建在其中的笔记）改为移到上级；回收站里的笔记同步只给 guid，在本地跟随。
		moved, err := queryStrings(tx, "SELECT guid FROM notes WHERE book=? AND base_book<>book OR base_book=? AND base_deleted=0", g, g)
		if err != nil {
			return err
		}
		for _, id := range moved {
			n, err := getNote(tx, id)
			if err != nil {
				return err
			}
			if n.Book == g {
				n.Book = target[g]
			}
			if n.BaseBook == g && n.BaseDeleted == vivo.DeletedTrash {
				n.BaseBook = target[g]
			}
			n.Rev++
			if err := putNote(tx, n); err != nil {
				return err
			}
		}
	}
	return nil
}

// liveParent 沿上级查找第一个存在且不在 gone 中的笔记本，没有则返回 Unfiled。
func liveParent(tx *sql.Tx, guid string, gone []string) (string, error) {
	for range maxDepth {
		var parent string
		err := tx.QueryRow("SELECT p.guid FROM notebooks b JOIN notebooks p ON p.guid=b.parent WHERE b.guid=?", guid).Scan(&parent)
		if errors.Is(err, sql.ErrNoRows) {
			break
		}
		if err != nil {
			return "", err
		}
		if !slices.Contains(gone, parent) {
			return parent, nil
		}
		guid = parent
	}
	return Unfiled, nil
}

// FixSorts 修正早期版本截掉了小数的笔记本排序值。只改序号未变的行，其余由增量同步更新。
func (s *Store) FixSorts(books []vivo.NoteBook) (ch Changes, err error) {
	err = s.tx(func(tx *sql.Tx) error {
		for _, b := range books {
			res, err := tx.Exec("UPDATE notebooks SET sort=? WHERE guid=? AND usn=? AND sort<>?", b.Sort, b.GUID, b.USN, b.Sort)
			if err != nil {
				return err
			}
			if n, err := res.RowsAffected(); err != nil {
				return err
			} else if n > 0 {
				ch.All = true
			}
		}
		return nil
	})
	return
}

// AddTrash 补入回收站里本地没有的笔记，正文随后由 ContentTasks 下载。
// 本地已有的（包括已永久删除的）一律不动；不推进 lastUSN，取列表之后的变更仍由增量同步给出。
func (s *Store) AddTrash(notes []vivo.Note) (ch Changes, err error) {
	err = s.tx(func(tx *sql.Tx) error {
		for i := range notes {
			r := &notes[i]
			if r.GUID == "" || r.USN <= 0 || r.Deleted != vivo.DeletedTrash {
				continue
			}
			if _, err := getNote(tx, r.GUID); err == nil {
				continue
			} else if !errors.Is(err, ErrNotFound) {
				return err
			}
			if err := applyNote(tx, r, &ch); err != nil {
				return err
			}
		}
		return nil
	})
	return
}

func applyResource(tx *sql.Tx, v *vivo.Resource, ch *Changes) error {
	r := &Resource{Resource: *v, Blob: v.GUID}
	old, err := getResource(tx, v.GUID)
	if err != nil {
		return err
	}
	if old != nil {
		if old.USN >= v.USN {
			return nil
		}
		r.Blob, r.Src = old.Blob, old.Src
	}
	if err := putResource(tx, r); err != nil {
		return err
	}
	return refreshThumb(tx, r.NoteGUID, ch)
}

func resourceGone(tx *sql.Tx, guid string, deleted int, ch *Changes) error {
	r, err := getResource(tx, guid)
	if err != nil || r == nil {
		return err
	}
	r.Deleted = deleted
	if err := putResource(tx, r); err != nil {
		return err
	}
	return refreshThumb(tx, r.NoteGUID, ch)
}

// refreshThumb 在附件变化后更新所属笔记的列表缩略图（附件可能晚于正文到达）。
func refreshThumb(tx *sql.Tx, noteGUID string, ch *Changes) error {
	n, err := getNote(tx, noteGUID)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil || !n.Ready {
		return err
	}
	old := n.Thumb
	if err := putNote(tx, n); err != nil {
		return err
	}
	if n.Thumb != old {
		ch.add(noteGUID)
	}
	return nil
}

func applyNote(tx *sql.Tx, r *vivo.Note, ch *Changes) error {
	if r.Deleted == vivo.DeletedExpunged {
		return applyGone(tx, r.GUID, vivo.DeletedExpunged, ch)
	}
	book := r.NoteBookGUID
	if book == "" {
		book = Unfiled
	}
	stick := r.StickTop != 0
	n, err := getNote(tx, r.GUID)
	isNew := errors.Is(err, ErrNotFound)
	switch {
	case isNew:
		n = &Note{GUID: r.GUID, Title: r.Title, BaseTitle: r.Title, Book: book, BaseBook: book, Stick: stick, BaseStick: stick,
			Deleted: r.Deleted, BaseDeleted: r.Deleted}
	case err != nil:
		return err
	case r.USN <= n.USN: // 自己推送产生的序号，或已处理过
		return nil
	}
	before := n.visible()
	if n.IsNew() && !isNew {
		// 上次新建其实已被服务端接受，只是没收到结果：以发出的内容为基线。
		n.BaseTitle, n.BaseContent = n.SentTitle, n.SentContent
	}
	// 各字段：本地没改过就跟随远端，改过就保留本地值等待推送。标题的冲突判断要等正文，在 Resolve 中进行。
	if n.Title == n.BaseTitle {
		n.Title, n.BaseTitle = r.Title, r.Title
	}
	if n.Book == n.BaseBook {
		n.Book = book
	}
	n.BaseBook = book
	if n.Stick == n.BaseStick {
		n.Stick, n.StickTime = stick, r.StickTopTime
	}
	n.BaseStick = stick
	if isNormal(r.Deleted) {
		if n.Deleted == n.BaseDeleted {
			n.Deleted = r.Deleted
		}
		n.BaseDeleted = r.Deleted
	}
	if n.diff()&DirtyText == 0 {
		n.UpdateTime = r.UpdateTime
	}
	n.CreateTime, n.Type, n.Encrypt = r.CreateTime, r.Type, r.EncryptType
	if bg := string(r.BgColor); isNew || n.BgColor == n.BaseBg {
		n.BgColor, n.BaseBg = bg, bg
	} else {
		n.BaseBg = bg
	}
	n.Paper = string(r.PaperTexture)
	n.RemoteTitle, n.RemoteDigest = r.Title, r.ContentDigest
	n.USN = r.USN
	if n.Encrypt != 0 { // 加密笔记不取正文，本地也不留明文；未推送的改动另存
		if n.diff()&DirtyText != 0 {
			c, err := copyAside(tx, n, Text{n.Title, n.Content})
			if err != nil {
				return err
			}
			ch.add(c.GUID)
		}
		n.Title, n.BaseTitle, n.Content, n.BaseContent = r.Title, r.Title, "", ""
		n.Sent, n.SentTitle, n.SentContent = false, "", ""
		n.RemoteDigest, n.Ready, n.BaseUSN = "", false, n.USN
		if _, err := tx.Exec("DELETE FROM backups WHERE guid=?", n.GUID); err != nil {
			return err
		}
		if _, err := tx.Exec("DELETE FROM agent_backups WHERE note_guid=?", n.GUID); err != nil {
			return err
		}
		if err := dropHistory(tx, n.GUID); err != nil {
			return err
		}
	}
	if err := putRemote(tx, n, before); err != nil {
		return err
	}
	if isNew || n.visible() != before {
		ch.add(n.GUID)
	}
	if !isNormal(r.Deleted) {
		return applyGone(tx, n.GUID, r.Deleted, ch)
	}
	return nil
}

// applyGone 处理远端移入回收站或永久删除。永久删除的行保留在库中（不再显示），以免丢内容。
func applyGone(tx *sql.Tx, guid string, deleted int, ch *Changes) error {
	n, err := getNote(tx, guid)
	if errors.Is(err, ErrNotFound) {
		return nil // 只有 guid，没有可显示的内容
	}
	if err != nil {
		return err
	}
	if n.BaseDeleted == deleted || n.BaseDeleted == vivo.DeletedExpunged {
		return nil
	}
	if deleted == vivo.DeletedExpunged {
		if err := dropHistory(tx, guid); err != nil {
			return err
		}
	}
	before := n.visible()
	restoring := isNormal(n.Deleted) && !isNormal(n.BaseDeleted) // 本地正要恢复，远端却永久删除了
	if n.Ready && (n.diff()&DirtyText != 0 || restoring) {
		c, err := copyAside(tx, n, Text{n.Title, n.Content})
		if err != nil {
			return err
		}
		ch.add(c.GUID)
	}
	n.Title, n.Content, n.Book, n.Stick = n.BaseTitle, n.BaseContent, n.BaseBook, n.BaseStick
	n.Deleted, n.BaseDeleted = deleted, deleted
	n.Sent, n.SentTitle, n.SentContent = false, "", ""
	n.Rev++
	ch.add(guid)
	return putRemote(tx, n, before)
}

// ContentTask 是一条待下载正文的笔记。
type ContentTask struct {
	GUID string
	USN  int64
}

// ContentTasks 返回待下载正文的笔记，最近修改的在前。
func (s *Store) ContentTasks() ([]ContentTask, error) {
	rows, err := s.db.Query("SELECT guid,usn FROM notes WHERE usn<>base_usn AND deleted>=0 ORDER BY deleted DESC,update_time DESC")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ContentTask
	for rows.Next() {
		var t ContentTask
		if err := rows.Scan(&t.GUID, &t.USN); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// ContentProgress 返回已有最新正文的笔记数与总数。
func (s *Store) ContentProgress() (done, total int, err error) {
	err = s.db.QueryRow("SELECT coalesce(sum(usn=base_usn),0),count(*) FROM notes WHERE deleted>=0").Scan(&done, &total)
	return
}

// ErrSuspectContent 表示服务端摘要非空而正文为空，不能当作真实内容。
var ErrSuspectContent = errors.New("服务端返回了空正文")

// Resolve 用下载到的正文完成一条笔记的合并：
// 双方改了同一字段且结果不同 → 原笔记采用远端版本，本地版本另存为冲突副本；否则按字段合并。
func (s *Store) Resolve(t ContentTask, content string) (ch Changes, err error) {
	err = s.tx(func(tx *sql.Tx) error {
		n, err := getNote(tx, t.GUID)
		if errors.Is(err, ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if n.USN != t.USN || !n.NeedContent() {
			return nil
		}
		if content == "" && n.RemoteDigest != "" {
			return ErrSuspectContent
		}
		before := n.visible()
		rt := n.RemoteTitle
		// 远端值等于基线或等于自己发出过的值，都不算远端改动。
		localT, localC := n.Title != n.BaseTitle, !sameHTML(n.Content, n.BaseContent)
		remoteT := rt != n.BaseTitle && !(n.Sent && rt == n.SentTitle)
		remoteC := !sameHTML(content, n.BaseContent) && !(n.Sent && sameHTML(content, n.SentContent))
		if n.Sent && rt == n.SentTitle && sameHTML(content, n.SentContent) && (rt != n.BaseTitle || !sameHTML(content, n.BaseContent)) {
			// 推送其实成功了，只是没收到结果
			if err := addHistory(tx, &Note{GUID: n.GUID, Title: rt, Content: content, UpdateTime: n.UpdateTime}, n); err != nil {
				return err
			}
		}
		if localT && remoteT && n.Title != rt || localC && remoteC && !sameHTML(n.Content, content) {
			c, err := copyAside(tx, n, Text{n.Title, n.Content})
			if err != nil {
				return err
			}
			ch.add(c.GUID)
			localT, localC = false, false
			n.Rev++
		}
		if !localT {
			n.Title = rt
		}
		if !localC {
			n.Content = content
		}
		n.BaseTitle, n.BaseContent, n.BaseUSN, n.Ready = rt, content, n.USN, true
		n.Sent, n.SentTitle, n.SentContent = false, "", ""
		if err := putRemote(tx, n, before); err != nil {
			return err
		}
		if n.visible() != before {
			ch.add(n.GUID)
		}
		return nil
	})
	if err != nil {
		ch = Changes{}
	}
	return
}

// Dirty 返回有待推送改动的笔记 guid（正文待合并的除外），先改的先推。
func (s *Store) Dirty() ([]string, error) {
	return queryStrings(s.db, "SELECT guid FROM notes WHERE dirty<>0 AND NOT (usn=0 AND blank AND deleted=1) AND usn=base_usn AND deleted>=0 ORDER BY update_time,guid")
}

// BeginPush 在发出请求前记下将要发送的内容（请求结果可能收不到）。笔记在此期间又被改过则返回 false。
func (s *Store) BeginPush(n *Note) (ok bool, err error) {
	err = s.tx(func(tx *sql.Tx) error {
		cur, err := getNote(tx, n.GUID)
		if errors.Is(err, ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if ok = cur.Rev == n.Rev && cur.USN == n.USN; !ok {
			return nil
		}
		cur.Sent, cur.SentTitle, cur.SentContent = true, cur.Title, cur.Content
		return putNote(tx, cur)
	})
	return
}

// AbortPush 在服务端明确拒绝后清除 BeginPush 的记录。
func (s *Store) AbortPush(guid string) error {
	return s.tx(func(tx *sql.Tx) error {
		n, err := getNote(tx, guid)
		if errors.Is(err, ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		n.Sent, n.SentTitle, n.SentContent = false, "", ""
		return putNote(tx, n)
	})
}

// FinishPush 记录推送成功：sent 是推送时的快照，fields 是其中已发送字段的 Dirty 位。
// 只更新基线，脏标记由当前值与新基线重新比较得出，所以推送期间用户又改过的字段仍保持待推送。
// contiguous 表示 lastUSN 之后的序号全部来自本次推送，lastUSN 已直接推进；否则必须先拉取再继续推送。
func (s *Store) FinishPush(sent *Note, fields int, res *vivo.PushResult) (contiguous bool, err error) {
	err = s.tx(func(tx *sql.Tx) error {
		n, err := getNote(tx, sent.GUID)
		if err != nil {
			return err
		}
		if fields&(DirtyText|DirtyNew) != 0 {
			if err := addHistory(tx, sent, n); err != nil {
				return err
			}
		}
		if fields&(DirtyTitle|DirtyNew) != 0 {
			n.BaseTitle = sent.Title
		}
		if fields&(DirtyContent|DirtyNew) != 0 {
			n.BaseContent = sent.Content
		}
		if fields&(DirtyBook|DirtyNew) != 0 {
			n.BaseBook = sent.Book
		}
		if fields&(DirtyBg|DirtyNew) != 0 {
			n.BaseBg = sent.BgColor
		}
		if fields&(DirtyStick|DirtyNew) != 0 {
			n.BaseStick = sent.Stick
		}
		if fields&DirtyDeleted != 0 {
			n.BaseDeleted = sent.Deleted
		}
		if u := res.USN[n.GUID]; u > n.USN {
			n.USN, n.BaseUSN = u, u
		}
		n.Sent, n.SentTitle, n.SentContent = false, "", ""
		if err := putNote(tx, n); err != nil {
			return err
		}
		last, err := getMetaInt(tx, "lastUSN")
		if err != nil {
			return err
		}
		own := map[int64]bool{}
		for g, u := range res.USN {
			if u > last && u <= res.UpdateCount {
				own[u] = true
			}
			if _, err := tx.Exec("UPDATE resources SET usn=? WHERE guid=? AND usn<?", u, g, u); err != nil {
				return err
			}
		}
		if contiguous = res.UpdateCount > last && int64(len(own)) == res.UpdateCount-last; contiguous {
			return setMeta(tx, "lastUSN", strconv.FormatInt(res.UpdateCount, 10))
		}
		return nil
	})
	return
}

// DropNew 删除从未上传且已被用户删除的笔记；期间有变化则不动。
func (s *Store) DropNew(n *Note) error {
	return s.tx(func(tx *sql.Tx) error {
		cur, err := getNote(tx, n.GUID)
		if err != nil || cur.Rev != n.Rev || !cur.IsNew() || isNormal(cur.Deleted) {
			return err
		}
		return dropNote(tx, n.GUID)
	})
}

// SplitTrashed 处理“笔记已进回收站，但本地仍有未推送的文字改动”：文字另存为新笔记。
func (s *Store) SplitTrashed(guid string) (ch Changes, err error) {
	err = s.tx(func(tx *sql.Tx) error {
		n, err := getNote(tx, guid)
		if err != nil || isNormal(n.Deleted) || isNormal(n.BaseDeleted) {
			return err
		}
		before := n.visible()
		if n.diff()&DirtyText != 0 {
			c, err := copyAside(tx, n, Text{n.Title, n.Content})
			if err != nil {
				return err
			}
			ch.add(c.GUID)
		}
		n.Title, n.Content, n.Book, n.Stick = n.BaseTitle, n.BaseContent, n.BaseBook, n.BaseStick
		n.Rev++
		ch.add(guid)
		return putRemote(tx, n, before)
	})
	return
}
