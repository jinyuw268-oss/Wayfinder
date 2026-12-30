package subscription

import (
	"context"
	"slices"
	"time"

	"wayfinder/internal/model"
	"wayfinder/internal/noderate"
	"wayfinder/internal/ports"
	"wayfinder/internal/settings"
)

func (svc *Service) listSubscriptions(ctx context.Context) ([]model.SubscriptionView, error) {
	doc, err := svc.store.Load(ctx)
	if err != nil {
		return nil, err
	}
	loc, now := loadLocation(doc.Panel.TimeZone), svc.clock.Now()
	svc.mu.Lock()
	defer svc.mu.Unlock()
	out := make([]model.SubscriptionView, 0, len(doc.Subscriptions))
	for _, sub := range doc.Subscriptions {
		out = append(out, svc.viewLocked(sub, loc, now))
	}
	return out, nil
}

func (svc *Service) getSubscription(ctx context.Context, id string) (model.SubscriptionView, error) {
	doc, err := svc.store.Load(ctx)
	if err != nil {
		return model.SubscriptionView{}, err
	}
	sub, ok := findSub(doc, id)
	if !ok {
		return model.SubscriptionView{}, errSubNotFound
	}
	svc.mu.Lock()
	defer svc.mu.Unlock()
	return svc.viewLocked(sub, loadLocation(doc.Panel.TimeZone), svc.clock.Now()), nil
}

// createSubscription 新增订阅;启用的远程订阅保存后在后台立即拉取,响应里 Status.Updating 为真。
func (svc *Service) createSubscription(ctx context.Context, in model.SubscriptionInput) (model.SubscriptionView, error) {
	var created model.Subscription
	if _, err := svc.store.Update(ctx, func(doc *settings.Document) error {
		sub, verr := resolveAndValidate(in, nil, doc)
		if verr != nil {
			return verr
		}
		sub.ID = newSubscriptionID()
		doc.Subscriptions = append(doc.Subscriptions, sub)
		created = sub
		return nil
	}); err != nil {
		return model.SubscriptionView{}, err
	}
	svc.applyAfterConfigChange("subscription create")
	if created.Source == model.SourceRemote && created.Enabled {
		_, _ = svc.startFlight(created, false, "subscription create")
	}
	return svc.getSubscription(ctx, created.ID)
}

// updateSubscription 修改订阅。链接列表有变化(增、删、改、换顺序)、来源变了、或启用了一个还没有内容的
// 远程订阅时,立即在后台刷新(响应里 Status.Updating 为真);内容跟着链接走,已删链接的内容随即丢弃。
func (svc *Service) updateSubscription(ctx context.Context, id string, in model.SubscriptionInput) (model.SubscriptionView, error) {
	var before, after model.Subscription
	if _, err := svc.store.Update(ctx, func(doc *settings.Document) error {
		idx := indexOfSub(doc, id)
		if idx < 0 {
			return errSubNotFound
		}
		before = doc.Subscriptions[idx]
		sub, verr := resolveAndValidate(in, &before, doc)
		if verr != nil {
			return verr
		}
		sub.ID = before.ID
		doc.Subscriptions[idx] = sub
		after = sub
		return nil
	}); err != nil {
		return model.SubscriptionView{}, err
	}
	linksChanged := !slices.Equal(splitURLs(before.URLs), splitURLs(after.URLs))
	switch {
	case before.Source != after.Source:
		svc.dropSourceState(id)
	case linksChanged:
		svc.syncLinks(after)
	}
	svc.mu.Lock()
	noContent := svc.needsContentLocked(after)
	svc.mu.Unlock()
	refetch := after.Source == model.SourceRemote && after.Enabled &&
		(linksChanged || before.Source != after.Source || (!before.Enabled && noContent))
	svc.applyAfterConfigChange("subscription update")
	if refetch {
		_, _ = svc.startFlight(after, false, "subscription update")
	}
	return svc.getSubscription(ctx, id)
}

func (svc *Service) deleteSubscription(ctx context.Context, id string) error {
	if _, err := svc.store.Update(ctx, func(doc *settings.Document) error {
		idx := indexOfSub(doc, id)
		if idx < 0 {
			return errSubNotFound
		}
		doc.Subscriptions = slices.Delete(doc.Subscriptions, idx, idx+1)
		return nil
	}); err != nil {
		return err
	}
	svc.removeCache(id) // 进行中的刷新结束时按最新设置确认订阅已删,不会重建缓存
	svc.mu.Lock()
	delete(svc.states, id)
	svc.mu.Unlock()
	svc.applyAfterConfigChange("subscription delete")
	return nil
}

