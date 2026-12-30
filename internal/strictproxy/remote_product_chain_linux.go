//go:build linux

package strictproxy

import (
	"slices"

	"wayfinder/internal/model"
	"wayfinder/internal/remote/changeplan"
	"wayfinder/internal/settings"
)

// ProductChainChoice is a complete pair approved by the local owner. Only
// the opaque option ID crosses the wire, never an address or outbound body.
type ProductChainChoice struct{ Target, ID, First, Last string }

func (c *ProductControls) ConfigureChainChoices(list []ProductChainChoice) error {
	if c.edits != nil || len(list) == 0 || len(list) > 256 {
		return changeplan.ErrInvalid
	}
	edits := make(map[string]map[string][]model.MemberRef)
	for _, v := range list {
		if v.ID == "test" || c.chains[v.Target] == "" || !productChoiceID.MatchString(v.ID) || v.Target == v.ID || !productChoiceID.MatchString(v.First) || !productChoiceID.MatchString(v.Last) || v.First == v.Last {
			return changeplan.ErrInvalid
		}
		rows := edits[v.Target]
		if rows == nil {
			rows = map[string][]model.MemberRef{}
			edits[v.Target] = rows
		}
		if len(rows) >= 16 || rows[v.ID] != nil {
			return changeplan.ErrInvalid
		}
		hops := []model.MemberRef{{Kind: model.RefNode, ID: v.First}, {Kind: model.RefNode, ID: v.Last}}
		for _, pair := range rows {
			if slices.Equal(hops, pair) {
				return changeplan.ErrInvalid
			}
		}
		rows[v.ID] = hops
	}
	c.edits = edits
	return nil
}

func directChain(doc *settings.Document, id string) (int, bool) {
	found := -1
	for i, v := range doc.Chains {
		if v.ID != id {
			continue
		}
		if found != -1 || !v.Enabled || len(v.Hops) != 2 || v.Hops[0].Kind != model.RefNode || v.Hops[1].Kind != model.RefNode || v.Hops[0].ID == "" || v.Hops[1].ID == "" || v.Hops[0] == v.Hops[1] {
			return -1, false
		}
		found = i
	}
	return found, found >= 0
}

// Changing the definition in place is permitted only when every consumer
// is a directly enumerated strict terminal. Other paths need local consent.
func chainHasOutsideReferences(doc *settings.Document, id string) bool {
	ref := model.MemberRef{Kind: model.RefChain, ID: id}
	for _, v := range doc.Chains {
		if slices.Contains(v.Hops, ref) {
			return true
		}
	}
	for _, g := range doc.Groups {
		if slices.Contains(g.Members.Refs, ref) {
			return true
		}
		for _, lane := range g.Lanes {
			if slices.Contains(lane.Members.Refs, ref) {
				return true
			}
		}
	}
	if doc.Routing.Fallback == ref {
		return true
	}
	for _, r := range doc.Routing.Entries {
		if r.Exit == ref {
			return true
		}
	}
	for _, v := range doc.Terminals {
		if v.Exit != nil && *v.Exit == ref {
			return true
		}
	}
	for _, v := range doc.SharedServers {
		if v.Exit != nil && *v.Exit == ref {
			return true
		}
	}
	for _, list := range [][]settings.DNSServer{doc.DNS.DirectServers, doc.DNS.NodeServers, doc.DNS.ProxyServers} {
		for _, v := range list {
			if v.Exit != nil && *v.Exit == ref {
				return true
			}
		}
	}
	return false
}

func (c *ProductControls) editChain(doc *settings.Document, in changeplan.Intent) (*settings.Document, error) {
	id := c.chains[in.TargetID]
	pair := c.edits[in.TargetID][in.CandidateID]
	i, ok := directChain(doc, id)
	if !ok || len(pair) != 2 || slices.Equal(doc.Chains[i].Hops, pair) || chainHasOutsideReferences(doc, id) {
		return nil, changeplan.ErrDenied
	}
	next := *doc
	next.Chains = slices.Clone(doc.Chains)
	next.Chains[i].Hops = slices.Clone(pair)
	return &next, nil
}

// Replace only the guarded pair from the immediately preceding revision.
// No write to another chain or concurrent local change is rolled back.
func (c *ProductControls) replaceHops(doc, from, to *settings.Document, target string) error {
	id := c.chains[target]
	i, ok := directChain(doc, id)
	j, old := directChain(from, id)
	k, next := directChain(to, id)
	if !ok || !old || !next || !slices.Equal(doc.Chains[i].Hops, from.Chains[j].Hops) || chainHasOutsideReferences(doc, id) {
		return changeplan.ErrConflict
	}
	doc.Chains[i].Hops = slices.Clone(to.Chains[k].Hops)
	return nil
}
