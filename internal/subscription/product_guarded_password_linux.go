//go:build linux

package subscription

import (
	"context"
	json "encoding/json/v2"
	"reflect"
	"time"

	"wayfinder/internal/model"
	"wayfinder/internal/ports"
	"wayfinder/internal/settings"
)

// GuardedPassword is not an ordinary feed update. The strict manager
// retains its lock and verifies the persisted hold for each affected
// device at the settings commit point, on activation and rollback alike.
type GuardedPassword struct {
	Chain, Node string
	Devices     []string
	Held        func(context.Context, *settings.Document) bool
}

func (g GuardedPassword) Publish(ctx context.Context, source ports.NodeSource, revision int64, sub model.Subscription) (int64, error) {
	return productPublish(ctx, source, revision, sub, false, time.Time{}, &g)
}

// FeedNodes permits only the same single password rotation that the local
// credential transaction accepts. It reconstructs the outbound from the
// installed definition. The fetched document is never a probe configuration.
func (g GuardedPassword) FeedNodes(ctx context.Context, doc *settings.Document, next model.Subscription, nodes []ports.NodeDefinition) ([]ports.NodeDefinition, error) {
	if doc == nil || ctx.Err() != nil {
		return nil, errProductData
	}
	var old model.Subscription
	for _, s := range doc.Subscriptions {
		if s.ID == next.ID {
			if old.ID != "" {
				return nil, errProductData
			}
			old = s
		}
	}
	if old.ID == "" || len(next.Inline) > 65536 || old.AutoUpdate.Enabled {
		return nil, errProductData
	}
	delta, err := ProductCompare(ctx, doc, old, next)
	if err != nil || !g.valid(ctx, doc, old, next, delta) {
		return nil, errProductData
	}
	var value struct {
		Outbounds []map[string]any `json:"outbounds"`
	}
	if json.Unmarshal([]byte(next.Inline), &value, json.RejectUnknownMembers(true)) != nil || len(value.Outbounds) != 1 {
		return nil, errProductData
	}
	password, _ := value.Outbounds[0]["password"].(string)
	secret := []byte(password)
	defer clear(secret)
	canonical, trial, err := ProductPassword(ctx, old, g.Node, nodes, secret)
	if err != nil {
		return nil, errProductData
	}
	diff, err := ProductCompare(ctx, doc, canonical, next)
	if err != nil || diff != (ProductFeedDelta{}) || ctx.Err() != nil {
		return nil, errProductData
	}
	return trial, nil
}

func (g GuardedPassword) valid(ctx context.Context, doc *settings.Document, old, next model.Subscription, delta ProductFeedDelta) bool {
	if ctx.Err() != nil || g.Held == nil || g.Chain == "" || g.Node == "" || len(g.Devices) == 0 || len(g.Devices) > 32 || delta.Referenced != 1+len(g.Devices) || delta.Changed != 1 || delta.Reordered != 0 || delta.RemovedActive || delta.Removed != 0 || delta.Added != 0 || delta.SiteRoutingChanged {
		return false
	}
	// Prove exact coverage of all references, including explicit groups,
	// share links, terminal rules, DNS and routes counted by ProductCompare.
	found := false
	for _, c := range doc.Chains {
		if c.ID != g.Chain {
			continue
		}
		if found || !c.Enabled || len(c.Hops) != 2 || c.Hops[0].Kind != model.RefNode || c.Hops[0].ID == g.Node || c.Hops[1] != (model.MemberRef{Kind: model.RefNode, ID: g.Node}) {
			return false
		}
		found = true
	}
	if !found {
		return false
	}
	expected := map[string]bool{}
	for _, id := range g.Devices {
		if id == "" || expected[id] {
			return false
		}
		expected[id] = true
	}
	for _, d := range doc.StrictDevices {
		if d.Exit != (model.MemberRef{Kind: model.RefChain, ID: g.Chain}) {
			continue
		}
		if !expected[d.ID] || d.Paused || !d.UpstreamConfirmed || d.Failover != (model.StrictPairPlan{}) {
			return false
		}
		delete(expected, d.ID)
	}
	if len(expected) != 0 {
		return false
	}
	strip := func(sub model.Subscription) (map[string]any, string) {
		plan, errs := buildPlan(sub, []*linkData{newLinkData([]byte(sub.Inline))})
		if len(errs) != 0 || len(plan.items) != 1 || plan.items[0].id != g.Node || plan.items[0].state != stateKept {
			return nil, ""
		}
		var input struct {
			Outbounds []map[string]any `json:"outbounds"`
		}
		if json.Unmarshal([]byte(sub.Inline), &input, json.RejectUnknownMembers(true)) != nil || len(input.Outbounds) != 1 {
			return nil, ""
		}
		ob := input.Outbounds[0]
		switch ob["type"] {
		case "socks", "http", "trojan":
		default:
			return nil, ""
		}
		pass, _ := ob["password"].(string)
		delete(ob, "password")
		return ob, pass
	}
	before, a := strip(old)
	after, b := strip(next)
	old.Inline, next.Inline = "", ""
	return a != "" && b != "" && a != b && reflect.DeepEqual(old, next) && reflect.DeepEqual(before, after) && g.Held(ctx, doc)
}
