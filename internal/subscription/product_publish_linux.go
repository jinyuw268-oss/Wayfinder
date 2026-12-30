//go:build linux

package subscription

import (
	"context"
	"crypto/sha256"
	"errors"
	"maps"
	"slices"
	"time"

	"wayfinder/internal/model"
	"wayfinder/internal/ports"
	"wayfinder/internal/settings"
)

var errProductData = errors.New("product subscription cannot be published")

// ProductPublish refreshes the local catalog at an exact revision. Never
// invoke the ordinary redeployment path with direct fallback.
func ProductPublish(ctx context.Context, source ports.NodeSource, revision int64, sub model.Subscription, create bool, at time.Time) (int64, error) {
	return productPublish(ctx, source, revision, sub, create, at, nil)
}

func productPublish(ctx context.Context, source ports.NodeSource, revision int64, sub model.Subscription, create bool, at time.Time, password *GuardedPassword) (int64, error) {
	svc, ok := source.(*Service)
	if !ok || svc == nil || active.Load() != svc || sub.Source != model.SourceInline || !sub.Enabled || sub.Inline == "" || revision <= 0 {
		return 0, errProductData
	}
	svc.recomputeMu.Lock()
	defer svc.recomputeMu.Unlock()
	svc.mu.Lock()
	busy := svc.applyPending || len(svc.flights) != 0
	svc.mu.Unlock()
	if busy || ctx.Err() != nil {
		return 0, errProductData
	}
	updated, e := svc.store.Update(ctx, func(doc *settings.Document) error {
		if doc.Revision != revision || ctx.Err() != nil {
			return errProductData
		}
		i := slices.IndexFunc(doc.Subscriptions, func(s model.Subscription) bool { return s.ID == sub.ID })
		var old model.Subscription
		if i >= 0 {
			old = doc.Subscriptions[i]
		}
		if (i < 0) != create || (i >= 0 && old.Name != sub.Name) {
			return errProductData
		}
		// Recompute against the very document locked by Update. Never depend on
		// the earlier remote preview for permission to modify a referenced exit.
		delta, e := ProductCompare(ctx, doc, old, sub)
		if e != nil || (password == nil && delta.Referenced != 0) {
			return errProductData
		}
		if password != nil && (create || !password.valid(ctx, doc, old, sub, delta)) {
			return errProductData
		}
		if create {
			if i >= 0 {
				return errProductData
			}
			doc.Subscriptions = append(doc.Subscriptions, sub)
		} else {
			if i < 0 || doc.Subscriptions[i].Source != model.SourceInline || !doc.Subscriptions[i].Enabled {
				return errProductData
			}
			doc.Subscriptions[i].Inline = sub.Inline
		}
		if !svc.productNamesStable(ctx, doc, sub.ID) {
			return errProductData
		}
		if password != nil && !password.Held(ctx, doc) {
			return errProductData
		}
		return ctx.Err()
	})
	if e != nil || updated == nil || updated.Revision != revision+1 {
		return 0, errProductData
	}
	durable, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	svc.recomputeLocked(durable, updated.Revision)
	if !at.IsZero() {
		svc.mu.Lock()
		st := svc.stateForLocked(sub.ID)
		st.lastAttempt, st.lastSuccess = at, at
		svc.mu.Unlock()
	}
	check, e := svc.store.Load(durable)
	if e != nil || check == nil || check.Revision != updated.Revision {
		return 0, errProductData
	}
	return updated.Revision, nil
}

type ProductFeedDelta struct {
	Added, Removed, Changed, Reordered, Referenced int
	DynamicGroups                                  int
	RemovedActive                                  bool
	SiteRoutingChanged                             bool
}

// Name assignment is global. A new item cannot silently retag an existing
// node from another subscription, even when their stable IDs are different.
// The caller serializes recompute and holds the settings transaction.
func (svc *Service) productNamesStable(ctx context.Context, doc *settings.Document, target string) bool {
	if !svc.mu.TryLock() {
		return false
	}
	if len(svc.flights) > 0 || svc.applyPending {
		svc.mu.Unlock()
		return false
	}
	sources := make([][]*linkData, len(doc.Subscriptions))
	for i, sub := range doc.Subscriptions {
		if !sub.Enabled {
			continue
		}
		if sub.ID == target {
			sources[i] = []*linkData{newLinkData([]byte(sub.Inline))}
		} else {
			sources[i] = svc.sourcesLocked(sub)
		}
	}
	existing := make(map[string]model.Node, len(svc.current))
	for _, item := range svc.current {
		existing[item.Node.ID] = item.Node
	}
	svc.mu.Unlock()
	var plans []*subPlan
	for i, sub := range doc.Subscriptions {
		if !sub.Enabled {
			continue
		}
		if ctx.Err() != nil {
			return false
		}
		plan, _ := buildPlan(sub, sources[i])
		plans = append(plans, plan)
	}
	assignDisplayNames(plans, seedNames(groupNames(doc.Groups), chainNames(doc.Chains)))
	for _, p := range plans {
		for _, it := range p.items {
			if it.state != stateKept {
				continue
			}
			if prior, ok := existing[it.id]; ok {
				if prior.SubscriptionID != p.sub.ID || prior.Name != it.display {
					return false
				}
				delete(existing, it.id)
			} else if p.sub.ID != target {
				return false
			}
		}
	}
	for _, node := range existing {
		if node.SubscriptionID != target {
			return false
		}
	}
	return ctx.Err() == nil
}

