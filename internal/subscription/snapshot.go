package subscription

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"wayfinder/internal/model"
	"wayfinder/internal/noderate"
	"wayfinder/internal/ports"
	"wayfinder/internal/subscription/format"
)

// applyTimeout 一次下发的等待上限。
const applyTimeout = 30 * time.Second

// sourcesLocked 按链接顺序取一条订阅当前的内容(内联订阅只有一份),还没有内容的链接为 nil。
// 远程订阅的内容按链接指纹查,调整顺序后仍对得上。调用方持有 svc.mu。
func (svc *Service) sourcesLocked(sub model.Subscription) []*linkData {
	st := svc.stateForLocked(sub.ID)
	if sub.Source == model.SourceInline {
		if st.inline == nil || string(st.inline.body) != sub.Inline {
			st.inline = newLinkData([]byte(sub.Inline))
		}
		return []*linkData{st.inline}
	}
	urls := splitURLs(sub.URLs)
	out := make([]*linkData, len(urls))
	for i, u := range urls {
		out[i] = st.links[linkFingerprint(u)]
	}
	return out
}

// recompute 按当前设置与内容重算全局节点快照与各订阅的节点数;快照有变化(增删、显示名或出站内容、顺序、
// 节点专用 DNS 开关、倍率)时记下待下发,返回是否变化。读设置与重算都在 recomputeMu 内串行执行,旧文档不会覆盖
// 新快照;识别内容与写出出站在 svc.mu 之外进行,不挡 Nodes() 与接口。
func (svc *Service) recompute(ctx context.Context) bool {
	svc.recomputeMu.Lock()
	defer svc.recomputeMu.Unlock()
	return svc.recomputeLocked(ctx, 0)
}

func (svc *Service) recomputeLocked(ctx context.Context, privateRevision int64) bool {
	doc, err := svc.store.Load(ctx)
	if err != nil {
		svc.logger.Warn("重算节点时读取设置失败", "err", err)
		return false
	}
	svc.mu.Lock()
	sources := make([][]*linkData, len(doc.Subscriptions))
	for i, sub := range doc.Subscriptions {
		sources[i] = svc.sourcesLocked(sub)
	}
	svc.mu.Unlock()

	counts := make(map[string]int, len(doc.Subscriptions))
	liveIDs := make(map[string]map[string]bool, len(doc.Subscriptions))
	// inlineErrs 内联订阅的读取失败原因。内联订阅的内容就在设置里,原因只取决于内容:新增、修改或经恢复备份
	// 换了内容后随重算立即写进 Status.LastError,内容改好后随即清掉,不必等手动刷新。
	inlineErrs := map[string]string{}
	var plans []*subPlan
	for i, sub := range doc.Subscriptions {
		plan, readErrs := buildPlan(sub, sources[i])
		counts[sub.ID] = plan.keptCount()
		liveIDs[sub.ID] = plan.nodeIDSet()
		if sub.Source == model.SourceInline {
			inlineErrs[sub.ID] = strings.Join(readErrs, "；")
		}
		if sub.Enabled {
			plans = append(plans, plan)
		}
	}
	assignDisplayNames(plans, seedNames(groupNames(doc.Groups), chainNames(doc.Chains)))

	h := sha256.New()
	var defs []ports.NodeDefinition
	for _, p := range plans {
		for i := range p.items {
			it := &p.items[i]
			if it.state != stateKept {
				continue
			}
			def, ok := buildNodeDefinition(it, p.sub.ID)
			if !ok {
				continue
			}
			def.Node.Rate = noderate.RateForSubscription(p.sub, def.Node.Name)
			defs = append(defs, def)
			// NodeDNS 不在出站 JSON 里,但会改变内核配置里该节点的拨号选项(domain_resolver),也要算进指纹。
			// 倍率同样不在出站里，但设了倍率上限或排除未标明的组按它挑成员，订阅的识别开关一改就变，也要算进指纹。
			fmt.Fprintf(h, "%s\x00%s\x00%t\x00%t\x00%s\x00%d\x00%s\x00%g\x00", def.Node.ID, def.Node.Name, p.sub.NodeDNS,
				def.Endpoint, def.Server, def.Port, def.Node.Rate.Status, def.Node.Rate.Value)
			h.Write(def.Outbound)
			h.Write([]byte{0x01})
		}
	}
	sig := hex.EncodeToString(h.Sum(nil))
	deps, depErr := graphDependencies(doc)

	svc.mu.Lock()
	defer svc.mu.Unlock()
	// 刷新结果里的增删以重算后的节点为基准:新增或修改内联订阅、改筛选与停用后节点已经生效,
	// 之后的刷新不再把它们算成这次刷新新增或移除的。
	for id, ids := range liveIDs {
		if st := svc.states[id]; st != nil {
			st.nodeIDs = ids
		}
	}
	for id, reason := range inlineErrs {
		if st := svc.states[id]; st != nil {
			st.lastError = reason
		}
	}
	changed := sig != svc.sig
	svc.current, svc.counts, svc.sig = defs, counts, sig
	svc.publishProductGraphLocked(deps, depErr == nil, sig)
	if changed && doc.Revision != privateRevision {
		svc.applyPending = true
	}
	return changed
}

