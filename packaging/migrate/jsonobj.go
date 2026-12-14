package migrate

import (
	"bytes"
	"encoding/json"
	"math"
	"sort"
	"strconv"
	"strings"
)

// object 旧数据里的一个 JSON 对象。按需取字段,类型不符的字段按不存在处理,不报错。
type object map[string]json.RawMessage

// decodeObject 把 JSON 文本读成对象;不是对象时 ok 为 false。
func decodeObject(raw []byte) (object, bool) {
	var o object
	if err := json.Unmarshal(raw, &o); err != nil || o == nil {
		return nil, false
	}
	return o, true
}

// decodeArray 把 JSON 文本读成数组;不是数组时 ok 为 false。
func decodeArray(raw []byte) ([]json.RawMessage, bool) {
	var a []json.RawMessage
	if err := json.Unmarshal(raw, &a); err != nil || a == nil {
		return nil, false
	}
	return a, true
}

func (o object) has(k string) bool {
	_, ok := o[k]
	return ok
}

// str 取字符串字段并去掉首尾空白。
func (o object) str(k string) string {
	var s string
	if raw, ok := o[k]; ok && json.Unmarshal(raw, &s) == nil {
		return strings.TrimSpace(s)
	}
	return ""
}

func (o object) boolean(k string) (v, ok bool) {
	raw, found := o[k]
	if !found {
		return false, false
	}
	return v, json.Unmarshal(raw, &v) == nil
}

// integer 取整数字段;也接受只含整数的字符串(如 "5000")。
func (o object) integer(k string) (int64, bool) {
	raw, ok := o[k]
	if !ok {
		return 0, false
	}
	return jsonInt(raw)
}

func jsonInt(raw json.RawMessage) (int64, bool) {
	var f float64
	if json.Unmarshal(raw, &f) == nil {
		if f != math.Trunc(f) || math.Abs(f) > 1<<53 {
			return 0, false
		}
		return int64(f), true
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		n, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
		return n, err == nil
	}
	return 0, false
}

// strs 取字符串数组字段:去掉首尾空白,丢弃空串与非字符串元素。
func (o object) strs(k string) []string {
	arr, ok := o.array(k)
	if !ok {
		return nil
	}
	var out []string
	for _, raw := range arr {
		var s string
		if json.Unmarshal(raw, &s) == nil {
			if s = strings.TrimSpace(s); s != "" {
				out = append(out, s)
			}
		}
	}
	return out
}

func (o object) array(k string) ([]json.RawMessage, bool) {
	raw, ok := o[k]
	if !ok {
		return nil, false
	}
	return decodeArray(raw)
}

func (o object) obj(k string) (object, bool) {
	raw, ok := o[k]
	if !ok {
		return nil, false
	}
	return decodeObject(raw)
}

// isEmptyJSON 报告取值是否为空:null、false、0、空串、空数组、空对象。
func isEmptyJSON(raw json.RawMessage) bool {
	switch t := string(bytes.TrimSpace(raw)); t {
	case "", "null", "false", "0", `""`, "[]", "{}":
		return true
	}
	var a []json.RawMessage
	if json.Unmarshal(raw, &a) == nil {
		return len(a) == 0
	}
	var o map[string]json.RawMessage
	if json.Unmarshal(raw, &o) == nil {
		return len(o) == 0
	}
	var f float64
	if json.Unmarshal(raw, &f) == nil {
		return f == 0
	}
	return false
}

// extraFields 返回 o 里不在 known 之列、且取值不为空的字段名,按字母序。
func (o object) extraFields(known ...string) []string {
	var out []string
	for k, v := range o {
		if !contains(known, k) && !isEmptyJSON(v) {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// sortedKeys 返回对象的字段名,按字母序。
func (o object) sortedKeys() []string {
	out := make([]string, 0, len(o))
	for k := range o {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// textValue 取界面偏好条目的文本:JSON 字符串去掉引号,其余原样(去掉首尾空白)。
func textValue(v string) string {
	var s string
	if json.Unmarshal([]byte(v), &s) == nil {
		return strings.TrimSpace(s)
	}
	return strings.TrimSpace(v)
}

// boolValue 取界面偏好条目的布尔值。
func boolValue(v string) (bool, bool) {
	switch textValue(v) {
	case "true":
		return true, true
	case "false":
		return false, true
	}
	return false, false
}

// intValue 取界面偏好条目的整数值。
func intValue(v string) (int64, bool) {
	return jsonInt(json.RawMessage(strings.TrimSpace(v)))
}
