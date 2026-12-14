package kconfig

import (
	"bytes"
	stdjson "encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	C "github.com/sagernet/sing-box/constant"

	"wayfinder/internal/model"
	"wayfinder/internal/ports"
)

// outboundLists 热替换覆盖的两个顶层键,下标即 planSide.items 的下标。
var outboundLists = [2]string{"endpoints", "outbounds"}

// PlanOutbounds 比较运行中的配置与新配置,得出热替换请求:
//
//   - 两份配置除 outbounds / endpoints 以外有任何不同 → full 为 true,reason 列出变了的顶层键;
//   - 一个标签在 outbounds 与 endpoints 之间移动 → full 为 true;
//   - 否则按标签比对:新增与替换(JSON 不同)放进 Endpoints / Outbounds,每项取 next 里的原文(去掉空白),
//     按依赖顺序排好(被引用的成员、default、detour 目标在前);删除的标签放进 Remove,依赖它的在前;
//   - 自身没变、但成员或 default 里有被替换的标签(原来就有、这次又发)的 selector / urltest 组也一起发,组引用组时
//     逐层传递:热替换的内核对没随请求重建、引用了被替换成员的组整单回 409(组在建立时就绑定了成员对象);
//     detour 引用不算,拨号时按名字取当前出站;
//   - 要发的 endpoint 经 detour 依赖同样要发的出站 → full 为 true:热替换的内核先建请求里的全部 endpoint、
//     再建出站,依赖排在后面即整单回 400;
//   - 两份完全相同,或只有出站的先后顺序不同 → req 为空、full 为 false(运行时出站顺序不影响行为:
//     route.final 总是写明,组成员的顺序在组自己的 JSON 里)。
//
// 解码失败返回 internal;标签缺失、重复或出站之间循环依赖返回 bad_request。
func PlanOutbounds(running, next []byte) (req ports.OutboundReplace, full bool, reason string, err error) {
	cur, err := readPlanSide(running, "运行中的内核配置")
	if err != nil {
		return ports.OutboundReplace{}, false, "", err
	}
	nxt, err := readPlanSide(next, "新的内核配置")
	if err != nil {
		return ports.OutboundReplace{}, false, "", err
	}
	changed, err := changedTopKeys(cur.top, nxt.top)
	if err != nil {
		return ports.OutboundReplace{}, false, "", err
	}
	if len(changed) > 0 {
		return ports.OutboundReplace{}, true, "出站以外的部分有变化：" + strings.Join(changed, "、"), nil
	}
	if moved := movedTags(cur, nxt); len(moved) > 0 {
		return ports.OutboundReplace{}, true, "出站在 outbounds 与 endpoints 之间移动：" + strings.Join(moved, "、"), nil
	}
	order, cycle := nxt.graph.sorted()
	if cycle != nil {
		return ports.OutboundReplace{}, false, "", model.Errorf(model.CodeBadRequest, "新的内核配置里出站之间循环依赖：%s", strings.Join(cycle, " -> "))
	}
	send := map[string]bool{}
	for _, tag := range order {
		li := nxt.listOf(tag)
		if old, ok := cur.items[li][tag]; !ok || !reflect.DeepEqual(old.obj, nxt.items[li][tag].obj) {
			send[tag] = true
		}
	}
	// order 里被依赖的在前:轮到一个组时,它引用的组已经判断过,一遍就能逐层传递。
	for _, tag := range order {
		if send[tag] || !isGroup(nxt.items[1][tag].obj) {
			continue
		}
		if slices.ContainsFunc(nxt.graph.deps[tag], func(d string) bool { return send[d] && cur.listOf(d) >= 0 }) {
			send[tag] = true
		}
	}
	for _, tag := range order {
		if !send[tag] || nxt.listOf(tag) != 0 {
			continue
		}
		for _, d := range nxt.graph.deps[tag] {
			if send[d] && nxt.listOf(d) == 1 {
				return ports.OutboundReplace{}, true, fmt.Sprintf("endpoint %q 经 detour 依赖同一次替换里的出站 %q", tag, d), nil
			}
		}
	}
	for _, tag := range order {
		if !send[tag] {
			continue
		}
		li := nxt.listOf(tag)
		it := nxt.items[li][tag]
		if li == 0 {
			req.Endpoints = append(req.Endpoints, it.raw)
		} else {
			req.Outbounds = append(req.Outbounds, it.raw)
		}
	}
	curOrder, cycle := cur.graph.sorted()
	if cycle != nil {
		return ports.OutboundReplace{}, false, "", model.Errorf(model.CodeBadRequest, "运行中的内核配置里出站之间循环依赖：%s", strings.Join(cycle, " -> "))
	}
	for i := len(curOrder) - 1; i >= 0; i-- {
		if tag := curOrder[i]; nxt.listOf(tag) < 0 {
			req.Remove = append(req.Remove, tag)
		}
	}
	return req, false, "", nil
}

