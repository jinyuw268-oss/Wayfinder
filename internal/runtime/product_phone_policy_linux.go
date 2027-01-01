package runtime

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"wayfinder/internal/model"
	"wayfinder/internal/outbound"
	"wayfinder/internal/ports"
	"wayfinder/internal/remote"
	"wayfinder/internal/remote/cfsetup"
	"wayfinder/internal/remote/changeplan"
	"wayfinder/internal/remote/localsetup"
	"wayfinder/internal/remote/readpreview"
	"wayfinder/internal/remote/setupowner"
	"wayfinder/internal/remote/trustprep"
	"wayfinder/internal/settings"
)

// Automatic setup uses a deliberately narrower configuration than manual
// provisioning. No web administration endpoint, arbitrary path, secret
// replacement, strict-route edit, or independent recovery policy is implied.
func (c *productSessionConfig) validPhoneSetup() bool {
	if c.Console != nil || c.Strict != nil || c.WebKey != nil || c.Recovery != nil || c.Replacement || c.FixedDiagnostic || c.FixedApproval != "" ||
		c.IngressUID <= 0 || c.State != phoneState || c.Listen != "127.0.0.1:24876" || c.ConnectorReadyPort != 24878 || c.DirectDNS != "1.1.1.1" ||
		!strings.HasPrefix(c.Origin, "https://wayfinder.") || !localsetup.Digest(c.Pin) || c.Router != "wf-"+c.Pin[:24] ||
		len(c.Reads) < 1 || len(c.Reads) > 15 {
		return false
	}
	home := false
	routes := map[string]bool{}
	for _, ref := range c.Reads {
		if ref.Action == readpreview.Overview && ref.LocalID == "kernel" && ref.RemoteID == "home" {
			home = true
		}
		if ref.Action == readpreview.ListRoutes && productMemberLabel.MatchString(ref.Label) {
			routes[ref.RemoteID] = true
		}
	}
	if !home {
		return false
	}
	m := c.Maintenance
	if m == nil {
		return true
	}
	if len(m.ChainEdits)+len(m.Chains)+len(m.Feeds)+len(m.Passwords) != 0 || len(m.Groups) < 1 || len(m.Groups) > 12 || len(m.Grants) != 1 {
		return false
	}
	grant := m.Grants[0]
	if grant.Action != changeplan.SelectMember || !localsetup.Digest(grant.DeviceID) || len(grant.Targets) != len(m.Groups) || !slices.IsSorted(grant.Targets) {
		return false
	}
	for i, g := range m.Groups {
		if !routes[g.Target] || grant.Targets[i] != g.Target {
			return false
		}
		delete(routes, g.Target)
	}
	return true
}

func (p *phoneOwner) profile(device string) (*setupowner.Profile, error) {
	if !localsetup.Digest(device) || p.installing.Load() || p.ctx.Err() != nil {
		return nil, changeplan.ErrOff
	}
	owner := p.owner.Load()
	if owner == nil {
		if p.vacant() {
			return nil, nil
		}
		return nil, changeplan.ErrOff
	}
	if owner.pin != p.pin || len(owner.unavailable) != 0 {
		return nil, changeplan.ErrOff
	}
	profile := &setupowner.Profile{
		Trust:      owner.trust,
		Details:    localsetup.Details{Scope: []string{"catalog"}, Origin: owner.origin, Issuer: owner.issuer, Router: owner.router, Pin: owner.pin, Role: "viewer"},
		Labels:     map[string]string{},
		Operations: []trustprep.MaintenanceScope{{Action: "device.revoke", Targets: []string{"catalog"}}},
	}
	for _, ref := range owner.refs {
		profile.Details.Scope = append(profile.Details.Scope, ref.RemoteID)
		profile.Labels[ref.RemoteID] = ref.Label
	}
	slices.Sort(profile.Details.Scope)
	for _, grant := range owner.operations {
		if grant.Action != changeplan.SelectMember {
			return nil, changeplan.ErrInvalid
		}
		profile.Operations = append(profile.Operations, trustprep.MaintenanceScope{Action: string(grant.Action), Targets: slices.Clone(grant.Targets)})
	}
	return profile, nil
}

func (p *phoneOwner) configuration(ctx context.Context, device string, conn cfsetup.Connection) ([]byte, error) {
	if !localsetup.Digest(device) || !localsetup.Digest(p.pin) {
		return nil, changeplan.ErrInvalid
	}
	c := productSessionConfig{PhoneSetup: true, Origin: conn.Origin, Issuer: conn.Issuer, Audience: conn.Audience,
		Listen: "127.0.0.1:24876", ConnectorReadyPort: 24878, DirectDNS: "1.1.1.1", State: phoneState, IngressUID: int(p.accounts.Ingress),
		Pin: p.pin, Router: "wf-" + p.pin[:24]}
	if _, err := c.productAccess(); err != nil {
		return nil, err
	}
	doc, err := p.store.Load(ctx)
	if err != nil || doc == nil {
		return nil, changeplan.ErrUnavailable
	}
	var catalog []ports.NodeDefinition
	if source, e := ports.Lookup[ports.NodeSource](p.env.Hub); e == nil && len(doc.Groups) > 0 {
		if nodes, e := source.Nodes(ctx); e == nil && len(nodes) <= 10000 {
			catalog = nodes
		}
	}
	c.phoneReferences(doc, catalog, device)
	if c.Maintenance != nil {
		routes := map[string]string{}
		for _, r := range c.Reads {
			if r.Action == readpreview.ListRoutes {
				routes[r.RemoteID] = r.LocalID
			}
		}
		if _, e := newMemberBackend(p.env.Hub, c.Maintenance.Groups, routes); e != nil {
			c.Maintenance = nil
		}
	}
	return encodePhoneConfig(&c)
}

