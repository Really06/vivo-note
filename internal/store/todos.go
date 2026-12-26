package store

import (
	"database/sql"
	"errors"
)

var ErrUpdating = errors.New("笔记在云端有新版本，正在下载，请稍后再试")

// TodoNotes 返回含待办的笔记（填 Content）：正常、未加密、正文就绪；置顶在前，其余按修改时间从新到旧。
func (s *Store) TodoNotes() ([]*Note, error) {
	rows, err := s.db.Query("SELECT " + lightCols + ",content FROM notes WHERE " + normalCond +
		" AND encrypt=0 AND ready AND content LIKE '%<todo-item%' ORDER BY stick DESC,update_time DESC,guid")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Note
	for rows.Next() {
		n := &Note{}
		if err := rows.Scan(append(n.fields(), &n.Content)...); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// EditContent 在编辑器之外修改正文：一个事务里读出最新内容 → fn 修改 → 写回，所以不会覆盖期间的其它改动。
// fn 返回错误则什么都不写，返回原文则 changed 为 false；fn 不得调用 Store 的其它方法。
// 与 AgentUpdate 一样，写入后 RemoteRev 加一：编辑器里未保存的旧内容之后走冲突副本，不会悄悄盖掉这次修改。
func (s *Store) EditContent(guid string, fn func(content string) (string, error)) (changed bool, err error) {
	err = s.tx(func(tx *sql.Tx) error {
		n, err := getNote(tx, guid)
		if err != nil {
			return err
		}
		switch {
		case !isNormal(n.Deleted):
			return ErrNotFound
		case n.Type != 1 || n.Encrypt != 0:
			return ErrReadOnly
		case !n.Ready:
			return ErrNotReady
		case n.NeedContent():
			return ErrUpdating
		}
		before := *n
		if n.Content, err = fn(n.Content); err != nil {
			return err
		}
		if n.Content == before.Content {
			return nil
		}
		if err := backup(tx, &before); err != nil {
			return err
		}
		changed = true
		n.UpdateTime = now()
		n.Rev++
		return putRemote(tx, n, before)
	})
	return changed && err == nil, err
}
