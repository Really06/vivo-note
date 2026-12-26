package agent

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"reflect"
	"runtime/debug"
	"slices"
	"strings"

	"vivonote/internal/bridge"
	"vivonote/internal/store"
)

// op 是进行中的一次调用。title 与 summary 写入调用记录，不得含正文或搜索词。
type op struct {
	a              *Agent
	ctx            context.Context
	id, client     string
	progress       func(string)
	epoch          int
	title, summary string
}

type handler func(o *op, args json.RawMessage) (any, *bridge.Error)

var tools = map[string]handler{
	"vnote_search_notes":   bind((*op).searchNotes),
	"vnote_list_notebooks": bind((*op).listNotebooks),
	"vnote_get_note":       bind((*op).getNote),
	"vnote_list_todos":     bind((*op).listTodos),
	"vnote_create_note":    bind((*op).createNote),
	"vnote_append_to_note": bind((*op).appendToNote),
	"vnote_add_todos":      bind((*op).addTodos),
	"vnote_set_todo_done":  bind((*op).setTodoDone),
	"vnote_edit_note":      bind((*op).editNote),
	"vnote_organize_note":  bind((*op).organizeNote),
}

func bind[T any](fn func(*op, *T) (any, *bridge.Error)) handler {
	return func(o *op, raw json.RawMessage) (any, *bridge.Error) {
		args := new(T)
		if e := decode(raw, args); e != nil {
			return nil, e
		}
		return fn(o, args)
	}
}

// handle 执行一次工具调用，由管道服务端并发调用。
func (a *Agent) handle(ctx context.Context, c bridge.Call) (res any, e *bridge.Error) {
	run, known := tools[c.Tool]
	tool := c.Tool
	if !known {
		tool = "未知工具" // 客户端给的任意文字不进记录
	}
	o := &op{a: a, ctx: ctx, id: store.NewGUID(), client: c.Client, progress: c.Progress, epoch: a.currentEpoch()}
	a.calls.start(o.id, c.Client, tool)
	defer func() {
		if r := recover(); r != nil {
			log.Printf("MCP 工具 %s 出错: %T\n%s", tool, r, debug.Stack()) // 不记 r 的内容，可能含正文
			res, e = nil, internal()
		}
		rec := &CallRecord{ID: o.id, Title: o.title, Summary: o.summary, Result: "ok"}
		if e != nil {
			rec.Message, rec.Result = e.Message, "error"
			switch e.Code {
			case bridge.CodeDenied:
				rec.Result = "denied"
			case bridge.CodeConfirmTimeout:
				rec.Result = "timeout"
			case bridge.CodeOutcomeUnknown:
				rec.Result = "unknown"
			}
		}
		a.calls.finish(rec)
		a.opt.Emit("agent-call", nil)
	}()
	if _, e := a.authorize(kindRead, ""); e != nil {
		return nil, e
	}
	if !known {
		return nil, invalid("没有这个工具。")
	}
	return run(o, c.Args)
}

// decode 解析参数，拒绝未知参数。
func decode(raw json.RawMessage, dst any) *bridge.Error {
	if len(raw) == 0 || string(raw) == "null" {
		raw = json.RawMessage("{}")
	}
	var given map[string]json.RawMessage
	if json.Unmarshal(raw, &given) != nil {
		return invalid("参数必须是一个 JSON 对象。")
	}
	var names []string
	t := reflect.TypeOf(dst).Elem()
	for i := range t.NumField() {
		names = append(names, t.Field(i).Tag.Get("json"))
	}
	for k := range given {
		if !slices.Contains(names, k) {
			return invalid("有未知参数，这个工具只接受：" + strings.Join(names, "、") + "。")
		}
	}
	d := json.NewDecoder(strings.NewReader(string(raw)))
	d.DisallowUnknownFields()
	if err := d.Decode(dst); err != nil {
		var te *json.UnmarshalTypeError
		if errors.As(err, &te) && te.Field != "" {
			return invalid("参数 " + te.Field + " 的类型不对。")
		}
		return invalid("参数格式不对，请对照工具说明检查。")
	}
	return nil
}

// fail 构造一个“没有执行、也不必原样重试”的错误。
func fail(code, msg string) *bridge.Error {
	return &bridge.Error{Code: code, Message: msg, SafeToRetry: true}
}

func invalid(msg string) *bridge.Error { return fail(bridge.CodeInvalidArgument, msg+"未执行。") }

func notFound() *bridge.Error {
	return fail(bridge.CodeNotFound, "没有找到这条笔记，或它不对外开放，未执行。请用 vnote_search_notes 重新查找。")
}

func bookNotFound() *bridge.Error {
	return fail(bridge.CodeNotFound, "没有找到这个笔记本，或它不对外开放，未执行。请用 vnote_list_notebooks 查看可用的笔记本。")
}

func conflict() *bridge.Error {
	return fail(bridge.CodeConflict, "笔记内容在你读取之后已经变化，未执行。请重新读取笔记，用新的 revision 和最新内容再试。")
}

func notReady(msg string) *bridge.Error {
	return &bridge.Error{Code: bridge.CodeNotReady, Message: msg, Retryable: true, SafeToRetry: true}
}

func cancelled() *bridge.Error {
	return fail(bridge.CodeCancelled, "客户端已取消，未执行。")
}

func internal() *bridge.Error {
	return &bridge.Error{Code: bridge.CodeInternal, Message: "原子笔记内部出错。写入类操作请先重新读取笔记核对，再决定是否重试。"}
}

// toolError 把 Store 或回调的错误转成对外的错误。
func toolError(err error) *bridge.Error {
	var e *bridge.Error
	switch {
	case err == nil:
		return nil
	case errors.As(err, &e):
		return e
	case errors.Is(err, store.ErrNotFound):
		return notFound()
	case errors.Is(err, store.ErrNoBook):
		return bookNotFound()
	}
	log.Println("MCP 工具访问笔记库失败:", err)
	return internal()
}