// The order is local and deterministic. Never use a URL, IP address, node
// credential, terminal identifier or subscription text as a remote alias.
func (c *productSessionConfig) phoneReferences(doc *settings.Document, catalog []ports.NodeDefinition, device string) {
	c.Reads = []productReadConfig{
		{readpreview.Overview, "kernel", "home", "家庭概览"},
		{readpreview.Health, "kernel", "health", "运行状态"},
		{readpreview.PolicySummary, "policy", "policy", "策略概览"},
	}
	c.Maintenance = nil
	seen := map[string]bool{}
	add := func(action readpreview.Action, local, remote, label string) bool {
		key := string(action) + "\x00" + local
		if len(c.Reads) >= 15 || !strictWriteOpaque.MatchString(local) || seen[key] {
			return false
		}
		c.Reads = append(c.Reads, productReadConfig{action, local, remote, label})
		seen[key] = true
		return true
	}
	var groups []productMemberGroup
	n := 0
	for _, group := range doc.Groups {
		if n == 6 {
			break
		}
		if group.Hidden {
			continue
		}
		name := fmt.Sprintf("route-%02d", n+1)
		if !add(readpreview.ListRoutes, group.ID, name, fmt.Sprintf("节点组 %02d", n+1)) {
			continue
		}
		n++
		if g, ok := phoneSelector(doc, catalog, group, name); ok {
			groups = append(groups, g)
		}
	}
	n = 0
	for _, sub := range doc.Subscriptions {
		if n == 3 {
			break
		}
		if sub.Enabled && add(readpreview.Subscriptions, sub.ID, fmt.Sprintf("feed-%02d", n+1), fmt.Sprintf("订阅 %02d", n+1)) {
			n++
		}
	}
	n = 0
	for _, d := range doc.StrictDevices {
		if !add(readpreview.ListTerminals, d.ID, fmt.Sprintf("terminal-%02d", n+1), fmt.Sprintf("受保护设备 %02d", n+1)) {
			continue
		}
		n++
	}
	if len(groups) > 0 {
		grant := remote.ProductOperationGrant{DeviceID: device, Action: changeplan.SelectMember}
		for _, group := range groups {
			grant.Targets = append(grant.Targets, group.Target)
		}
		c.Maintenance = &productOperationsConfig{Groups: groups, Grants: []remote.ProductOperationGrant{grant}}
	}
}

// Only a simple, completely enumerated, standalone selector is eligible.
// Unsupported names, dynamic membership or ambiguous nodes keep it read-only.
func phoneSelector(doc *settings.Document, catalog []ports.NodeDefinition, g model.Group, id string) (productMemberGroup, bool) {
	empty := productMemberGroup{}
	if g.Type != model.GroupSelector || g.Hidden || len(g.Lanes) != 0 || len(catalog) == 0 || g.Members.Mode != model.MembersStatic ||
		len(g.Members.Refs) < 2 || len(g.Members.Refs) > 16 || !productMemberLabel.MatchString(g.Name) || strings.TrimSpace(g.Name) != g.Name ||
		!standaloneSelector(doc, g.ID) {
		return empty, false
	}
	for _, other := range doc.Groups {
		if other.ID != g.ID && other.Name == g.Name {
			return empty, false
		}
	}
	eligible, e := outbound.ProductSelectorNodes(doc, catalog, g)
	if e != nil || len(eligible) != len(g.Members.Refs) {
		return empty, false
	}
	unique := map[string]int{}
	byID := map[string]ports.NodeDefinition{}
	for _, node := range catalog {
		if _, found := byID[node.Node.ID]; found {
			return empty, false
		}
		unique[node.Node.Name]++
		byID[node.Node.ID] = node
	}
	group := productMemberGroup{Target: id}
	for j, member := range g.Members.Refs {
		node, ok := byID[member.ID]
		if !ok || member.Kind != model.RefNode || node.Endpoint || !strictWriteOpaque.MatchString(member.ID) || node.Node.Name == "" ||
			unique[node.Node.Name] != 1 || eligible[member.ID] != node.Node.Name {
			return empty, false
		}
		choice := productMemberChoice{Node: member.ID, ID: fmt.Sprintf("option-%02d", j+1), Label: fmt.Sprintf("线路 %02d", j+1)}
		if choice.Node == choice.ID {
			return empty, false
		}
		group.Members = append(group.Members, choice)
	}
	return group, true
}
