// probe_queue 的生产接线:每个内核实例(以它的 HistoryStorage 区分)一个测速协调器,实例上下文结束时撤掉;
// 「节点是否正被 urltest 组以某条件选中」与「让用到节点的组重选」由出站管理器实现。

package urltest

import (
	"context"
	"sync"

	"github.com/sagernet/sing-box/adapter"
)

// WayfinderProbeConditioned 由 urltest 组实现:报告它测速用的地址与可接受状态码。
type WayfinderProbeConditioned interface {
	WayfinderProbeCondition() (link string, expected StatusSet)
}

var (
	wayfinderQueuesAccess sync.Mutex
	wayfinderQueues       = make(map[*HistoryStorage]*ProbeQueue)
)

// WayfinderManagerQueue 取得这个内核实例的测速协调器,没有就建一个。instanceCtx 必须是内核实例的上下文
// (不能是某个请求的上下文):测速在它上面跑,它结束时协调器随之撤掉。
func WayfinderManagerQueue(instanceCtx context.Context, history *HistoryStorage, manager adapter.OutboundManager) *ProbeQueue {
	wayfinderQueuesAccess.Lock()
	defer wayfinderQueuesAccess.Unlock()
	if queue, found := wayfinderQueues[history]; found {
		return queue
	}
	queue := NewProbeQueue(instanceCtx, history,
		WithProbeInUse(func(tag, link string, expected StatusSet) bool {
			return wayfinderInUse(manager, tag, link, expected)
		}),
		WithProbeReselect(func(tag string) { wayfinderReselect(manager, tag) }),
	)
	wayfinderQueues[history] = queue
	if instanceCtx != nil {
		context.AfterFunc(instanceCtx, func() {
			wayfinderQueuesAccess.Lock()
			if wayfinderQueues[history] == queue {
				delete(wayfinderQueues, history)
			}
			wayfinderQueuesAccess.Unlock()
		})
	}
	return queue
}

// WayfinderResolve 把一个出站解到当前实际选用的叶子标签,并给出这条选路上最内层 urltest 组的测速条件;
// 路上没有 urltest 组时沿用传入的条件。组按这个(标签, 条件)读取延迟记录来选路。
func WayfinderResolve(manager adapter.OutboundManager, detour adapter.Outbound, link string, expected StatusSet) (string, string, StatusSet) {
	tag := detour.Tag()
	for range 32 {
		if conditioned, isConditioned := detour.(WayfinderProbeConditioned); isConditioned {
			link, expected = conditioned.WayfinderProbeCondition()
		}
		group, isGroup := detour.(adapter.OutboundGroup)
		if !isGroup || manager == nil {
			break
		}
		tag = group.Now()
		next, loaded := manager.Outbound(tag)
		if !loaded {
			break
		}
		detour = next
	}
	return tag, link, expected
}

// wayfinderInUse 某节点此刻是否正被某个 urltest 组以给定条件选中。
func wayfinderInUse(manager adapter.OutboundManager, tag, link string, expected StatusSet) bool {
	if manager == nil {
		return false
	}
	for _, detour := range manager.Outbounds() {
		if _, isURLTest := detour.(adapter.URLTestGroup); !isURLTest {
			continue
		}
		resolvedTag, resolvedLink, resolvedExpected := WayfinderResolve(manager, detour, "", StatusSet{})
		if resolvedTag == tag && resolvedLink == link && resolvedExpected.String() == expected.String() {
			return true
		}
	}
	return false
}

// wayfinderReselect 让(经嵌套)包含该节点的 urltest 组按现有记录重新选路。
func wayfinderReselect(manager adapter.OutboundManager, tag string) {
	if manager == nil {
		return
	}
	for _, detour := range manager.Outbounds() {
		group, isURLTest := detour.(adapter.URLTestGroup)
		if !isURLTest {
			continue
		}
		if wayfinderGroupContains(manager, group, tag, map[string]bool{detour.Tag(): true}) {
			group.PerformUpdateCheck()
		}
	}
}

func wayfinderGroupContains(manager adapter.OutboundManager, group adapter.OutboundGroup, tag string, visited map[string]bool) bool {
	for _, memberTag := range group.All() {
		if memberTag == tag {
			return true
		}
		member, loaded := manager.Outbound(memberTag)
		if !loaded {
			continue
		}
		memberGroup, isGroup := member.(adapter.OutboundGroup)
		if !isGroup || visited[memberTag] {
			continue
		}
		visited[memberTag] = true
		if wayfinderGroupContains(manager, memberGroup, tag, visited) {
			return true
		}
	}
	return false
}
