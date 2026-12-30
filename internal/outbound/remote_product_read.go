package outbound

import (
	"context"
	"regexp"
	"slices"
	"time"

	"wayfinder/internal/model"
	"wayfinder/internal/ports"
	"wayfinder/internal/remote/producttelemetry"
	"wayfinder/internal/settings"
)

var productRouteID = regexp.MustCompile("^[A-Za-z0-9_-]{1,64}$")

// ProductRouteProbes provides only a passive, recent reading for a concrete
// currently-selected node. In particular, it must never call Submit or Probe:
// those paths can schedule rechecks and change a group's effective selection.
func ProductRouteProbes(ctx context.Context, now time.Time) ([]producttelemetry.Route, error) {
	kernel, err := ports.Use[ports.KernelController](ctx)
	if err != nil {
		return nil, producttelemetry.ErrOff
	}
	kernelConfig, ok := kernel.(ports.ProductRouteKernel)
	if !ok {
		return nil, producttelemetry.ErrOff
	}
	prober, err := ports.Use[ports.Prober](ctx)
	cache, ok := prober.(ports.ProductRouteCache)
	if err != nil || !ok {
		return nil, producttelemetry.ErrOff
	}
	return productRouteProbes(ctx, now, productRouteReads{
		status: kernel.Status, settings: loadDoc, nodes: currentNodes, selections: kernelProxies,
		generation: kernelConfig.ProductRouteGeneration, latest: cache.ProductCachedNodes,
	})
}

type productRouteReads struct {
	status     func(context.Context) (model.KernelStatus, error)
	settings   func(context.Context) (*settings.Document, error)
	nodes      func(context.Context) ([]ports.NodeDefinition, error)
	selections func(context.Context) (map[string]ports.ClashProxy, error)
	generation func(context.Context) *ports.ProductRouteGeneration
	latest     func(context.Context, *ports.ProductRouteGeneration, []string) map[string]model.NodeProbe
}

type productRouteEpoch struct {
	pid          int
	started      time.Time
	notBefore    time.Time
	lastAction   model.KernelAction
	opStarted    time.Time
	opDurationMs int
}

func routeEpoch(status model.KernelStatus, now time.Time) (productRouteEpoch, bool) {
	start := status.StartedAt
	if status.State != model.KernelRunning || status.PID <= 0 || start == nil || start.IsZero() || start.After(now) {
		return productRouteEpoch{}, false
	}
	epoch := productRouteEpoch{pid: status.PID, started: start.UTC(), notBefore: start.UTC()}
	if op := status.LastOperation; op != nil {
		// A failed/fallback or malformed operation cannot prove which route the
		// current run is using. A valid apply can also change a tag in-place.
		if !op.OK || op.FallbackToDirect || op.StartedAt.IsZero() || op.DurationMs < 0 ||
			op.DurationMs > int((time.Hour)/time.Millisecond) {
			return productRouteEpoch{}, false
		}
		done := op.StartedAt.Add(time.Duration(op.DurationMs) * time.Millisecond).UTC()
		if done.After(now) {
			return productRouteEpoch{}, false
		}
		if done.After(epoch.notBefore) {
			epoch.notBefore = done
		}
		epoch.lastAction = op.Action
		epoch.opStarted = op.StartedAt.UTC()
		epoch.opDurationMs = op.DurationMs
	}
	return epoch, true
}

type productRouteSelection struct {
	group string
	lane  string
	node  string
}

func routeSelection(group model.Group, proxies map[string]ports.ClashProxy) (productRouteSelection, bool) {
	selected, exists := proxies[group.Name]
	if !exists || selected.Now == "" || len(selected.All) > 2048 || !slices.Contains(selected.All, selected.Now) {
		return productRouteSelection{}, false
	}
	token := productRouteSelection{group: group.Name}
	switch group.Type {
	case model.GroupSelector, model.GroupURLTest:
	case model.GroupFailover:
		token.lane = selected.Now
		selected, exists = proxies[token.lane]
		if !exists || selected.Now == "" || len(selected.All) > 2048 || !slices.Contains(selected.All, selected.Now) {
			return productRouteSelection{}, false
		}
	default:
		return productRouteSelection{}, false
	}
	leaf, exists := proxies[selected.Now]
	if !exists || leaf.Now != "" || len(leaf.All) != 0 {
		return productRouteSelection{}, false
	}
	token.node = selected.Now
	return token, true
}

