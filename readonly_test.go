package main

import (
	"context"
	"reflect"
	"slices"
	"testing"

	"vivonote/internal/vivo"
)

// 接口新增写方法却忘了拦截时，这里会失败（内嵌的 nil 接口被调用而 panic）。
func TestReadOnlyBlocksAllWrites(t *testing.T) {
	reads := []string{"UpdateCount", "SyncChunk", "GetContent", "Download", "NoteBooks", "RecentlyDeleted"}
	api := reflect.TypeFor[vivo.API]()
	v := reflect.ValueOf(readOnlyAPI{})
	for i := range api.NumMethod() {
		m := api.Method(i)
		if slices.Contains(reads, m.Name) {
			continue
		}
		func() {
			defer func() {
				if recover() != nil {
					t.Errorf("%s 没有被只读模式拦截", m.Name)
				}
			}()
			args := []reflect.Value{reflect.ValueOf(context.Background())}
			for j := 1; j < m.Type.NumIn(); j++ {
				args = append(args, reflect.Zero(m.Type.In(j)))
			}
			out := v.MethodByName(m.Name).Call(args)
			if out[len(out)-1].Interface() != errReadOnly {
				t.Errorf("%s 没有返回只读错误", m.Name)
			}
		}()
	}
}
