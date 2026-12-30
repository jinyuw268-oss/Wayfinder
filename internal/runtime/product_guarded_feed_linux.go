//go:build linux

package runtime

import (
	"context"
	"log/slog"
	"slices"
	"strings"
	"time"
	"wayfinder/internal/model"
	"wayfinder/internal/remote"
	"wayfinder/internal/remote/changeplan"
	"wayfinder/internal/remote/readpreview"
	"wayfinder/internal/strictproxy"
	"wayfinder/internal/subscription"
)

type productFeedGuard struct {
	Chain     string   `json:"chain"`
	Node      string   `json:"node"`
	Terminals []string `json:"terminals"`
}

func (o *productOperations) ProductFeedSource(id string) bool {
	return o.feeds != nil && o.feeds.sources[id].Target != ""
}

func (b *productFeedBackend) includes(id string) bool {
	for _, scope := range b.scopes {
		for _, r := range scope {
			if r.ID == id {
				return true
			}
		}
	}
	return false
}

func (o *productOperations) bindFeeds(c *productSessionConfig) error {
	b := o.feeds
	b.reads = nil
	for _, r := range c.Reads {
		if r.Action == readpreview.ListRoutes || r.Action == readpreview.ListTerminals {
			b.reads = append(b.reads, readpreview.ApprovedObject(r))
		}
	}
	var bindings []strictproxy.ProductFeedBinding
	for id, s := range b.sources {
		g := s.Guard
		if g == nil {
			continue
		}
		if o.controls == nil || o.chains[g.Chain] == "" || len(g.Terminals) == 0 || len(g.Terminals) > 8 {
			return changeplan.ErrDenied
		}
		seen := map[string]bool{id: true}
		var rows []remote.ProductFeedImpact
		for _, rid := range append([]string{g.Chain}, g.Terminals...) {
			if seen[rid] {
				return changeplan.ErrInvalid
			}
			seen[rid] = true
			kind, action, local := "terminal", readpreview.ListTerminals, o.devices[rid]
			if rid == g.Chain {
				kind, action, local = "chain", readpreview.ListRoutes, o.chains[rid]
			}
			var alias string
			for _, r := range c.Reads {
				if r.Action == action && r.RemoteID == rid && r.LocalID == local {
					alias = r.Label
				}
			}
			if local == "" || alias == "" || strings.ContainsAny(alias, "@:/\\?#") {
				return changeplan.ErrDenied
			}
			for _, r := range rows {
				if r.Alias == alias {
					return changeplan.ErrInvalid
				}
			}
			rows = append(rows, remote.ProductFeedImpact{ID: rid, Kind: kind, Alias: alias})
		}
		slices.SortFunc(rows, func(a, b remote.ProductFeedImpact) int { return strings.Compare(a.ID, b.ID) })
		b.scopes[id] = rows
		bindings = append(bindings, strictproxy.ProductFeedBinding{Target: id, Chain: g.Chain, Node: g.Node, Terminals: g.Terminals, Subscription: s.local})
	}
	if len(bindings) == 0 {
		return nil
	}
	return o.controls.ConfigureFeeds(bindings, b.protectedCandidate)
}

// Use the same action-specific mapping as catalog reads. Approval to read a
// terminal never supplies a label for a chain with a matching local key.
func (b *productFeedBackend) approvedFeedConsumer(kind, local string) (remote.ProductFeedImpact, bool) {
	var action readpreview.Action
	switch kind {
	case "terminal":
		action = readpreview.ListTerminals
	case "group", "dynamicGroup", "chain":
		action = readpreview.ListRoutes
	default:
		return remote.ProductFeedImpact{}, false
	}
	for _, r := range b.reads {
		if r.Action == action && r.LocalID == local {
			return remote.ProductFeedImpact{ID: r.RemoteID, Kind: kind, Alias: r.Label}, true
		}
	}
	return remote.ProductFeedImpact{}, false
}

func (b *productFeedBackend) record(id, result string) { b.recordResult(id, result, "") }
func (b *productFeedBackend) recordResult(id, result, reason string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || b.history == nil || b.sources[id].Target == "" {
		return
	}
	now := time.Now().UTC()
	rows := b.history[id]
	if len(rows) > 0 && !now.After(rows[0].At) {
		return
	}
	if len(rows) > 7 {
		rows = rows[:7]
	}
	b.history[id] = append([]remote.ProductFeedEvent{{At: now, Result: result, Reason: reason}}, rows...)
	if !b.saveHistory() {
		slog.Warn("subscription history save failed")
	}
}
func (b *productFeedBackend) events(id string, at time.Time) []remote.ProductFeedEvent {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil
	}
	var history []remote.ProductFeedEvent
	for _, r := range b.history[id] {
		if !r.At.After(at) {
			history = append(history, r)
		}
	}
	return history
}

