//go:build linux

package strictproxy

import (
	"context"
	"slices"
	"wayfinder/internal/model"
	"wayfinder/internal/ports"
	"wayfinder/internal/remote/changeplan"
	"wayfinder/internal/settings"
	"wayfinder/internal/subscription"
)

// ProductFeedBinding is provisioned by the owner. Chain and Terminals are
// remote aliases. Node and Subscription are local IDs and never leave this process.
type ProductFeedBinding struct {
	Target, Chain, Node, Subscription string
	Terminals                         []string
}

type guardedFeedRegistry struct {
	bindings  map[string]ProductFeedBinding
	candidate func(context.Context, changeplan.Intent) (model.Subscription, error)
}

func (b ProductFeedBinding) matches(p changeplan.Plan) bool {
	if p.Intent.Kind != changeplan.RefreshApprovedFeed || b.Target != p.Intent.TargetID || len(p.Changes) != 2+len(b.Terminals) {
		return false
	}
	ids := append([]string{b.Target, b.Chain}, b.Terminals...)
	slices.Sort(ids)
	for i, ch := range p.Changes {
		if ch.ObjectID != ids[i] || ch.Previous != "guardedFeed" || ch.Next != p.Intent.CandidateID || !ch.Protected || ch.RequiredHops != 2 || ch.Revision != p.Intent.ExpectedRevision {
			return false
		}
	}
	return true
}

// ConfigureFeeds runs once during provisioning, before any session is accepted.
func (c *ProductControls) ConfigureFeeds(list []ProductFeedBinding, candidate func(context.Context, changeplan.Intent) (model.Subscription, error)) error {
	if c == nil || c.feeds != nil || candidate == nil || len(list) == 0 || len(list) > 8 {
		return changeplan.ErrInvalid
	}
	reg := &guardedFeedRegistry{bindings: map[string]ProductFeedBinding{}, candidate: candidate}
	used := map[string]bool{}
	for _, b := range list {
		if !productChoiceID.MatchString(b.Target) || c.aliases[b.Target] != "" || c.chains[b.Target] != "" || c.chains[b.Chain] == "" ||
			!productChoiceID.MatchString(b.Node) || !productChoiceID.MatchString(b.Subscription) || reg.bindings[b.Target].Target != "" ||
			used[b.Subscription] || len(b.Terminals) < 1 || len(b.Terminals) > 8 {
			return changeplan.ErrInvalid
		}
		b.Terminals = slices.Clone(b.Terminals)
		slices.Sort(b.Terminals)
		for i, id := range b.Terminals {
			if c.aliases[id] == "" || i > 0 && b.Terminals[i-1] == id {
				return changeplan.ErrInvalid
			}
		}
		used[b.Subscription] = true
		reg.bindings[b.Target] = b
	}
	c.feeds = reg
	return nil
}

func (c *ProductControls) feedScope(ctx context.Context, in changeplan.Intent, doc *settings.Document, requireCandidate bool) (ProductFeedBinding, error) {
	var zero ProductFeedBinding
	if c.feeds == nil || in.Kind != changeplan.RefreshApprovedFeed {
		return zero, changeplan.ErrDenied
	}
	b, ok := c.feeds.bindings[in.TargetID]
	if !ok {
		return zero, changeplan.ErrDenied
	}
	bind := ProductPasswordBinding{Target: b.Chain, Node: b.Node, Subscription: b.Subscription, Terminals: b.Terminals}
	if _, e := c.passwordGraph(ctx, doc, bind); e != nil {
		return zero, e
	}
	// Recovery can still re-establish and verify the old configuration after
	// expiry or logout. Every use of the new identity needs the live stage.
	if requireCandidate {
		nodes, e := c.m.nodes.Nodes(ctx)
		if e != nil {
			return zero, changeplan.ErrUnavailable
		}
		if _, _, _, e = c.changedEndpoint(ctx, in, doc, nodes); e != nil {
			return zero, e
		}
	}
	return b, nil
}

func (c *ProductControls) changedEndpoint(ctx context.Context, in changeplan.Intent, doc *settings.Document, nodes []ports.NodeDefinition) (model.Subscription, []ports.NodeDefinition, subscription.GuardedPassword, error) {
	var g subscription.GuardedPassword
	if in.Kind == changeplan.ReplaceApprovedExit && c.passwords != nil {
		b := c.passwords.bindings[in.TargetID]
		g.Chain, g.Node = c.chains[in.TargetID], b.Node
		sub, updated, e := c.passwordCandidate(ctx, in, doc, nodes)
		return sub, updated, g, e
	}
	if in.Kind != changeplan.RefreshApprovedFeed || c.feeds == nil {
		return model.Subscription{}, nil, g, changeplan.ErrDenied
	}
	b, ok := c.feeds.bindings[in.TargetID]
	if !ok {
		return model.Subscription{}, nil, g, changeplan.ErrDenied
	}
	sub, e := c.feeds.candidate(ctx, in)
	if e != nil || sub.ID != b.Subscription {
		return model.Subscription{}, nil, g, changeplan.ErrDenied
	}
	g.Chain, g.Node = c.chains[b.Chain], b.Node
	for _, id := range b.Terminals {
		g.Devices = append(g.Devices, c.aliases[id])
	}
	g.Held = func(ctx context.Context, d *settings.Document) bool { return ctx.Err() == nil && d == doc }
	updated, e := g.FeedNodes(ctx, doc, sub, nodes)
	if e != nil {
		return model.Subscription{}, nil, g, changeplan.ErrEvidence
	}
	return sub, updated, g, nil
}
