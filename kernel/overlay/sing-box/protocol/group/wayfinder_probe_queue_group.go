// probe_queue 的组测速部分(补丁 0020 接入):urltest 组的每一轮测速都经内核实例共用的测速协调器排队,固定数目的工作协程
// 依次取成员,不为每个成员各开协程;同一组同一时刻只有一轮,期间进来的调用等这一轮测完并拿到同一份结果;
// 组选路读取本组测速条件(地址 + 可接受状态码)下的记录,别的条件下的测速不影响本组。

package group

import (
	"context"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/common/urltest"
	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/log"
	"github.com/sagernet/sing/common"
	E "github.com/sagernet/sing/common/exceptions"
)

// URLTestRound 供内核管理接口的组测速:以 priority 跑(或加入)本组的一轮,memberTimeout 为每个成员的超时
// (从拿到名额起算,0 为默认);started 表示这一轮由本次调用发起。
func (s *URLTest) URLTestRound(ctx context.Context, priority urltest.ProbePriority, memberTimeout time.Duration) (map[string]uint16, bool, error) {
	if s.group == nil {
		return nil, false, E.New("outbound group not started: ", s.Tag())
	}
	return s.group.urlTestRound(ctx, true, priority, memberTimeout)
}

// WayfinderProbeCondition 本组测速用的地址与可接受状态码(实现 urltest.WayfinderProbeConditioned)。
func (s *URLTest) WayfinderProbeCondition() (string, urltest.StatusSet) {
	if s.group == nil {
		return s.link, urltest.StatusSet{}
	}
	return s.group.wayfinderCondition()
}

// wayfinderMemberHistory 组选路用的记录:成员(可能是组)当前选中的节点在相应测速条件下的延迟;没有记录时为 nil。
func (g *URLTestGroup) wayfinderMemberHistory(detour adapter.Outbound) *adapter.URLTestHistory {
	link, expected := g.wayfinderCondition()
	tag, link, expected := urltest.WayfinderResolve(g.outbound, detour, link, expected)
	delay, found := g.queue.Delay(tag, link, expected)
	if !found {
		return nil
	}
	return &adapter.URLTestHistory{Delay: delay}
}

type wayfinderRoundChainKey struct{}

// urlTestRound 跑(或加入)本组的一轮测速。轮次在组的实例上下文上跑完,调用方的 ctx 只管等待;
// 嵌套的 urltest 组经上下文带上已在测的祖先,遇到环时跳过,不会互相等待。
func (g *URLTestGroup) urlTestRound(ctx context.Context, force bool, priority urltest.ProbePriority, memberTimeout time.Duration) (map[string]uint16, bool, error) {
	chain, _ := ctx.Value(wayfinderRoundChainKey{}).([]*URLTestGroup)
	if slices.Contains(chain, g) {
		return map[string]uint16{}, false, nil
	}
	return g.roundGate.Run(ctx, priority, func(level func() urltest.ProbePriority) map[string]uint16 {
		roundCtx := context.WithValue(g.ctx, wayfinderRoundChainKey{}, append(slices.Clone(chain), g))
		link, expected := g.wayfinderCondition()
		result := wayfinderProbeMembers(roundCtx, g.queue, g.outbound, g.logger, g.outbounds, link, expected, g.interval, force, level, memberTimeout)
		g.performUpdateCheck()
		return result
	})
}

// URLTestOutboundsWith 在给定条件下测一组出站(selector 等没有自己测速循环的组用),成员经 queue 以 priority 排队;
// ctx 结束后不再提交新成员,已提交的照常测完。返回成员标签 → 延迟,其中的组给出其当前选中节点的延迟。
func URLTestOutboundsWith(ctx context.Context, queue *urltest.ProbeQueue, outboundManager adapter.OutboundManager, logger log.Logger, outbounds []adapter.Outbound, link string, expected urltest.StatusSet, interval time.Duration, force bool, priority urltest.ProbePriority, memberTimeout time.Duration) map[string]uint16 {
	return wayfinderProbeMembers(ctx, queue, outboundManager, logger, outbounds, link, expected, interval, force, func() urltest.ProbePriority { return priority }, memberTimeout)
}

