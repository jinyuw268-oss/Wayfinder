//go:build linux

package runtime

import (
	"context"
	"regexp"
	"slices"
	"time"

	"wayfinder/internal/model"
	"wayfinder/internal/outbound"
	"wayfinder/internal/ports"
	"wayfinder/internal/remote"
	"wayfinder/internal/remote/changeplan"
	"wayfinder/internal/settings"
)

type productMemberChoice struct {
	Node  string `json:"node"`
	ID    string `json:"id"`
	Label string `json:"label"`
}
type productMemberGroup struct {
	Target  string                `json:"target"`
	Members []productMemberChoice `json:"members"`
	local   string
}
type productSelector interface {
	ports.Clash
	ProductSelect(context.Context, string, string, string, func(context.Context) bool) error
}
type productMemberBackend struct {
	committed map[string]*ports.ProductRouteGeneration
	groups    map[string]productMemberGroup
	store     settings.Store
	nodes     ports.NodeSource
	kernel    ports.ProductRouteKernel
	clash     productSelector
	cache     ports.ProductRouteCache
	prober    ports.Prober
	trials    map[string]*ports.ProductRouteGeneration
}
type productSelection struct {
	generation      *ports.ProductRouteGeneration
	group, selected string
	tags            map[string]string
	members         []remote.ProductMember
}

var productMemberLabel = regexp.MustCompile(`^[\p{L}\p{N}_ .-]{1,32}$`)

func newMemberBackend(h *ports.Hub, list []productMemberGroup, routes map[string]string) (*productMemberBackend, error) {
	store, e := ports.Lookup[settings.Store](h)
	if e != nil || len(list) > 16 {
		return nil, changeplan.ErrInvalid
	}
	nodes, e := ports.Lookup[ports.NodeSource](h)
	if e != nil {
		return nil, changeplan.ErrUnavailable
	}
	k, _ := ports.Lookup[ports.KernelController](h)
	kernel, ok := k.(ports.ProductRouteKernel)
	if !ok {
		return nil, changeplan.ErrUnavailable
	}
	clash, _ := ports.Lookup[ports.Clash](h)
	selector, ok := clash.(productSelector)
	if !ok {
		return nil, changeplan.ErrUnavailable
	}
	p, _ := ports.Lookup[ports.Prober](h)
	cache, ok := p.(ports.ProductRouteCache)
	if !ok {
		return nil, changeplan.ErrUnavailable
	}
	b := &productMemberBackend{groups: map[string]productMemberGroup{}, store: store, nodes: nodes, kernel: kernel, clash: selector, cache: cache, prober: p, trials: map[string]*ports.ProductRouteGeneration{}}
	for _, g := range list {
		g.local = routes[g.Target]
		if g.local == "" || len(g.Members) < 2 || len(g.Members) > 16 || b.groups[g.Target].Target != "" {
			return nil, changeplan.ErrInvalid
		}
		ids, nodes, labels := map[string]bool{}, map[string]bool{}, map[string]bool{}
		for _, n := range g.Members {
			if !strictWriteOpaque.MatchString(n.ID) || !strictWriteOpaque.MatchString(n.Node) || n.ID == n.Node || !productMemberLabel.MatchString(n.Label) || ids[n.ID] || nodes[n.Node] || labels[n.Label] {
				return nil, changeplan.ErrInvalid
			}
			ids[n.ID], nodes[n.Node], labels[n.Label] = true, true, true
		}
		b.groups[g.Target] = g
	}
	return b, nil
}

func (b *productMemberBackend) current(ctx context.Context, g *ports.ProductRouteGeneration) bool {
	return g != nil && g.SourceCurrent(ctx) && b.kernel.ProductRouteGeneration(ctx) == g
}

