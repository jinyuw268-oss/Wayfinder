//go:build linux

package strictproxy

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"slices"
	"sync"
	"time"

	"wayfinder/internal/model"
	"wayfinder/internal/ports"
	"wayfinder/internal/remote/changeplan"
	"wayfinder/internal/settings"
	"wayfinder/internal/subscription"
)

type ProductPasswordBinding struct {
	Target       string   `json:"target"`
	Node         string   `json:"node"`
	Subscription string   `json:"subscription"`
	Terminals    []string `json:"terminals"`
}
type passwordStage struct {
	actor    changeplan.Actor
	previous string
	until    time.Time
}
type productPasswords struct {
	mu       sync.Mutex
	bindings map[string]ProductPasswordBinding
	stager   *changeplan.ProductCredentialStager
	pending  map[string]passwordStage
	actor    func(context.Context) (changeplan.Actor, bool)
}

func (c *ProductControls) ConfigurePasswords(box *changeplan.SealedCredentials, entries []ProductPasswordBinding, actor func(context.Context) (changeplan.Actor, bool)) error {
	if box == nil || actor == nil || len(entries) < 1 || c.passwords != nil {
		return changeplan.ErrInvalid
	}
	cfg := &productPasswords{bindings: map[string]ProductPasswordBinding{}, actor: actor, pending: map[string]passwordStage{}}
	var all []changeplan.CredentialScope
	seen := map[string]bool{}
	for _, entry := range entries {
		if c.chains[entry.Target] == "" || !productChoiceID.MatchString(entry.Node) || !productChoiceID.MatchString(entry.Subscription) || len(entry.Terminals) == 0 || seen[entry.Node] || seen[entry.Subscription] {
			return changeplan.ErrInvalid
		}
		seen[entry.Node], seen[entry.Subscription] = true, true
		cfg.bindings[entry.Target] = entry
		for _, id := range append(slices.Clone(entry.Terminals), entry.Target) {
			if id != entry.Target && c.aliases[id] == "" {
				return changeplan.ErrInvalid
			}
			all = append(all, changeplan.CredentialScope{Endpoint: entry.Target, TargetID: id, Hops: 2})
		}
	}
	stager, e := changeplan.NewProductCredentialStager(true, box, all, func(ctx context.Context, endpoint string) ([]changeplan.ProductCredentialObject, error) {
		doc, e := c.m.store.Load(ctx)
		if e != nil || doc == nil {
			return nil, changeplan.ErrUnavailable
		}
		return c.passwordGraph(ctx, doc, cfg.bindings[endpoint])
	})
	if e != nil {
		return e
	}
	cfg.stager = stager
	c.passwords = cfg
	return nil
}

// Only the predeclared final node may change. Reject shared or indirect
// references outside the complete, explicitly approved guarded graph.
func (c *ProductControls) passwordGraph(ctx context.Context, doc *settings.Document, s ProductPasswordBinding) ([]changeplan.ProductCredentialObject, error) {
	chain := c.chains[s.Target]
	if chain == "" || doc.Revision <= 0 {
		return nil, changeplan.ErrDenied
	}
	found := false
	for _, v := range doc.Chains {
		if v.ID == chain {
			if found || !v.Enabled || len(v.Hops) != 2 || v.Hops[0].Kind != model.RefNode || v.Hops[0].ID == s.Node || v.Hops[1] != (model.MemberRef{Kind: model.RefNode, ID: s.Node}) {
				return nil, changeplan.ErrDenied
			}
			found = true
		} else {
			for _, hop := range v.Hops {
				if hop.ID == s.Node || hop.ID == chain {
					return nil, changeplan.ErrDenied
				}
			}
		}
	}
	if !found {
		return nil, changeplan.ErrDenied
	}
	for _, g := range doc.Groups {
		used := func(m model.GroupMembers) bool {
			ordinary := !g.Hidden && len(g.Lanes) == 0 && (g.Type == model.GroupSelector || g.Type == model.GroupURLTest)
			if !ordinary && m.Mode == model.MembersDynamic && (len(m.SubscriptionIDs) == 0 || slices.Contains(m.SubscriptionIDs, s.Subscription)) {
				return true
			}
			return slices.ContainsFunc(m.Refs, func(r model.MemberRef) bool { return r.ID == chain || r.ID == s.Node })
		}
		if used(g.Members) {
			return nil, changeplan.ErrDenied
		}
		for _, lane := range g.Lanes {
			if used(lane.Members) {
				return nil, changeplan.ErrDenied
			}
		}
	}
	makeRow := func(id string) changeplan.ProductCredentialObject {
		return changeplan.ProductCredentialObject{TargetID: id, Hops: 2, Revision: uint64(doc.Revision), Protected: true}
	}
	rows := []changeplan.ProductCredentialObject{makeRow(s.Target)}
	for _, d := range doc.StrictDevices {
		if d.Failover != (model.StrictPairPlan{}) || d.Exit.ID == s.Node {
			return nil, changeplan.ErrDenied
		}
		if d.Exit.ID != chain {
			continue
		}
		if d.Exit.Kind != model.RefChain || d.Paused || !d.UpstreamConfirmed || c.choice(d.ID, d.Exit).RequiredHops != 2 {
			return nil, changeplan.ErrDenied
		}
		item, _, e := c.guard(ctx, d)
		if e != nil || len(item) == 0 {
			return nil, changeplan.ErrEvidence
		}
		for _, rid := range s.Terminals {
			if c.aliases[rid] == d.ID {
				rows = append(rows, makeRow(rid))
			}
		}
		if !slices.ContainsFunc(s.Terminals, func(rid string) bool { return c.aliases[rid] == d.ID }) {
			return nil, changeplan.ErrDenied
		}
	}
	if len(rows) != len(s.Terminals)+1 {
		return nil, changeplan.ErrDenied
	}
	return rows, nil
}

