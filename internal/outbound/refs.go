package outbound

import (
	"cmp"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"wayfinder/internal/model"
	"wayfinder/internal/settings"
)

var memberRefType = reflect.TypeFor[model.MemberRef]()

// sectionLabels 设置文档各部分(按字段名)的称呼;fieldLabels 部分内字段的称呼(键为 部分.字段)。
var (
	sectionLabels = map[string]string{
		"Subscriptions": "订阅",
		"Groups":        "节点组",
		"Routing":       "目标分流",
		"Terminals":     "终端策略",
		"Chains":        "链式代理",
		"SharedServers": "共享网络",
		"ShareLinks":    "订阅分享",
		"DNS":           "DNS 设置",
		"TProxy":        "透明代理设置",
		"Probe":         "测速设置",
		"Kernel":        "内核设置",
		"Panel":         "面板设置",
	}
	fieldLabels = map[string]string{
		"Routing.Entries":   "分流条目",
		"Routing.Fallback":  "目标分流的兜底出口",
		"DNS.ProxyServers":  "代理 DNS",
		"DNS.DirectServers": "直连 DNS",
		"DNS.NodeServers":   "节点专用 DNS",
	}
)

// referencesTo 用反射遍历设置文档里的全部 model.MemberRef(含 *model.ExitRef),列出引用了 target 的地方,
// 如「分流条目「Google」」「节点组「全部」」;按文档顺序,同一处只列一次。
func referencesTo(doc *settings.Document, target model.MemberRef) []string {
	var out []string
	hit := func(where string) {
		if !slices.Contains(out, where) {
			out = append(out, where)
		}
	}
	v := reflect.ValueOf(doc).Elem()
	t := v.Type()
	for i := range t.NumField() {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}
		label := cmp.Or(sectionLabels[f.Name], f.Name)
		walkRefs(v.Field(i), f.Name, label, "", target, hit)
	}
	return out
}

// walkRefs 递归查找 MemberRef。path 为字段路径(只用于查称呼),owner 为最近一层带 Name 的列表项名称。
func walkRefs(v reflect.Value, path, label, owner string, target model.MemberRef, hit func(string)) {
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface:
		if !v.IsNil() {
			walkRefs(v.Elem(), path, label, owner, target, hit)
		}
	case reflect.Struct:
		if v.Type() == memberRefType {
			if r := v.Interface().(model.MemberRef); r.Kind == target.Kind && r.ID == target.ID {
				hit(describe(label, owner))
			}
			return
		}
		if owner == "" {
			if name := v.FieldByName("Name"); name.IsValid() && name.Kind() == reflect.String {
				owner = name.String()
			}
		}
		t := v.Type()
		for i := range t.NumField() {
			f := t.Field(i)
			if !f.IsExported() {
				continue
			}
			sub := path + "." + f.Name
			walkRefs(v.Field(i), sub, cmp.Or(fieldLabels[sub], label), owner, target, hit)
		}
	case reflect.Slice, reflect.Array:
		for i := range v.Len() {
			walkRefs(v.Index(i), path, label, owner, target, hit)
		}
	case reflect.Map:
		keys := v.MapKeys()
		slices.SortFunc(keys, func(a, b reflect.Value) int { return strings.Compare(fmt.Sprint(a), fmt.Sprint(b)) })
		for _, k := range keys {
			walkRefs(v.MapIndex(k), path, label, owner, target, hit)
		}
	}
}

func describe(label, owner string) string {
	if owner == "" {
		return label
	}
	return label + "「" + owner + "」"
}

// summarize 把引用方连成一句;太多时只列前几处。
func summarize(where []string) string {
	const shown = 5
	if len(where) <= shown {
		return strings.Join(where, "、")
	}
	return strings.Join(where[:shown], "、") + fmt.Sprintf(" 等 %d 处", len(where))
}