// buildNodeDefinition 把一条保留节点写成 NodeDefinition(出站 JSON 标签为显示名)。
// 测速状态由 ports.Prober 提供,这里填「未测」,不编造结果。
func buildNodeDefinition(it *plannedItem, subID string) (ports.NodeDefinition, bool) {
	raw, err := format.Outbound(context.Background(), it.entry, it.display)
	if err != nil {
		return ports.NodeDefinition{}, false
	}
	def := ports.NodeDefinition{
		Node: model.Node{
			ID: it.id, Name: it.display, Type: it.typ, SubscriptionID: subID, UDP: it.entry.UDP,
			Probe: model.NodeProbe{Status: model.NodeUntested},
		},
		Outbound: raw,
		Endpoint: it.entry.Endpoint,
		Server:   it.entry.Server,
		Port:     it.entry.Port,
	}
	if uri, ok := format.ShareURI(it.entry, it.display); ok {
		def.ShareURI = uri
	}
	return def, true
}

// flushApply 快照有过变化、还没下发时,在后台下发一次。一批改动(如刷新全部)结束时只调一次。
func (svc *Service) flushApply(reason string) {
	svc.mu.Lock()
	pending := svc.applyPending
	svc.applyPending = false
	svc.mu.Unlock()
	if pending {
		svc.dispatchApply(reason)
	}
}

// dispatchApply 在后台把出站变化下发到内核(带超时,随服务停止取消);Applier 未接线或下发失败只记日志。
func (svc *Service) dispatchApply(reason string) {
	svc.goBackground(func() {
		applier, err := ports.Lookup[ports.Applier](svc.hub)
		if err != nil {
			svc.logger.Debug("下发接口未就绪，跳过", "reason", reason)
			return
		}
		ctx, cancel := context.WithTimeout(svc.ctx, applyTimeout)
		defer cancel()
		if _, err := applier.Apply(ctx, ports.ApplyRequest{Scope: ports.ApplyOutbounds, Reason: reason}); err != nil {
			svc.logger.Warn("出站下发失败", "reason", reason, "err", err)
		}
	})
}

// publish 经事件总线发布订阅刷新事件;总线未就绪时跳过。
func (svc *Service) publish(r model.RefreshResult) {
	bus, err := ports.Lookup[ports.Bus](svc.hub)
	if err != nil {
		return
	}
	bus.Publish(model.Event{Type: model.EventSubscriptionUpdated, At: svc.clock.Now().UTC(), Data: r})
}

func groupNames(groups []model.Group) []string {
	out := make([]string, 0, len(groups))
	for _, g := range groups {
		out = append(out, g.Name)
	}
	return out
}

func chainNames(chains []model.Chain) []string {
	out := make([]string, 0, len(chains))
	for _, c := range chains {
		out = append(out, c.Name)
	}
	return out
}