func (b *productMemberBackend) read(ctx context.Context, id string, revision uint64) (productSelection, error) {
	var out productSelection
	spec := b.groups[id]
	gen := b.kernel.ProductRouteGeneration(ctx)
	if spec.Target == "" || gen == nil || gen.Revision() <= 0 || uint64(gen.Revision()) != revision || !b.current(ctx, gen) {
		return out, changeplan.ErrConflict
	}
	doc, e := b.store.Load(ctx)
	if e != nil || doc == nil || gen.Revision() != doc.Revision {
		return out, changeplan.ErrConflict
	}
	var group model.Group
	for _, g := range doc.Groups {
		if g.ID == spec.local {
			if group.ID != "" || g.Type != model.GroupSelector || g.Hidden || len(g.Lanes) != 0 || len(g.Members.Refs) > 2048 {
				return out, changeplan.ErrDenied
			}
			group = g
		}
	}
	if group.ID == "" || group.Name == "" {
		return out, changeplan.ErrDenied
	}
	if !standaloneSelector(doc, group.ID) {
		return out, changeplan.ErrDenied
	}
	for _, g := range doc.Groups {
		if g.Name == group.Name && g.ID != group.ID {
			return out, changeplan.ErrConflict
		}
	}
	catalog, e := b.nodes.Nodes(ctx)
	if e != nil || len(catalog) > 10000 {
		return out, changeplan.ErrUnavailable
	}
	eligible, e := outbound.ProductSelectorNodes(doc, catalog, group)
	if e != nil {
		return out, changeplan.ErrDenied
	}
	proxies, e := b.clash.Proxies(ctx)
	if e != nil || len(proxies) > 16384 {
		return out, changeplan.ErrUnavailable
	}
	selector := proxies[group.Name]
	if selector.Now == "" || len(selector.All) > 2048 {
		return out, changeplan.ErrConflict
	}
	out.generation, out.group, out.tags = gen, group.Name, map[string]string{}
	names := map[string]int{}
	byID := map[string]ports.NodeDefinition{}
	for _, n := range catalog {
		if _, ok := byID[n.Node.ID]; ok {
			return out, changeplan.ErrConflict
		}
		names[n.Node.Name]++
		byID[n.Node.ID] = n
	}
	for _, m := range spec.Members {
		node := byID[m.Node]
		tag := node.Node.Name
		leaf, ok := proxies[tag]
		if !ok || tag == "" || node.Endpoint || names[tag] != 1 || leaf.Now != "" || len(leaf.All) != 0 || !slices.Contains(selector.All, tag) ||
			eligible[m.Node] != tag {
			return out, changeplan.ErrDenied
		}
		out.tags[m.ID] = tag
		if tag == selector.Now {
			out.selected = m.ID
		}
		out.members = append(out.members, remote.ProductMember{ID: m.ID, Label: m.Label, Selected: tag == selector.Now})
	}
	if out.selected == "" || !b.current(ctx, gen) {
		return out, changeplan.ErrConflict
	}
	return out, nil
}
func (b *productMemberBackend) members(ctx context.Context, id string, revision uint64) ([]remote.ProductMember, error) {
	s, e := b.read(ctx, id, revision)
	return s.members, e
}

func (b *productMemberBackend) Resolve(ctx context.Context, in changeplan.Intent) ([]changeplan.Change, error) {
	if in.Kind != changeplan.SelectMember {
		return nil, changeplan.ErrDenied
	}
	s, e := b.read(ctx, in.TargetID, in.ExpectedRevision)
	if e != nil {
		return nil, e
	}
	if s.tags[in.CandidateID] == "" || in.CandidateID == s.selected {
		return nil, changeplan.ErrDenied
	}
	return []changeplan.Change{{ObjectID: in.TargetID, Revision: in.ExpectedRevision, Previous: s.selected, Next: in.CandidateID}}, nil
}

func (b *productMemberBackend) StillCurrent(ctx context.Context, p changeplan.Plan) error {
	rows, e := b.Resolve(ctx, p.Intent)
	if e != nil || !slices.Equal(rows, p.Changes) {
		return changeplan.ErrConflict
	}
	return nil
}
func (b *productMemberBackend) fresh(ctx context.Context, s productSelection, tag string) bool {
	probe := b.cache.ProductCachedNodes(ctx, s.generation, []string{tag})[tag]
	now := time.Now()
	return (probe.Status == model.NodeOK || probe.Status == model.NodeSlow) && probe.DelayMs >= 1 && probe.DelayMs <= 120000 &&
		probe.TestedAt != nil && !probe.TestedAt.Before(s.generation.Ready()) && !probe.TestedAt.After(now) &&
		now.Sub(*probe.TestedAt) <= 2*time.Minute
}

