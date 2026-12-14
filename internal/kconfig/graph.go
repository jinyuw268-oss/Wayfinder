package kconfig

import (
	"slices"

	C "github.com/sagernet/sing-box/constant"
)

// depGraph 出站与 endpoint 之间的依赖:selector / urltest 的成员与 default,任何出站的 detour。
// 上游启动出站时按同样的依赖排序,成环即拒绝(adapter/outbound/manager.go)。
type depGraph struct {
	order []string
	deps  map[string][]string
}

func newDepGraph() depGraph {
	return depGraph{deps: map[string][]string{}}
}

func (g *depGraph) add(obj map[string]any) {
	tag := stringAt(obj["tag"])
	if tag == "" {
		return
	}
	if _, dup := g.deps[tag]; dup {
		return
	}
	g.order = append(g.order, tag)
	g.deps[tag] = outboundDeps(obj)
}

// outboundGraph 配置里全部 endpoint 与出站(endpoints 在前,各按原顺序)。
func outboundGraph(doc map[string]any) depGraph {
	g := newDepGraph()
	for _, key := range []string{"endpoints", "outbounds"} {
		for _, o := range objectsAt(doc[key]) {
			g.add(o)
		}
	}
	return g
}

// outboundDeps 一个出站或 endpoint 依赖的标签。
func outboundDeps(o map[string]any) []string {
	var deps []string
	switch stringAt(o["type"]) {
	case C.TypeSelector, C.TypeURLTest:
		deps = append(deps, stringsAt(o["outbounds"])...)
		if d := stringAt(o["default"]); d != "" {
			deps = append(deps, d)
		}
	}
	if d := stringAt(o["detour"]); d != "" {
		deps = append(deps, d)
	}
	return deps
}

// sorted 按依赖顺序返回全部标签:被依赖的在前,其余保持原顺序。成环时返回环上的标签(首尾相同)。
// 不在图里的依赖(如标签写错)不参与排序,由整体校验报告。
func (g depGraph) sorted() (order, cycle []string) {
	const (
		visiting = 1
		done     = 2
	)
	state := make(map[string]int, len(g.order))
	var stack []string
	var visit func(tag string) bool
	visit = func(tag string) bool {
		switch state[tag] {
		case done:
			return true
		case visiting:
			i := slices.Index(stack, tag)
			cycle = append(slices.Clone(stack[i:]), tag)
			return false
		}
		state[tag] = visiting
		stack = append(stack, tag)
		for _, d := range g.deps[tag] {
			if _, ok := g.deps[d]; ok && !visit(d) {
				return false
			}
		}
		stack = stack[:len(stack)-1]
		state[tag] = done
		order = append(order, tag)
		return true
	}
	for _, tag := range g.order {
		if !visit(tag) {
			return nil, cycle
		}
	}
	return order, nil
}