func productRouteProbes(ctx context.Context, now time.Time, r productRouteReads) ([]producttelemetry.Route, error) {
	if ctx.Err() != nil || now.IsZero() || r.generation == nil || r.latest == nil {
		return nil, producttelemetry.ErrOff
	}
	gen := r.generation(ctx)
	if gen == nil || gen.Ready().After(now) || !gen.SourceCurrent(ctx) {
		return nil, producttelemetry.ErrOff
	}
	status, err := r.status(ctx)
	before, ok := routeEpoch(status, now)
	if err != nil || !ok {
		return nil, producttelemetry.ErrOff
	}
	doc, err := r.settings(ctx)
	if err != nil || doc == nil || doc.Revision != gen.Revision() || len(doc.Groups) > 512 {
		return nil, producttelemetry.ErrOff
	}
	revision := doc.Revision
	nodes, err := r.nodes(ctx)
	if err != nil || len(nodes) > 10000 {
		return nil, producttelemetry.ErrOff
	}
	configured := make(map[string]int, len(nodes))
	for _, item := range nodes {
		configured[item.Node.Name]++
	}
	first, err := r.selections(ctx)
	if err != nil || len(first) > 16384 {
		return nil, producttelemetry.ErrOff
	}
	c := newCatalog(doc, nodes)
	type candidate struct {
		group   model.Group
		initial productRouteSelection
	}
	var choices []candidate
	tags := make([]string, 0, len(doc.Groups))
	used := make(map[string]bool, len(doc.Groups))
	groupIDs := make(map[string]int, len(doc.Groups))
	groupNames := make(map[string]int, len(doc.Groups))
	for _, g := range doc.Groups {
		groupIDs[g.ID]++
		groupNames[g.Name]++
	}
	for _, group := range doc.Groups {
		if ctx.Err() != nil {
			return nil, producttelemetry.ErrOff
		}
		if group.Hidden || groupIDs[group.ID] != 1 || groupNames[group.Name] != 1 || !productRouteID.MatchString(group.ID) {
			continue
		}
		sel, ok := routeSelection(group, first)
		if !ok || configured[sel.node] != 1 {
			continue
		}
		members, _, err := c.groupMembers(&group)
		if err != nil || len(members) > 2048 {
			continue
		}
		matches := 0
		for _, member := range members {
			if member.Tag == sel.node && member.Ref.Kind == model.RefNode {
				matches++
			}
		}
		if matches != 1 {
			continue
		}
		choices = append(choices, candidate{group, sel})
		if !used[sel.node] {
			used[sel.node] = true
			tags = append(tags, sel.node)
		}
	}
	if len(choices) == 0 {
		return nil, nil
	}
	probes := r.latest(ctx, gen, tags)
	type reading struct {
		candidate
		row producttelemetry.Route
	}
	rows := make([]reading, 0, len(choices))
	for _, sel := range choices {
		probe, ok := probes[sel.initial.node]
		at := probe.TestedAt
		if !ok || !alive(probe.Status) || at == nil || at.IsZero() || at.After(now) ||
			at.Before(before.notBefore) || at.Before(gen.Ready()) || at.Before(now.Add(-2*time.Minute)) ||
			probe.DelayMs <= 0 || probe.DelayMs > 120000 {
			continue
		}
		rows = append(rows, reading{sel, producttelemetry.Route{ID: sel.group.ID, Observed: at.UTC(), Latency: probe.DelayMs}})
	}
	if ctx.Err() != nil {
		return nil, producttelemetry.ErrOff
	}
	if len(rows) == 0 {
		return nil, nil
	}
	last, err := r.selections(ctx)
	if err != nil || len(last) > 16384 {
		return nil, producttelemetry.ErrOff
	}
	current, err := r.settings(ctx)
	if err != nil || current == nil || current.Revision != revision {
		return nil, producttelemetry.ErrOff
	}
	status, err = r.status(ctx)
	after, ok := routeEpoch(status, now)
	if err != nil || !ok || after != before || r.generation(ctx) != gen || !gen.SourceCurrent(ctx) ||
		r.generation(ctx) != gen || ctx.Err() != nil {
		return nil, producttelemetry.ErrOff
	}
	out := make([]producttelemetry.Route, 0, len(rows))
	for _, sample := range rows {
		// If only one group's selection moved, other groups' stable histories
		// still make useful partial evidence. No names/paths leave this bridge.
		if selected, ok := routeSelection(sample.group, last); ok && selected == sample.initial {
			out = append(out, sample.row)
		}
	}
	return out, nil
}

// ProductSelectorNodes uses the same subscription, name and rate filters as
// the generated selector. Only concrete node IDs are eligible for remote use.
func ProductSelectorNodes(doc *settings.Document, nodes []ports.NodeDefinition, group model.Group) (map[string]string, error) {
	if doc == nil || group.Type != model.GroupSelector || group.Hidden || len(group.Lanes) != 0 ||
		(group.Members.Mode != model.MembersDynamic && group.Members.Mode != model.MembersStatic) {
		return nil, producttelemetry.ErrOff
	}
	members, _, err := newCatalog(doc, nodes).members(group.Name, group.Members)
	if err != nil {
		return nil, err
	}
	out := make(map[string]string)
	for _, m := range members {
		if m.Ref.Kind == model.RefNode {
			out[m.Ref.ID] = m.Tag
		}
	}
	return out, nil
}
