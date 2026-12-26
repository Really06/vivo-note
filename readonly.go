package main

import (
	"context"
	"errors"
	"log"
	"os"

	"vivonote/internal/vivo"
)

// readOnlyAPI 拦截所有写入，用于拿真实账号做联调。设 VIVONOTE_READONLY=1 启用。
type readOnlyAPI struct{ vivo.API }

var errReadOnly = errors.New("只读模式：已拦截写入")

func guardAPI(api vivo.API) vivo.API {
	if os.Getenv("VIVONOTE_READONLY") == "" {
		return api
	}
	return readOnlyAPI{api}
}

func blocked(what string) error { log.Println("只读模式拦截写入:", what); return errReadOnly }

func (readOnlyAPI) Push(context.Context, int64, vivo.ChangeSet) (*vivo.PushResult, error) {
	return nil, blocked("Push")
}
func (readOnlyAPI) MoveNotes(context.Context, int64, string, []string) error {
	return blocked("MoveNotes")
}
func (readOnlyAPI) RestoreNotes(context.Context, int64, []string) error {
	return blocked("RestoreNotes")
}
func (readOnlyAPI) UploadImage(context.Context, vivo.Upload) (*vivo.Resource, error) {
	return nil, blocked("UploadImage")
}
func (readOnlyAPI) CreateNoteBook(context.Context, int64, vivo.NoteBook) error {
	return blocked("CreateNoteBook")
}
func (readOnlyAPI) RenameNoteBooks(context.Context, int64, []vivo.NoteBook) error {
	return blocked("RenameNoteBooks")
}
func (readOnlyAPI) DeleteNoteBooks(context.Context, int64, []string, string) error {
	return blocked("DeleteNoteBooks")
}
