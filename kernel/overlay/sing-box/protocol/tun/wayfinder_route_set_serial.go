package tun

import (
	"sync"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing/common"
)

// 入口地址集合(route_address_set / route_exclude_address_set)的建立与重建串行化。
// 面板一次改写多份本地规则集时,每份都会触发一次更新回调,每次回调都把 nft 里的集合清空再分批写入;
// 几次重建交错进行时区间元素重复写入报 file exists、集合残缺。这里用一把锁把首次建立与每次重建串起来,
// 每次都按当时的全部规则集完整重建,所以最后一次的结果是完整的。

type wayfinderRouteSetState struct {
	access  sync.Mutex
	started bool // auto_redirect 已经建立:之后的规则集更新要写进 nft
	pending bool // auto_redirect 建立之前就有规则集更新:建立时按最新的规则集重算
	// onRebuilt 在锁内、auto_redirect 按规则集建立或重建入口地址集合之后依次调用,此时 routeAddressSet /
	// routeExcludeAddressSet 就是这一次用的集合(直连应答放行据此判断地址会不会进内核)。在 NewInbound 里登记。
	onRebuilt []func()
}

// wayfinderStartAutoRedirect 在锁内建立 auto_redirect(补丁 0150 接在 PostStart 里)。
func (t *Inbound) wayfinderStartAutoRedirect() error {
	state := &t.wayfinderRouteSet
	state.access.Lock()
	defer state.access.Unlock()
	if state.pending {
		t.wayfinderCollectRouteAddressSet()
		state.pending = false
	}
	err := t.autoRedirect.Start()
	if err == nil {
		state.started = true
		for _, rebuilt := range state.onRebuilt {
			rebuilt()
		}
	}
	return err
}

// wayfinderReleaseRouteAddressSet 在锁内丢掉建立时用过的集合(上游在 PostStart 末尾直接置空)。
func (t *Inbound) wayfinderReleaseRouteAddressSet() {
	state := &t.wayfinderRouteSet
	state.access.Lock()
	defer state.access.Unlock()
	t.routeAddressSet = nil
	t.routeExcludeAddressSet = nil
}

// wayfinderRebuildRouteAddressSet 处理规则集更新回调(补丁 0150 接在 updateRouteAddressSet 里):
// 同一时间只做一次重建,每次都取全部规则集当时的内容;auto_redirect 还没建立时只记下,建立时再算。
func (t *Inbound) wayfinderRebuildRouteAddressSet() {
	state := &t.wayfinderRouteSet
	state.access.Lock()
	defer state.access.Unlock()
	if !state.started {
		state.pending = true
		return
	}
	t.wayfinderCollectRouteAddressSet()
	t.autoRedirect.UpdateRouteAddressSet()
	for _, rebuilt := range state.onRebuilt {
		rebuilt()
	}
	t.routeAddressSet = nil
	t.routeExcludeAddressSet = nil
}

func (t *Inbound) wayfinderCollectRouteAddressSet() {
	t.routeAddressSet = common.FlatMap(t.routeRuleSet, adapter.RuleSet.ExtractIPSet)
	t.routeExcludeAddressSet = common.FlatMap(t.routeExcludeRuleSet, adapter.RuleSet.ExtractIPSet)
}