func (svc *Service) reorder(ctx context.Context, ids []string) error {
	if _, err := svc.store.Update(ctx, func(doc *settings.Document) error {
		if !isPermutation(ids, doc.Subscriptions) {
			return model.NewError(model.CodeBadRequest, "排序列表必须恰好是全部订阅的一个排列")
		}
		byID := make(map[string]model.Subscription, len(doc.Subscriptions))
		for _, s := range doc.Subscriptions {
			byID[s.ID] = s
		}
		next := make([]model.Subscription, 0, len(ids))
		for _, id := range ids {
			next = append(next, byID[id])
		}
		doc.Subscriptions = next
		return nil
	}); err != nil {
		return err
	}
	svc.applyAfterConfigChange("subscription reorder")
	return nil
}

// refreshSubscription 刷新一条订阅并等结果;同一订阅正在刷新时等同一结果。
func (svc *Service) refreshSubscription(ctx context.Context, id string) (model.RefreshResult, error) {
	doc, err := svc.store.Load(ctx)
	if err != nil {
		return model.RefreshResult{}, err
	}
	sub, ok := findSub(doc, id)
	if !ok {
		return model.RefreshResult{}, errSubNotFound
	}
	f, err := svc.startFlight(sub, false, "subscription refresh")
	if err != nil {
		return model.RefreshResult{}, err
	}
	return waitFlight(ctx, f)
}