type planItem struct {
	// raw 原文去掉空白。
	raw stdjson.RawMessage
	obj map[string]any
}

type planSide struct {
	top   map[string]stdjson.RawMessage
	items [2]map[string]planItem
	graph depGraph
}

// listOf 标签所在的列表下标(0 endpoints,1 outbounds);不在任何列表里返回 -1。
func (s *planSide) listOf(tag string) int {
	for i := range s.items {
		if _, ok := s.items[i][tag]; ok {
			return i
		}
	}
	return -1
}

func readPlanSide(raw []byte, which string) (*planSide, error) {
	var top map[string]stdjson.RawMessage
	if err := stdjson.Unmarshal(raw, &top); err != nil || top == nil {
		return nil, model.Errorf(model.CodeInternal, "%s无法读取：不是 JSON 对象", which)
	}
	side := &planSide{top: top, graph: newDepGraph()}
	for li, key := range outboundLists {
		side.items[li] = map[string]planItem{}
		var list []stdjson.RawMessage
		if v, ok := top[key]; ok {
			if err := stdjson.Unmarshal(v, &list); err != nil {
				return nil, model.Errorf(model.CodeInternal, "%s的 %s 无法读取：不是数组", which, key)
			}
		}
		for i, elem := range list {
			v, err := decodeValue(elem)
			obj, ok := v.(map[string]any)
			if err != nil || !ok {
				return nil, model.Errorf(model.CodeInternal, "%s的 %s[%d] 无法读取：不是 JSON 对象", which, key, i)
			}
			tag := stringAt(obj["tag"])
			if tag == "" {
				return nil, model.Errorf(model.CodeBadRequest, "%s的 %s[%d] 缺少标签", which, key, i)
			}
			if side.listOf(tag) >= 0 {
				return nil, model.Errorf(model.CodeBadRequest, "%s里出站 / endpoint 标签重复：%q", which, tag)
			}
			var buf bytes.Buffer
			if err := stdjson.Compact(&buf, elem); err != nil {
				return nil, model.Errorf(model.CodeInternal, "%s的 %s[%d] 无法读取", which, key, i)
			}
			side.items[li][tag] = planItem{raw: buf.Bytes(), obj: obj}
			side.graph.add(obj)
		}
	}
	return side, nil
}

// isGroup 报告出站是否为 selector / urltest 组;obj 为 nil(不是出站)时为 false。
func isGroup(obj map[string]any) bool {
	switch stringAt(obj["type"]) {
	case C.TypeSelector, C.TypeURLTest:
		return true
	}
	return false
}

// changedTopKeys 出站以外有变化的顶层键,按名称排序。
func changedTopKeys(a, b map[string]stdjson.RawMessage) ([]string, error) {
	keys := map[string]bool{}
	for k := range a {
		keys[k] = true
	}
	for k := range b {
		keys[k] = true
	}
	var changed []string
	for _, k := range slices.Sorted(maps.Keys(keys)) {
		if slices.Contains(outboundLists[:], k) {
			continue
		}
		ra, oka := a[k]
		rb, okb := b[k]
		if oka != okb {
			changed = append(changed, k)
			continue
		}
		va, errA := decodeValue(ra)
		vb, errB := decodeValue(rb)
		if errA != nil || errB != nil {
			return nil, model.Errorf(model.CodeInternal, "内核配置的 %s 无法读取", k)
		}
		if !reflect.DeepEqual(va, vb) {
			changed = append(changed, k)
		}
	}
	return changed, nil
}

// movedTags 在 outbounds 与 endpoints 之间换了列表的标签,按名称排序并加引号。
func movedTags(cur, nxt *planSide) []string {
	var moved []string
	for li := range cur.items {
		for tag := range cur.items[li] {
			if l := nxt.listOf(tag); l >= 0 && l != li {
				moved = append(moved, fmt.Sprintf("%q", tag))
			}
		}
	}
	slices.Sort(moved)
	return moved
}
