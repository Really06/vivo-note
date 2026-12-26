package vivo

// 服务端响应里大量字段为 null，数字与字符串也会混用，这里做宽松解码。

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strconv"
	"strings"
)

// decodeObj 按 json 标签填充 dst 指向的结构体里的字符串和数字字段，其它类型的字段忽略。
// null 保持零值；数字与字符串按目标类型互转。
func decodeObj(raw []byte, dst any) error {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return errFormat
	}
	v := reflect.ValueOf(dst).Elem()
	for i := range v.NumField() {
		name, _, _ := strings.Cut(v.Type().Field(i).Tag.Get("json"), ",")
		val, ok := m[name]
		if !ok || string(val) == "null" {
			continue
		}
		switch f := v.Field(i); f.Kind() {
		case reflect.String:
			f.SetString(rawText(val))
		case reflect.Int, reflect.Int64:
			n, err := rawInt(val)
			if err != nil {
				return fmt.Errorf("字段 %s 不是数字", name)
			}
			f.SetInt(n)
		case reflect.Float64:
			s := rawText(val)
			if s == "" {
				continue
			}
			n, err := strconv.ParseFloat(s, 64)
			if err != nil {
				return fmt.Errorf("字段 %s 不是数字", name)
			}
			f.SetFloat(n)
		} // 列表字段由调用方用 decodeList 另行解码，这里跳过
	}
	return nil
}

// rawText 返回字符串的内容；数字等其它值返回原文。
func rawText(raw json.RawMessage) string {
	var s string
	if len(raw) > 0 && raw[0] == '"' && json.Unmarshal(raw, &s) == nil {
		return s
	}
	return string(raw)
}

func rawInt(raw json.RawMessage) (int64, error) {
	switch s := rawText(raw); s {
	case "", "null", "false":
		return 0, nil
	case "true":
		return 1, nil
	default:
		if n, err := strconv.ParseInt(s, 10, 64); err == nil {
			return n, nil
		}
		f, err := strconv.ParseFloat(s, 64)
		return int64(f), err
	}
}

func decodeList[T any](raws []json.RawMessage) ([]T, error) {
	var out []T
	for _, raw := range raws {
		if string(raw) == "null" {
			continue
		}
		var v T
		if err := decodeObj(raw, &v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

// wireGroup 是响应里按对象类型分组的数组。
type wireGroup struct {
	NoteBooks []json.RawMessage `json:"noteBooks"`
	Notes     []json.RawMessage `json:"notes"`
	Resources []json.RawMessage `json:"resources"`
}

// guids 接受元素为字符串或带 guid 的对象。
func guids(raws []json.RawMessage) []string {
	var out []string
	for _, raw := range raws {
		var id string
		var obj struct {
			GUID json.RawMessage `json:"guid"`
		}
		switch {
		case string(raw) == "null":
		case len(raw) > 0 && raw[0] == '{':
			if json.Unmarshal(raw, &obj) == nil && string(obj.GUID) != "null" {
				id = rawText(obj.GUID)
			}
		default:
			id = rawText(raw)
		}
		if id != "" {
			out = append(out, id)
		}
	}
	return out
}

func (g wireGroup) guidSet() GuidSet {
	return GuidSet{NoteBooks: guids(g.NoteBooks), Notes: guids(g.Notes), Resources: guids(g.Resources)}
}

func decodeSyncChunk(data []byte) (*SyncChunk, error) {
	var w struct {
		wireGroup
		Delete wireGroup `json:"delete"`
		Remove wireGroup `json:"remove"`
	}
	if err := json.Unmarshal(data, &w); err != nil {
		return nil, errFormat
	}
	// updateCount 缺失说明响应不对，不能当作空的一页。
	c := &SyncChunk{UpdateCount: -1}
	// 切片字段被 decodeObj 忽略，这里只填 updateCount / chunkHighUsn。
	err := decodeObj(data, c)
	if err == nil && c.UpdateCount < 0 {
		err = errFormat
	}
	if err == nil {
		c.NoteBooks, err = decodeList[NoteBook](w.NoteBooks)
	}
	if err == nil {
		c.Notes, err = decodeList[Note](w.Notes)
	}
	if err == nil {
		c.Resources, err = decodeList[Resource](w.Resources)
	}
	if err != nil {
		return nil, err
	}
	c.DeletedGUIDs, c.RemovedGUIDs = w.Delete.guidSet(), w.Remove.guidSet()
	return c, nil
}
