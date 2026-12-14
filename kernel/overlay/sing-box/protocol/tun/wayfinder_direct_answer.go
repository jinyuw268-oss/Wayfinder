package tun

import (
	"net/netip"

	"github.com/sagernet/sing-box/common/wfdirect"
	"github.com/sagernet/sing-box/option"
	E "github.com/sagernet/sing/common/exceptions"
)

// wayfinderDirectAnswerManager 是 Inbound 里直连应答放行字段的类型(补丁 0110 加的字段),免得 inbound.go 多一个导入。
type wayfinderDirectAnswerManager = wfdirect.Manager

// wayfinderSetupDirectAnswer 读 direct_answer 选项(补丁 0110 接在 NewInbound 末尾)。没配时什么都不做,
// 行为与上游相同;配了就要求同时开 auto_redirect 与 pass_mark:放行集所在的表里,本内核的链给去往其中地址的新连接
// 按位或上放行位,auto_redirect 的规则见放行位就放行。
func (t *Inbound) wayfinderSetupDirectAnswer(options option.TunInboundOptions) error {
	directAnswer := options.DirectAnswer
	if directAnswer == nil {
		return nil
	}
	if !options.AutoRedirect || options.PassMark == 0 {
		return E.New("`direct_answer` requires `auto_redirect` and `pass_mark`")
	}
	if len(directAnswer.Servers) == 0 {
		return E.New("`direct_answer.servers` is empty")
	}
	t.wayfinderDirectAnswer = wfdirect.NewManager(wfdirect.Config{
		Servers:   directAnswer.Servers,
		StatePath: directAnswer.StatePath,
		Key:       directAnswer.Key,
		PassMark:  uint32(options.PassMark),
	}, t.logger)
	// 入口名单(auto_redirect 的入口地址集合)每次建立、重建之后都把新名单交给放行集:第一次时建立放行集并按存档恢复,
	// 之后删掉已不会进内核的元素。
	t.wayfinderRouteSet.onRebuilt = append(t.wayfinderRouteSet.onRebuilt, t.wayfinderApplyDirectAnswerRoutes)
	return nil
}

// wayfinderApplyDirectAnswerRoutes 在入口地址集合的锁内调用,此时 routeAddressSet 等字段就是这一次用的集合。
func (t *Inbound) wayfinderApplyDirectAnswerRoutes() {
	includeAddress := append(append([]netip.Prefix{}, t.tunOptions.Inet4RouteAddress...), t.tunOptions.Inet6RouteAddress...)
	excludeAddress := append(append([]netip.Prefix{}, t.tunOptions.Inet4RouteExcludeAddress...), t.tunOptions.Inet6RouteExcludeAddress...)
	routes := wfdirect.NewRoutes(includeAddress, t.routeAddressSet, excludeAddress, t.routeExcludeAddressSet)
	t.wayfinderDirectAnswer.Apply(t.tunOptions.NetNs, routes)
}

// wayfinderCloseDirectAnswer 存档并删掉放行集(补丁 0110 接在 Close 开头)。
func (t *Inbound) wayfinderCloseDirectAnswer() {
	if t.wayfinderDirectAnswer == nil {
		return
	}
	if err := t.wayfinderDirectAnswer.Close(); err != nil {
		t.logger.Warn("direct answer: ", err)
	}
}