// Bind stable parser IDs as well as content. Reject duplicate names,
// unparseable definitions and changed endpoint identities.
func ProductCompare(ctx context.Context, doc *settings.Document, old, next model.Subscription) (ProductFeedDelta, error) {
	return ProductCompareWithReferences(ctx, doc, old, next, nil)
}

// ProductCompareWithReferences reports only local consumer keys to the caller
// in the same pass as the aggregate. The caller maps them to approved aliases.
// No node definitions, provider names or endpoint identifiers leave this pass.
func ProductCompareWithReferences(ctx context.Context, doc *settings.Document, old, next model.Subscription, observe func(kind, localID string)) (ProductFeedDelta, error) {
	var d ProductFeedDelta
	if ctx == nil || ctx.Err() != nil || doc == nil || next.ID == "" || next.Inline == "" || next.Source != model.SourceInline || !next.Enabled ||
		old.ID != "" && (old.ID != next.ID || old.Source != model.SourceInline || !old.Enabled) {
		return d, errProductData
	}
	read := func(s model.Subscription, order *[]string, servers map[string]bool) (map[string][32]byte, error) {
		data := map[string][32]byte{}
		if s.ID == "" {
			return data, nil
		}
		p, fail := buildPlan(s, []*linkData{newLinkData([]byte(s.Inline))})
		if len(fail) != 0 || len(p.items) == 0 || len(p.items) > 1024 {
			return nil, errProductData
		}
		seen := map[string]bool{}
		for i := range p.items {
			it := &p.items[i]
			if _, duplicate := data[it.id]; duplicate || it.rawName == "" || seen[it.rawName] || it.state != stateKept || ctx.Err() != nil {
				return nil, errProductData
			}
			seen[it.rawName] = true
			it.display = it.rawName
			n, ok := buildNodeDefinition(it, s.ID)
			if !ok || n.Endpoint {
				return nil, errProductData
			}
			data[it.id] = sha256.Sum256(n.Outbound)
			servers[n.Server] = true
			*order = append(*order, it.id)
		}
		return data, nil
	}
	var oldOrder, nextOrder []string
	oldServers, newServers := map[string]bool{}, map[string]bool{}
	before, e := read(old, &oldOrder, oldServers)
	if e != nil {
		return d, e
	}
	after, e := read(next, &nextOrder, newServers)
	if e != nil {
		return d, e
	}
	d.SiteRoutingChanged = doc.Routing.SubscriptionSitesDirect && !maps.Equal(oldServers, newServers)
	changed := map[string]bool{}
	removed := map[string]bool{}
	for id, fingerprint := range before {
		current, ok := after[id]
		if !ok {
			d.Removed++
			removed[id] = true
			changed[id] = true
		} else if current != fingerprint {
			d.Changed++
			changed[id] = true
		}
	}
	for id := range after {
		if _, ok := before[id]; !ok {
			d.Added++
			changed[id] = true
		}
	}
	// A reorder can switch the default for an automatic group even if every
	// node definition is identical. Compare only IDs retained on both sides.
	retained := slices.DeleteFunc(oldOrder, func(id string) bool { _, ok := after[id]; return !ok })
	following := slices.DeleteFunc(nextOrder, func(id string) bool { _, ok := before[id]; return !ok })
	if !slices.Equal(retained, following) {
		for i, id := range following {
			if retained[i] != id {
				d.Reordered++
				changed[id] = true
			}
		}
	}
	d.Referenced, d.DynamicGroups = observeFeedReferences(doc, next.ID, changed, observe)
	// Active paths include both configured failover nodes. A missing endpoint
	// must never be auto-replaced by an entry with a similar display name.
	d.RemovedActive = removedStrictExit(doc, removed)
	if ctx.Err() != nil {
		return ProductFeedDelta{}, errProductData
	}
	return d, nil
}