func (b *productMemberBackend) verify(ctx context.Context, p changeplan.Plan, allowProbe bool) error {
	if e := b.StillCurrent(ctx, p); e != nil {
		return e
	}
	s, e := b.read(ctx, p.Intent.TargetID, p.Intent.ExpectedRevision)
	if e != nil || s.selected != p.Changes[0].Previous {
		return changeplan.ErrConflict
	}
	if g := b.trials[p.ID]; g != nil && g != s.generation {
		return changeplan.ErrConflict
	}
	tag := s.tags[p.Intent.CandidateID]
	if !b.fresh(ctx, s, tag) {
		// Only proof-authorized application may schedule a probe. The returned
		// delay alone cannot establish the generation that performed the work.
		if !allowProbe || b.prober == nil || b.trials[p.ID] != nil {
			return changeplan.ErrEvidence
		}
		var node string
		for _, m := range b.groups[p.Intent.TargetID].Members {
			if m.ID == p.Intent.CandidateID {
				node = m.Node
			}
		}
		if node == "" || !b.current(ctx, s.generation) {
			return changeplan.ErrConflict
		}
		c, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		if _, err := b.prober.Probe(c, model.ProbeRequest{Scope: model.ProbeNode, Target: node, Priority: model.ProbeInteractive}); err != nil ||
			!b.fresh(ctx, s, tag) {
			return changeplan.ErrEvidence
		}
		if err := b.StillCurrent(ctx, p); err != nil {
			return err
		}
	}
	if !b.current(ctx, s.generation) {
		return changeplan.ErrConflict
	}
	b.trials[p.ID] = s.generation
	return nil
}
func (b *productMemberBackend) BlockProtected(context.Context, changeplan.Plan) error {
	return changeplan.ErrDenied
}
func (b *productMemberBackend) CloseOldFlows(context.Context, changeplan.Plan) error {
	return changeplan.ErrDenied
}
func (b *productMemberBackend) VerifyCandidate(ctx context.Context, p changeplan.Plan) (changeplan.Evidence, error) {
	e := b.verify(ctx, p, true)
	return changeplan.Evidence{IdentityVerified: e == nil}, e
}
func (b *productMemberBackend) VerifyTrial(ctx context.Context, p changeplan.Plan) (changeplan.Evidence, error) {
	e := b.verify(ctx, p, false)
	return changeplan.Evidence{IdentityVerified: e == nil}, e
}
func (b *productMemberBackend) ApplyOwned(ctx context.Context, p changeplan.Plan) error {
	return b.verify(ctx, p, false)
}
func (b *productMemberBackend) FinalizeOwned(ctx context.Context, p changeplan.Plan) error {
	return b.verify(ctx, p, false)
}
func (b *productMemberBackend) RestoreOwned(ctx context.Context, p changeplan.Plan) error {
	// No traffic switches before durable confirmation. Never write the
	// previous setting back over a concurrent local change.
	delete(b.trials, p.ID)
	return b.StillCurrent(ctx, p)
}
func (b *productMemberBackend) CommitEffective(ctx context.Context, p changeplan.Plan) bool {
	if b.committed[p.ID] == nil {
		return false
	}
	s, e := b.read(ctx, p.Intent.TargetID, p.Intent.ExpectedRevision)
	return e == nil && s.selected == p.Intent.CandidateID && s.generation == b.committed[p.ID]
}
func (b *productMemberBackend) AfterDurableCommit(ctx context.Context, p changeplan.Plan) error {
	if b.CommitEffective(ctx, p) {
		return nil
	}
	gen := b.trials[p.ID]
	if gen == nil || b.verify(ctx, p, false) != nil {
		return changeplan.ErrLocal
	}
	defer delete(b.trials, p.ID)
	s, e := b.read(ctx, p.Intent.TargetID, p.Intent.ExpectedRevision)
	if e != nil || s.selected != p.Changes[0].Previous || gen != s.generation {
		return changeplan.ErrConflict
	}
	current := func(c context.Context) bool { return b.current(c, gen) }
	e = b.clash.ProductSelect(ctx, s.group, s.tags[s.selected], s.tags[p.Intent.CandidateID], current)
	if e != nil || !current(ctx) {
		return changeplan.ErrLocal
	}
	if b.committed == nil || len(b.committed) >= 128 {
		b.committed = make(map[string]*ports.ProductRouteGeneration)
	}
	b.committed[p.ID] = gen
	if !b.CommitEffective(ctx, p) {
		delete(b.committed, p.ID)
		return changeplan.ErrLocal
	}
	return nil
}

// A selector referenced through another group can itself be a chain hop.
// Walk parent edges once, including manual and automatic failover lanes.
func standaloneSelector(doc *settings.Document, id string) bool {
	parents := make(map[string][]string)
	for _, group := range doc.Groups {
		add := func(m model.GroupMembers) {
			for _, r := range m.Refs {
				if r.Kind == model.RefGroup {
					parents[r.ID] = append(parents[r.ID], group.ID)
				}
			}
		}
		add(group.Members)
		for _, lane := range group.Lanes {
			add(lane.Members)
		}
	}
	seen := map[string]bool{id: true}
	queue := []string{id}
	for len(queue) > 0 {
		here := queue[0]
		queue = queue[1:]
		for _, p := range parents[here] {
			if !seen[p] {
				seen[p] = true
				queue = append(queue, p)
			}
		}
	}
	for _, d := range doc.StrictDevices {
		if seen[d.Exit.ID] {
			return false
		}
	}
	for _, chain := range doc.Chains {
		for _, hop := range chain.Hops {
			if seen[hop.ID] {
				return false
			}
		}
	}
	return true
}