func rotationOnly(d subscription.ProductFeedDelta, impact int) bool {
	return impact >= 2 && impact <= 9 && d.Referenced == impact && d.Changed == 1 && d.Reordered == 0 && d.Removed == 0 && d.Added == 0 && !d.SiteRoutingChanged && !d.RemovedActive
}
func (b *productFeedBackend) isGuarded(in changeplan.Intent) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	r, ok := b.entries[in.CandidateID]
	return ok && !b.closed && len(r.impact) > 0 && r.target == in.TargetID
}
func (b *productFeedBackend) protectedCandidate(ctx context.Context, in changeplan.Intent) (model.Subscription, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	_, sub, e := b.candidate(ctx, in, true)
	return sub, e
}

// Do not hold the feed lock across manager calls. The manager checks current
// identities, all consumers and guard ownership, and then reads the stage again.
func (o *productOperations) prepareFeed(ctx context.Context, id string, allow func(context.Context, string) bool) (changeplan.FeedRefreshCandidate, error) {
	b := o.feeds
	if !o.ProductFeedSource(id) || allow == nil || !allow(ctx, id) {
		return changeplan.FeedRefreshCandidate{}, changeplan.ErrDenied
	}
	out, e := b.StageApprovedFeed(ctx, id, allow)
	if e != nil {
		if ctx.Err() == nil && allow(ctx, id) {
			if reason := remote.ProductFeedFailure(e); reason != "" {
				b.recordResult(id, "keptPrevious", reason)
			}
		}
		return out, e
	}
	b.record(id, "staged")
	return o.reviewFeed(ctx, id, out, allow)
}

func (o *productOperations) reviewFeed(ctx context.Context, id string, out changeplan.FeedRefreshCandidate, allow func(context.Context, string) bool) (changeplan.FeedRefreshCandidate, error) {
	b := o.feeds
	actor, auth := remote.ProductActor(ctx)
	if !auth || !allow(ctx, id) {
		return changeplan.FeedRefreshCandidate{}, changeplan.ErrDenied
	}
	scope := b.scopes[id]
	if o.controls == nil || len(scope) == 0 {
		return out, nil
	}
	for _, item := range scope {
		if !allow(ctx, item.ID) {
			return out, nil
		}
	}
	b.mu.Lock()
	r, ok := b.entries[out.Reference]
	if !ok || b.closed || r.actor != actor || r.create || r.replacement != nil || !rotationOnly(r.delta, len(scope)) {
		b.mu.Unlock()
		return out, nil
	}
	r.impact = slices.Clone(scope)
	b.entries[out.Reference] = r
	b.mu.Unlock()
	in := changeplan.Intent{Kind: changeplan.RefreshApprovedFeed, TargetID: id, CandidateID: out.Reference, ExpectedRevision: out.Revision}
	rows, e := o.controls.Resolve(ctx, in)
	ids := []string{id}
	for _, x := range scope {
		ids = append(ids, x.ID)
	}
	slices.Sort(ids)
	verified := e == nil && len(rows) == len(ids)
	for i, v := range ids {
		if !verified || rows[i].ObjectID != v || !allow(ctx, v) {
			verified = false
			break
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	current, ok := b.entries[out.Reference]
	if !ok || b.closed || current.actor != actor || ctx.Err() != nil {
		return changeplan.FeedRefreshCandidate{}, changeplan.ErrDenied
	}
	if !verified {
		current.impact = nil
	} else {
		out.Targets = ids
		current.candidate.Targets = slices.Clone(ids)
	}
	b.entries[out.Reference] = current
	return out, nil
}

// Never choose a weaker backend when a protected candidate has expired.
// Recovery of the old held route only needs the persisted, exact plan.
func (o *productOperations) planAdapter(p changeplan.Plan) operationAdapter {
	if p.Intent.Kind == changeplan.RefreshApprovedFeed && (len(p.Changes) > 1 || len(p.Changes) == 1 && p.Changes[0].Protected) {
		if o.controls == nil || !o.ProductFeedSource(p.Intent.TargetID) || len(o.feeds.scopes[p.Intent.TargetID]) == 0 {
			return nil
		}
		return o.controls
	}
	return o.adapter(p.Intent.Kind, p.Intent.TargetID)
}