func (c *ProductControls) ProductCredentialInventory() changeplan.ProductCredentialInventory {
	if c.passwords == nil {
		return nil
	}
	return c.passwords.stager
}

func (c *ProductControls) StageCredential(ctx context.Context, target string, raw []byte, allow func(context.Context, string) bool) (changeplan.CredentialCandidate, error) {
	defer clear(raw)
	cfg := c.passwords
	if cfg == nil || cfg.bindings[target].Target == "" {
		return changeplan.CredentialCandidate{}, changeplan.ErrDenied
	}
	actor, ok := cfg.actor(ctx)
	if !ok {
		return changeplan.CredentialCandidate{}, changeplan.ErrDenied
	}
	out, e := cfg.stager.StageCredential(ctx, target, raw, allow)
	if e != nil {
		return out, e
	}
	var handle [32]byte
	rand.Read(handle[:])
	cfg.mu.Lock()
	defer cfg.mu.Unlock()
	now := time.Now()
	for id, v := range cfg.pending {
		if !now.Before(v.until) {
			delete(cfg.pending, id)
		}
	}
	if ctx.Err() != nil || !now.Before(out.ValidUntil) {
		return changeplan.CredentialCandidate{}, changeplan.ErrDenied
	}
	cfg.pending[out.Reference] = passwordStage{actor, hex.EncodeToString(handle[:]), out.ValidUntil}
	return out, nil
}

func (c *ProductControls) passwordBinding(ctx context.Context, in changeplan.Intent) (ProductPasswordBinding, passwordStage, error) {
	cfg := c.passwords
	if cfg == nil {
		return ProductPasswordBinding{}, passwordStage{}, changeplan.ErrOff
	}
	actor, ok := cfg.actor(ctx)
	cfg.mu.Lock()
	defer cfg.mu.Unlock()
	stage, known := cfg.pending[in.CandidateID]
	bind, exists := cfg.bindings[in.TargetID]
	if !exists || !known || !ok || actor != stage.actor || !time.Now().Before(stage.until) {
		return ProductPasswordBinding{}, passwordStage{}, changeplan.ErrDenied
	}
	return bind, stage, nil
}

func (c *ProductControls) passwordCandidate(ctx context.Context, in changeplan.Intent, doc *settings.Document, nodes []ports.NodeDefinition) (model.Subscription, []ports.NodeDefinition, error) {
	var out model.Subscription
	var updated []ports.NodeDefinition
	bind, _, e := c.passwordBinding(ctx, in)
	if e != nil {
		return out, nil, e
	}
	for _, sub := range doc.Subscriptions {
		if sub.ID == bind.Subscription {
			out = sub
			break
		}
	}
	if out.ID == "" {
		return out, nil, changeplan.ErrDenied
	}
	// The stager enforces the complete graph and the engine rechecks every
	// target against the authenticated lease before any durable activation.
	allow := func(ctx context.Context, id string) bool {
		return ctx.Err() == nil && (id == bind.Target || slices.Contains(bind.Terminals, id))
	}
	err := c.passwords.stager.UseProductCandidate(ctx, in.TargetID, in.CandidateID, in.ExpectedRevision, allow, func(raw []byte) error {
		var err error
		out, updated, err = subscription.ProductPassword(ctx, out, bind.Node, nodes, raw)
		return err
	})
	return out, updated, err
}