// refreshAll 刷新全部启用的订阅,全部结束后只下发一次;期间被删掉的订阅不出现在结果里。
func (svc *Service) refreshAll(ctx context.Context) ([]model.RefreshResult, error) {
	doc, err := svc.store.Load(ctx)
	if err != nil {
		return nil, err
	}
	var flights []*flight
	for _, sub := range doc.Subscriptions {
		if !sub.Enabled {
			continue
		}
		f, err := svc.startFlight(sub, true, "subscription refresh all")
		if err != nil {
			return nil, err
		}
		flights = append(flights, f)
	}
	done := make(chan struct{})
	if !svc.goBackground(func() {
		for _, f := range flights {
			<-f.done
		}
		svc.flushApply("subscription refresh all")
		close(done)
	}) {
		return nil, errStopping
	}
	select {
	case <-done:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	results := make([]model.RefreshResult, 0, len(flights))
	for _, f := range flights {
		if f.err == nil {
			results = append(results, f.res)
		}
	}
	return results, nil
}

// importSubscription 把一段内容存成内联订阅;一条可用节点都读不出时 400。名字为空时用「本地导入」(去重)。
func (svc *Service) importSubscription(ctx context.Context, name, content string) (model.SubscriptionView, error) {
	src := newLinkData([]byte(content))
	plan, readErrs := buildPlan(model.Subscription{Source: model.SourceInline, Inline: content}, []*linkData{src})
	if plan.keptCount() == 0 {
		reason := "内容里没有可用节点"
		if len(readErrs) > 0 {
			reason = readErrs[0]
		}
		return model.SubscriptionView{}, model.NewError(model.CodeBadRequest, reason)
	}
	var created model.Subscription
	if _, err := svc.store.Update(ctx, func(doc *settings.Document) error {
		n, verr := chooseName(doc, name, "", defaultImportName)
		if verr != nil {
			return verr
		}
		created = model.Subscription{ID: newSubscriptionID(), Name: n, Source: model.SourceInline, Inline: content, Enabled: true}
		doc.Subscriptions = append(doc.Subscriptions, created)
		return nil
	}); err != nil {
		return model.SubscriptionView{}, err
	}
	svc.mu.Lock()
	svc.stateForLocked(created.ID).inline = src // 已经读过一遍,重算时直接复用
	svc.mu.Unlock()
	svc.applyAfterConfigChange("subscription import")
	return svc.getSubscription(ctx, created.ID)
}

// previewNodes 订阅节点预览。显示名与实际节点一致:按订阅顺序与排在前面的启用订阅一起命名
// (预览的订阅停用时按启用了算);测速状态取 ports.Prober 的最近结果,没有时为「未测」。
func (svc *Service) previewNodes(ctx context.Context, id string) ([]model.NodePreview, error) {
	doc, err := svc.store.Load(ctx)
	if err != nil {
		return nil, err
	}
	sub, ok := findSub(doc, id)
	if !ok {
		return nil, errSubNotFound
	}
	var subs []model.Subscription
	var sources [][]*linkData
	svc.mu.Lock()
	for _, s := range doc.Subscriptions {
		if s.Enabled || s.ID == id {
			subs = append(subs, s)
			sources = append(sources, svc.sourcesLocked(s))
		}
	}
	svc.mu.Unlock()
	var plans []*subPlan
	var target *subPlan
	for i, s := range subs {
		p, _ := buildPlan(s, sources[i])
		plans = append(plans, p)
		if s.ID == id {
			target = p
		}
	}
	assignDisplayNames(plans, seedNames(groupNames(doc.Groups), chainNames(doc.Chains)))

	var kept []string
	for _, it := range target.items {
		if it.state == stateKept {
			kept = append(kept, it.display)
		}
	}
	probes := svc.latestProbes(kept)
	out := make([]model.NodePreview, 0, len(target.items))
	for _, it := range target.items {
		node := model.Node{ID: it.id, Name: it.display, Type: it.typ, SubscriptionID: sub.ID, Probe: model.NodeProbe{Status: model.NodeUntested}}
		if it.state != stateKept {
			node.Name = prefixedName(sub.Name, it.rawName, sub.NamePrefix)
		} else if p, ok := probes[it.display]; ok && p.Status != "" {
			node.Probe = p
		}
		if it.entry != nil {
			node.UDP = it.entry.UDP
		}
		node.Rate = noderate.RateForSubscription(sub, node.Name)
		out = append(out, model.NodePreview{Node: node, State: it.state, RawName: it.rawName, Reason: it.reason})
	}
	return out, nil
}

// latestProbes 按显示名取 ports.Prober 的最近测速结果;测速模块未接线时返回空。
func (svc *Service) latestProbes(names []string) map[string]model.NodeProbe {
	if len(names) == 0 {
		return nil
	}
	p, err := ports.Lookup[ports.Prober](svc.hub)
	if err != nil {
		return nil
	}
	return p.Latest(names)
}

// applyAfterConfigChange 配置变更后重算快照、按需下发,并唤醒定时循环重排计划。
func (svc *Service) applyAfterConfigChange(reason string) {
	svc.recompute(svc.ctx)
	svc.flushApply(reason)
	svc.signalWake()
}

// viewLocked 订阅的接口视图(不含订阅地址与内联内容);节点数取最近一次重算的结果,不在这里重新识别内容。
// 调用方持有 svc.mu。
func (svc *Service) viewLocked(sub model.Subscription, loc *time.Location, now time.Time) model.SubscriptionView {
	v := model.SubscriptionView{
		ID: sub.ID, Name: sub.Name, Source: sub.Source, Enabled: sub.Enabled, AutoUpdate: sub.AutoUpdate,
		NamePrefix: sub.NamePrefix, NodeDNS: sub.NodeDNS, VerifyTLS: sub.VerifyTLS,
		RecognizeRate: sub.RecognizeRate, UserAgent: sub.UserAgent,
		Include: sub.Include, Exclude: sub.Exclude, DisabledNodes: sub.DisabledNodes,
	}
	if sub.Source == model.SourceRemote {
		urls := splitURLs(sub.URLs)
		v.URLCount, v.URLHosts = len(urls), hostList(urls)
	}
	status := model.SubscriptionStatus{NodeCount: svc.counts[sub.ID]}
	if st := svc.states[sub.ID]; st != nil {
		status.Updating = st.updating || st.queued
		status.LastError = st.lastError
		status.FailCount = st.failCount
		status.Traffic = st.traffic
		status.UsageMissing = st.usage == usageAbsent
		if !st.lastSuccess.IsZero() {
			t := st.lastSuccess.UTC()
			status.UpdatedAt = &t
		}
		if sub.Source == model.SourceRemote && sub.Enabled {
			if at, ok := refreshAt(sub.AutoUpdate, loc, st.lastSuccess, st.lastAttempt, st.failCount, svc.needsContentLocked(sub), now); ok {
				t := at.UTC()
				status.NextUpdateAt = &t
			}
		}
	}
	v.Status = status
	return v
}