func wayfinderProbeMembers(ctx context.Context, queue *urltest.ProbeQueue, outboundManager adapter.OutboundManager, logger log.Logger, outbounds []adapter.Outbound, link string, expected urltest.StatusSet, interval time.Duration, force bool, level func() urltest.ProbePriority, memberTimeout time.Duration) map[string]uint16 {
	if memberTimeout <= 0 {
		memberTimeout = C.TCPTimeout
	}
	leaves, nested, groups := wayfinderFlatten(outboundManager, outbounds)
	tasks := make([]adapter.Outbound, 0, len(leaves)+len(nested))
	tasks = append(tasks, leaves...)
	for _, member := range nested {
		tasks = append(tasks, member)
	}

	var access sync.Mutex
	result := make(map[string]uint16)
	feed := make(chan adapter.Outbound)
	var workers sync.WaitGroup
	for range min(max(queue.Limit(), 1), len(tasks)) {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for member := range feed {
				if nestedGroup, isNested := member.(*URLTest); isNested {
					nestedResult, _, _ := nestedGroup.group.urlTestRound(ctx, force, level(), memberTimeout)
					access.Lock()
					maps.Copy(result, nestedResult)
					access.Unlock()
					continue
				}
				tag := member.Tag()
				if !force && queue.Fresh(tag, link, expected, interval) {
					continue
				}
				probe := queue.Submit(ctx, level(), urltest.ProbeTarget{
					Tag:      tag,
					Link:     link,
					Expected: expected,
					Timeout:  memberTimeout,
					Dial: func(probeCtx context.Context) urltest.ProbeResult {
						return urltest.ProbeOutbound(probeCtx, member, link, expected)
					},
				})
				if probe.Err != nil {
					logger.Debug("outbound ", tag, " unavailable: ", probe.Err)
					continue
				}
				logger.Debug("outbound ", tag, " available: ", probe.Delay, "ms")
				access.Lock()
				result[tag] = probe.Delay
				access.Unlock()
			}
		}()
	}
	for _, member := range tasks {
		if ctx.Err() != nil {
			break
		}
		feed <- member
	}
	close(feed)
	workers.Wait()

	for _, outboundGroup := range groups {
		tag, groupLink, groupExpected := urltest.WayfinderResolve(outboundManager, outboundGroup, link, expected)
		if delay, found := queue.Delay(tag, groupLink, groupExpected); found {
			result[outboundGroup.Tag()] = delay
		}
	}
	return result
}

// wayfinderFlatten 把一组出站摊平(按标签去重):叶子节点、已启动的嵌套 urltest 组(各跑自己的一轮),以及遇到的全部组
// (结果里给出它们当前选中节点的延迟);selector 等其余组按成员展开。
func wayfinderFlatten(outboundManager adapter.OutboundManager, outbounds []adapter.Outbound) ([]adapter.Outbound, []*URLTest, []adapter.Outbound) {
	var (
		leaves []adapter.Outbound
		nested []*URLTest
		groups []adapter.Outbound
	)
	seen := make(map[string]bool)
	var walk func(list []adapter.Outbound)
	walk = func(list []adapter.Outbound) {
		for _, detour := range list {
			if seen[detour.Tag()] {
				continue
			}
			seen[detour.Tag()] = true
			switch member := detour.(type) {
			case *URLTest:
				groups = append(groups, member)
				if member.group != nil {
					nested = append(nested, member)
				}
			case adapter.OutboundGroup:
				groups = append(groups, member)
				walk(common.FilterNotNil(common.Map(member.All(), func(tag string) adapter.Outbound {
					child, _ := outboundManager.Outbound(tag)
					return child
				})))
			default:
				leaves = append(leaves, detour)
			}
		}
	}
	walk(outbounds)
	return leaves, nested, groups
}