// Count each affected object once. Resolve chains and nested groups by reverse
// edges, including failover lanes and both members of a protected pair.
func removedStrictExit(doc *settings.Document, missing map[string]bool) bool {
	if len(missing) == 0 {
		return false
	}
	for _, d := range doc.StrictDevices {
		if missing[d.Failover.Primary.Node] || missing[d.Failover.Standby.Node] || d.Exit.Kind == model.RefNode && missing[d.Exit.ID] {
			return true
		}
		if d.Exit.Kind != model.RefChain {
			continue
		}
		for _, c := range doc.Chains {
			if c.ID == d.Exit.ID && slices.ContainsFunc(c.Hops, func(h model.MemberRef) bool { return h.Kind == model.RefNode && missing[h.ID] }) {
				return true
			}
		}
	}
	return false
}

// Separate implicit membership in ordinary selectors from references that
// require local or protected approval. Keep traversing implicit membership:
// a selector consumed by a chain, protected device or explicit group must
// not hide that dependency.
func productFeedReferences(doc *settings.Document, source string, ids map[string]bool) (int, int) {
	return observeFeedReferences(doc, source, ids, nil)
}

func observeFeedReferences(doc *settings.Document, source string, ids map[string]bool, observe func(kind, localID string)) (int, int) {
	if len(ids) == 0 {
		return 0, 0
	}
	implicit := map[model.MemberRef]bool{}
	reverse := map[model.MemberRef][]model.MemberRef{}
	reached := map[model.MemberRef]bool{}
	var queue []model.MemberRef
	mark := func(r model.MemberRef) {
		if !reached[r] {
			reached[r] = true
			queue = append(queue, r)
		}
	}
	for id := range ids {
		mark(model.MemberRef{Kind: model.RefNode, ID: id})
	}
	for _, c := range doc.Chains {
		ref := model.MemberRef{Kind: model.RefChain, ID: c.ID}
		for _, hop := range c.Hops {
			reverse[hop] = append(reverse[hop], ref)
		}
	}
	for _, g := range doc.Groups {
		ref := model.MemberRef{Kind: model.RefGroup, ID: g.ID}
		link := func(m model.GroupMembers) {
			if m.Mode == model.MembersDynamic && (len(m.SubscriptionIDs) == 0 || slices.Contains(m.SubscriptionIDs, source)) {
				if (g.Type == model.GroupSelector || g.Type == model.GroupURLTest) && !g.Hidden && len(g.Lanes) == 0 {
					implicit[ref] = true
				} else {
					mark(ref)
				}
			}
			for _, r := range m.Refs {
				reverse[r] = append(reverse[r], ref)
			}
		}
		link(g.Members)
		for _, lane := range g.Lanes {
			link(lane.Members)
		}
	}
	for i := 0; i < len(queue); i++ {
		for _, parent := range reverse[queue[i]] {
			mark(parent)
		}
	}
	// Explicit references win even if a group would also auto-include the
	// source. Walk all parents of the remaining implicit memberships.
	for r := range implicit {
		if reached[r] {
			delete(implicit, r)
			continue
		}
		mark(r)
	}
	for i := 0; i < len(queue); i++ {
		for _, parent := range reverse[queue[i]] {
			delete(implicit, parent)
			mark(parent)
		}
	}
	count := len(reached) - len(ids) - len(implicit)
	if observe != nil {
		for _, chain := range doc.Chains {
			if chain.Enabled && reached[model.MemberRef{Kind: model.RefChain, ID: chain.ID}] {
				observe("chain", chain.ID)
			}
		}
		for _, group := range doc.Groups {
			ref := model.MemberRef{Kind: model.RefGroup, ID: group.ID}
			if !group.Hidden && reached[ref] {
				if implicit[ref] {
					observe("dynamicGroup", group.ID)
				} else {
					observe("group", group.ID)
				}
			}
		}
	}
	for _, dev := range doc.StrictDevices {
		if reached[dev.Exit] || ids[dev.Failover.Primary.Node] || ids[dev.Failover.Standby.Node] {
			count++
			if observe != nil {
				observe("terminal", dev.ID)
			}
		}
	}
	if reached[doc.Routing.Fallback] && !implicit[doc.Routing.Fallback] {
		count++
	}
	for _, entry := range doc.Routing.Entries {
		if reached[entry.Exit] && !implicit[entry.Exit] {
			count++
		}
	}
	for _, t := range doc.Terminals {
		if t.Exit != nil && reached[*t.Exit] {
			count++
		}
	}
	for _, s := range doc.SharedServers {
		if s.Exit != nil && reached[*s.Exit] {
			count++
		}
	}
	for _, servers := range [][]settings.DNSServer{doc.DNS.NodeServers, doc.DNS.DirectServers, doc.DNS.ProxyServers} {
		for _, s := range servers {
			if s.Exit != nil && reached[*s.Exit] {
				count++
			}
		}
	}
	for _, link := range doc.ShareLinks {
		sel := link.Selection
		if sel.All || slices.Contains(sel.SubscriptionIDs, source) || slices.ContainsFunc(sel.NodeIDs, func(id string) bool { return ids[id] }) {
			count++
		}
	}
	return count, len(implicit)
}
