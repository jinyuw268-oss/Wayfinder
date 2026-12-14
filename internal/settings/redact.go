package settings

import (
	"encoding/json"
	"reflect"
)

// SecretTag 结构体标签 `wf:"secret"` 标出敏感字段。
const SecretTag = "secret"

// Redacted 抹去后的占位值;前端据此显示「已设置」而不是原文。
const Redacted = "******"

// Redact 返回 v 的深拷贝,其中带 `wf:"secret"` 的字段被抹去:非空字符串换成 Redacted,
// 字符串切片换成等长的 Redacted 切片,其他类型置零。v 须为可 JSON 编码的值,原值不变。
func Redact[T any](v T) (T, error) {
	var out T
	raw, err := json.Marshal(v)
	if err != nil {
		return out, err
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return out, err
	}
	redactValue(reflect.ValueOf(&out).Elem())
	return out, nil
}

func redactValue(v reflect.Value) {
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface:
		if !v.IsNil() {
			redactValue(v.Elem())
		}
	case reflect.Struct:
		t := v.Type()
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			if !f.IsExported() {
				continue
			}
			fv := v.Field(i)
			if f.Tag.Get("wf") == SecretTag {
				blank(fv)
				continue
			}
			redactValue(fv)
		}
	case reflect.Slice, reflect.Array:
		for i := 0; i < v.Len(); i++ {
			redactValue(v.Index(i))
		}
	case reflect.Map:
		for _, k := range v.MapKeys() {
			e := v.MapIndex(k)
			c := reflect.New(e.Type()).Elem()
			c.Set(e)
			redactValue(c)
			v.SetMapIndex(k, c)
		}
	}
}

func blank(v reflect.Value) {
	switch v.Kind() {
	case reflect.String:
		if v.String() != "" {
			v.SetString(Redacted)
		}
	case reflect.Slice:
		if v.Type().Elem().Kind() == reflect.String {
			for i := 0; i < v.Len(); i++ {
				v.Index(i).SetString(Redacted)
			}
			return
		}
		v.Set(reflect.Zero(v.Type()))
	default:
		v.Set(reflect.Zero(v.Type()))
	}
}
