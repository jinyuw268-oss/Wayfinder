//go:build linux

package strictproxy

import (
	"context"
	"crypto/sha256"
	"slices"
	"strings"
	"time"

	"wayfinder/internal/model"
	"wayfinder/internal/remote/changeplan"
	"wayfinder/internal/settings"
)

// ProductControls uses the same manager lock and persisted maintenance
// owner as a designated-exit write. Its ledger contains only mobile aliases.
type ProductControls struct {
	*ProductMaintenanceBackend
	aliases   map[string]string
	chains    map[string]string
	edits     map[string]map[string][]model.MemberRef
	passwords *productPasswords
	feeds     *guardedFeedRegistry
	runs      map[string]*controlRun
	// At most one completed, non-routing check per approved local terminal.
	// A paused settings row by itself proves no trial ever ran.
	pausedChecks map[string]pausedCheckReceipt
}

type pausedCheckReceipt struct {
	id, digest string
	actor      changeplan.Actor
	intent     changeplan.Intent
	change     changeplan.Change
	device     model.StrictDevice
}

type controlMember struct {
	id            string
	before, after model.StrictDevice
	old, next     ProductExitChoice
	index         int
}
type controlState struct {
	doc       *settings.Document
	candidate *settings.Document
	items     []identity
	members   []controlMember
	changes   []changeplan.Change
}
type controlRun struct {
	digest string
	trials map[string]productTrial
}

func (b *ProductMaintenanceBackend) Controls(devices, chains map[string]string) (*ProductControls, error) {
	c := &ProductControls{ProductMaintenanceBackend: b, aliases: make(map[string]string), chains: make(map[string]string), runs: make(map[string]*controlRun), pausedChecks: make(map[string]pausedCheckReceipt)}
	seen := map[string]bool{}
	for remote, id := range devices {
		if remote == id || !productChoiceID.MatchString(remote) || len(b.approved[id]) == 0 || seen[id] {
			return nil, changeplan.ErrInvalid
		}
		c.aliases[remote] = id
		seen[id] = true
	}
	for remote, id := range chains {
		if remote == id || !productChoiceID.MatchString(remote) || !productChoiceID.MatchString(id) || c.aliases[remote] != "" || seen[id] {
			return nil, changeplan.ErrInvalid
		}
		c.chains[remote] = id
		seen[id] = true
	}
	return c, nil
}

func (c *ProductControls) choice(id string, ref model.ExitRef) ProductExitChoice {
	for _, v := range c.approved[id] {
		if v.Exit == ref {
			return v
		}
	}
	return ProductExitChoice{}
}

func (c *ProductControls) resolve(ctx context.Context, in changeplan.Intent, owner string) (controlState, error) {
	var s controlState
	doc, e := c.m.store.Load(ctx)
	if e != nil || doc == nil || doc.Revision < 1 || uint64(doc.Revision) != in.ExpectedRevision {
		return s, changeplan.ErrConflict
	}
	items, e := readGuard(c.m.path)
	if e != nil || !c.m.backend.GuardPresent(ctx, items) {
		return s, changeplan.ErrEvidence
	}
	s.doc, s.items = doc, items
	credential := in.Kind == changeplan.ReplaceApprovedExit
	feed := in.Kind == changeplan.RefreshApprovedFeed
	switchChain := in.Kind == changeplan.UpdateApprovedChain
	chain := switchChain || in.Kind == changeplan.CheckChain || in.Kind == changeplan.EditChain || credential || feed
	s.candidate = doc
	switch in.Kind {
	case changeplan.CheckChain:
		if _, ok := directChain(doc, c.chains[in.TargetID]); !ok || in.CandidateID != "test" {
			return s, changeplan.ErrDenied
		}
	case changeplan.EditChain:
		s.candidate, e = c.editChain(doc, in)
		if e != nil {
			return s, e
		}
	}
	selected := in.TargetID
	prev := in.TargetID
	if credential {
		bind, stage, e := c.passwordBinding(ctx, in)
		if e != nil {
			return s, e
		}
		if _, e := c.passwordGraph(ctx, doc, bind); e != nil {
			return s, e
		}
		prev = stage.previous
	}
	if feed {
		binding, e := c.feedScope(ctx, in, doc, owner == "")
		if e != nil {
			return s, e
		}
		selected = binding.Chain
		prev = "guardedFeed"
		s.changes = append(s.changes, changeplan.Change{ObjectID: selected, Revision: in.ExpectedRevision, Previous: prev, Next: in.CandidateID, Protected: true, RequiredHops: 2})
	}
	if chain {
		if c.chains[selected] == "" || (switchChain && c.chains[in.CandidateID] == "") || in.TargetID == in.CandidateID {
			return s, changeplan.ErrDenied
		}
		// A chain switch affects all protected references together. Its old
		// definition remains intact for unrelated ordinary routes and rollback.
		s.changes = append(s.changes, changeplan.Change{ObjectID: in.TargetID, Revision: in.ExpectedRevision, Previous: prev, Next: in.CandidateID, Protected: true, RequiredHops: 2})
	} else if c.aliases[in.TargetID] == "" || "strict."+in.CandidateID != string(in.Kind) {
		return s, changeplan.ErrDenied
	}
	for _, d := range doc.StrictDevices {
		remote := in.TargetID
		after := d
		previous := "active"
		if chain {
			if d.Exit.Kind != model.RefChain || d.Exit.ID != c.chains[selected] {
				continue
			}
			remote = ""
			for rid, lid := range c.aliases {
				if lid == d.ID {
					remote = rid
					break
				}
			}
			if remote == "" || d.Paused {
				return s, changeplan.ErrDenied
			}
			previous = prev
			if switchChain {
				after.Exit.ID = c.chains[in.CandidateID]
			}
		} else {
			if d.ID != c.aliases[in.TargetID] {
				continue
			}
			switch in.Kind {
			case changeplan.PauseProtected:
				if d.Paused {
					return s, changeplan.ErrConflict
				}
				after.Paused = true
			case changeplan.ResumeProtected:
				if !d.Paused {
					return s, changeplan.ErrConflict
				}
				previous = "paused"
				after.Paused = false
			case changeplan.CheckProtected:
				if d.Paused {
					previous = "paused"
				}
			default:
				return s, changeplan.ErrDenied
			}
		}
		if d.Failover != (model.StrictPairPlan{}) || !d.UpstreamConfirmed || conflict(d, doc.StrictDevices) {
			return s, changeplan.ErrDenied
		}
		old, next := c.choice(d.ID, d.Exit), c.choice(d.ID, after.Exit)
		if old.ID == "" || next.ID == "" || old.RequiredHops != next.RequiredHops {
			return s, changeplan.ErrDenied
		}
		if !c.m.unmanagedPath(d, doc.Revision) || !c.m.unmanagedPath(after, doc.Revision) {
			return s, changeplan.ErrDenied
		}
		if v := c.m.entries[d.ID]; d.Paused && v != nil && (v.session != nil || v.pair != nil || !v.lease.IsZero() || v.productReceipt != "") {
			return s, changeplan.ErrEvidence
		}
		if !after.Paused || in.Kind == changeplan.CheckProtected {
			if !c.permitsProbe(d) || !c.permitsProbe(after) {
				return s, changeplan.ErrDenied
			}
			for _, v := range []ProductExitChoice{old, next} {
				hops, _, err := selectHops(doc, v.Exit)
				if err != nil || len(hops) != int(v.RequiredHops) {
					return s, changeplan.ErrEvidence
				}
			}
		}
		j := slices.IndexFunc(items, func(item identity) bool { return item.sameDevice(identityOf(d)) })
		if j < 0 {
			return s, changeplan.ErrEvidence
		}
		item := items[j]
		if owner == "" {
			if !item.allows(d, c.m.entries[d.ID], c.m.now()) {
				return s, changeplan.ErrEvidence
			}
		} else if item.MaintenanceHold != owner || item.Config != "" || item.MaintenanceReceipt != "" {
			return s, changeplan.ErrConflict
		}
		s.members = append(s.members, controlMember{remote, d, after, old, next, j})
		s.changes = append(s.changes, changeplan.Change{ObjectID: remote, Revision: in.ExpectedRevision, Previous: previous, Next: in.CandidateID, Protected: true, RequiredHops: next.RequiredHops})
	}
	if len(s.members) == 0 || len(s.changes) > 32 {
		return s, changeplan.ErrDenied
	}
	slices.SortFunc(s.changes, func(a, b changeplan.Change) int { return strings.Compare(a.ObjectID, b.ObjectID) })
	return s, nil
}

func (c *ProductControls) Resolve(ctx context.Context, in changeplan.Intent) (out []changeplan.Change, err error) {
	err = c.withManager(ctx, func() error { s, e := c.resolve(ctx, in, ""); out = s.changes; return e })
	return
}

func (c *ProductControls) owned(ctx context.Context, p changeplan.Plan, hold bool) (controlState, error) {
	if !productOperationID.MatchString(p.ID) || len(p.Digest) != 64 {
		return controlState{}, changeplan.ErrInvalid
	}
	owner := ""
	if hold {
		owner = p.ID
	}
	s, err := c.resolve(ctx, p.Intent, owner)
	if err != nil {
		return s, err
	}
	if !slices.Equal(s.changes, p.Changes) {
		return s, changeplan.ErrConflict
	}
	return s, nil
}

func (c *ProductControls) StillCurrent(ctx context.Context, p changeplan.Plan) error {
	return c.withManager(ctx, func() error { _, e := c.owned(ctx, p, false); return e })
}

func (c *ProductControls) BlockProtected(ctx context.Context, p changeplan.Plan) error {
	return c.withManager(ctx, func() error {
		if _, e := c.owned(ctx, p, true); e == nil {
			return nil
		}
		s, e := c.owned(ctx, p, false)
		if e != nil {
			c.discard(ctx, p.ID)
			return e
		}
		for _, m := range s.members {
			delete(c.pausedChecks, m.before.ID)
			item := &s.items[m.index]
			item.Config, item.MaintenanceReceipt, item.MaintenanceHold = "", "", p.ID
			if v := c.m.entries[m.before.ID]; v != nil && v.productReceipt != "" {
				v.stop(ctx)
			}
		}
		if c.installGuard(ctx, s.items, true) != nil || !c.m.backend.GuardPresent(ctx, s.items) {
			return changeplan.ErrEvidence
		}
		return nil
	})
}
func (c *ProductControls) CloseOldFlows(ctx context.Context, p changeplan.Plan) error {
	return c.withManager(ctx, func() error {
		s, e := c.owned(ctx, p, true)
		if e != nil {
			return e
		}
		ok := true
		for _, m := range s.members {
			if v := c.m.entries[m.before.ID]; v != nil && v.session != nil {
				active := v.session
				err := active.Lease(ctx, false)
				v.stop(ctx)
				if err != nil || active.Alive() {
					ok = false
				}
			}
			if !m.before.Paused || !m.after.Paused {
				c.m.invalidate(m.before.ID)
			}
		}
		if !ok {
			return changeplan.ErrEvidence
		}
		c.runs[p.ID] = &controlRun{p.Digest, make(map[string]productTrial)}
		return nil
	})
}

func (c *ProductControls) discard(ctx context.Context, id string) {
	r := c.runs[id]
	if r == nil {
		return
	}
	defer delete(c.runs, id)
	local, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	for _, t := range r.trials {
		if t.probe != nil {
			t.probe.Close(local)
		}
	}
}

func (c *ProductControls) verify(ctx context.Context, p changeplan.Plan, start, network bool) (s controlState, ev changeplan.Evidence, err error) {
	s, err = c.owned(ctx, p, true)
	if err != nil {
		return
	}
	r := c.runs[p.ID]
	if r == nil || r.digest != p.Digest {
		return s, ev, changeplan.ErrConflict
	}
	for _, m := range s.members {
		if v := c.m.entries[m.before.ID]; v != nil && v.session != nil {
			return s, ev, changeplan.ErrEvidence
		}
		// A pause only revokes a path. It can succeed when the old exit is
		// unavailable, but must never reopen an unverified path on rollback.
		if p.Intent.Kind == changeplan.PauseProtected {
			continue
		}
		nodes, e := c.m.nodes.Nodes(ctx)
		if e != nil {
			return s, ev, changeplan.ErrUnavailable
		}
		candidateNodes := nodes
		if p.Intent.Kind == changeplan.ReplaceApprovedExit || p.Intent.Kind == changeplan.RefreshApprovedFeed {
			_, candidateNodes, _, e = c.changedEndpoint(ctx, p.Intent, s.doc, nodes)
			if e != nil {
				return s, ev, changeplan.ErrDenied
			}
		}
		cfg, e := buildConfig(ctx, s.candidate, m.after, candidateNodes, c.m.resolve)
		if e != nil {
			return s, ev, changeplan.ErrEvidence
		}
		digest := sha256.Sum256(cfg.json)
		t, ok := r.trials[m.id]
		if start {
			if ok {
				return s, ev, changeplan.ErrConflict
			}
			t = productTrial{device: m.after, digest: p.Digest, next: digest}
			if !m.before.Paused {
				old, e := buildConfig(ctx, s.doc, m.before, nodes, c.m.resolve)
				if e != nil {
					return s, ev, changeplan.ErrEvidence
				}
				t.old = sha256.Sum256(old.json)
			}
			t.probe, e = c.startProbe(ctx, m.after, cfg)
			r.trials[m.id] = t
			if e != nil {
				return s, ev, changeplan.ErrEvidence
			}
		}
		if t.device != m.after || t.next != digest || t.digest != p.Digest || t.probe == nil || !t.probe.Alive() {
			return s, ev, changeplan.ErrConflict
		}
		if network && verifyProductProbe(ctx, t.probe, m.next) != nil {
			return s, ev, changeplan.ErrEvidence
		}
	}
	if !c.m.backend.GuardPresent(ctx, s.items) {
		return s, ev, changeplan.ErrEvidence
	}
	if p.Intent.Kind == changeplan.PauseProtected {
		return s, changeplan.Evidence{IndependentGuard: true, IdentityVerified: true}, nil
	}
	if network {
		ev = productProof(s.members[0].next)
	}
	return
}

func (c *ProductControls) VerifyCandidate(ctx context.Context, p changeplan.Plan) (ev changeplan.Evidence, err error) {
	err = c.withManager(ctx, func() error { var e error; _, ev, e = c.verify(ctx, p, true, true); return e })
	return
}
func (c *ProductControls) VerifyTrial(ctx context.Context, p changeplan.Plan) (ev changeplan.Evidence, err error) {
	err = c.withManager(ctx, func() error { var e error; _, ev, e = c.verify(ctx, p, false, true); return e })
	return
}
func (c *ProductControls) ApplyOwned(ctx context.Context, p changeplan.Plan) error {
	return c.withManager(ctx, func() error { _, _, e := c.verify(ctx, p, false, false); return e })
}
func (c *ProductControls) FinalizeOwned(ctx context.Context, p changeplan.Plan) error {
	return c.ApplyOwned(ctx, p)
}

func (c *ProductControls) effective(ctx context.Context, p changeplan.Plan) bool {
	doc, e := c.m.store.Load(ctx)
	rev := p.Intent.ExpectedRevision
	if p.Intent.Kind != changeplan.CheckProtected && p.Intent.Kind != changeplan.CheckChain {
		rev++
	}
	if e != nil || doc == nil || uint64(doc.Revision) != rev || len(p.Changes) == 0 {
		return false
	}
	if p.Intent.Kind == changeplan.EditChain {
		i, ok := directChain(doc, c.chains[p.Intent.TargetID])
		if !ok || !slices.Equal(doc.Chains[i].Hops, c.edits[p.Intent.TargetID][p.Intent.CandidateID]) {
			return false
		}
	}
	seen := 0
	var feed ProductFeedBinding
	if p.Intent.Kind == changeplan.RefreshApprovedFeed {
		if c.feeds == nil {
			return false
		}
		feed = c.feeds.bindings[p.Intent.TargetID]
		if feed.Target == "" || !feed.matches(p) {
			return false
		}
	}
	for _, ch := range p.Changes {
		if feed.Target != "" && (ch.ObjectID == feed.Target || ch.ObjectID == feed.Chain) {
			continue
		}
		if (p.Intent.Kind == changeplan.UpdateApprovedChain || p.Intent.Kind == changeplan.EditChain || p.Intent.Kind == changeplan.CheckChain || p.Intent.Kind == changeplan.ReplaceApprovedExit) && ch.ObjectID == p.Intent.TargetID {
			continue
		}
		i := findDevice(doc.StrictDevices, c.aliases[ch.ObjectID])
		if i < 0 {
			return false
		}
		d := doc.StrictDevices[i]
		if (p.Intent.Kind == changeplan.EditChain || p.Intent.Kind == changeplan.CheckChain) && (d.Exit.Kind != model.RefChain || d.Exit.ID != c.chains[p.Intent.TargetID]) {
			return false
		}
		if feed.Target != "" && (d.Exit.Kind != model.RefChain || d.Exit.ID != c.chains[feed.Chain]) {
			return false
		}
		items, j, e := c.guard(ctx, d)
		if e != nil || !items[j].allows(d, c.m.entries[d.ID], c.m.now()) {
			return false
		}
		if p.Intent.Kind == changeplan.CheckProtected && d.Paused {
			r, ok := c.pausedChecks[d.ID]
			if !ok || len(p.Changes) != 1 || r != (pausedCheckReceipt{p.ID, p.Digest, p.Actor, p.Intent, ch, d}) {
				return false
			}
			_, err := c.owned(ctx, p, false)
			return err == nil && items[j] == identityOf(d)
		}
		if p.Intent.Kind == changeplan.PauseProtected {
			if !d.Paused {
				return false
			}
			if v := c.m.entries[d.ID]; v != nil && v.session != nil {
				return false
			}
		} else if d.Paused || items[j].MaintenanceReceipt != p.ID || p.Intent.Kind == changeplan.UpdateApprovedChain && d.Exit.ID != c.chains[p.Intent.CandidateID] {
			return false
		}
		seen++
	}
	return seen > 0
}
func (c *ProductControls) CommitEffective(ctx context.Context, p changeplan.Plan) (ok bool) {
	_ = c.withManager(ctx, func() error { ok = c.effective(ctx, p); return nil })
	return
}

// Publish all seals after the ledger commit. A failed lease revokes the
// whole set and restores the persisted holds, never just the failed hop.
func (c *ProductControls) publish(ctx context.Context, p changeplan.Plan, s controlState, restore bool) error {
	r := c.runs[p.ID]
	held := slices.Clone(s.items)
	for _, m := range s.members {
		d := m.after
		if restore {
			d = m.before
		}
		item := identityOf(d)
		if !d.Paused {
			item.MaintenanceReceipt = p.ID
		}
		s.items[m.index] = item
	}
	abort := func() error {
		c.discard(ctx, p.ID)
		safe, cancel := context.WithTimeout(context.WithoutCancel(ctx), 4*time.Second)
		defer cancel()
		_ = c.installGuard(safe, held, true)
		return changeplan.ErrLocal
	}
	if c.installGuard(ctx, s.items, true) != nil || !c.m.backend.GuardPresent(ctx, s.items) {
		return abort()
	}
	active := make([]*observed, 0, len(s.members))
	for _, m := range s.members {
		if s.items[m.index].MaintenanceReceipt == "" {
			continue
		}
		if r == nil || r.digest != p.Digest {
			return abort()
		}
		trial := r.trials[m.id]
		expected := m.after
		if restore {
			expected = m.before
		}
		if trial.digest != p.Digest || trial.device != expected {
			return abort()
		}
		v := c.activateProbe(ctx, trial, p.ID)
		if v == nil {
			return abort()
		}
		active = append(active, v)
	}
	for _, v := range active {
		if !v.hasLiveProductLease(p.ID, c.m.now()) || ctx.Err() != nil {
			return abort()
		}
	}
	for _, v := range active {
		c.m.entries[v.view.Device.ID] = v
	}
	delete(c.runs, p.ID)
	c.m.trigger()
	return nil
}

func (c *ProductControls) AfterDurableCommit(ctx context.Context, p changeplan.Plan) error {
	return c.withManager(ctx, func() error {
		if c.effective(ctx, p) {
			return nil
		}
		s, _, e := c.verify(ctx, p, false, true)
		if e != nil {
			c.discard(ctx, p.ID)
			return changeplan.ErrLocal
		}
		if p.Intent.Kind == changeplan.CheckProtected && len(s.members) == 1 && s.members[0].before.Paused {
			member := s.members[0]
			// No route publication, settings write or active receipt. First
			// destroy this exact private probe, then restore the paused seal.
			probe := c.runs[p.ID].trials[member.id].probe
			c.discard(ctx, p.ID)
			if probe == nil || probe.Alive() {
				return changeplan.ErrLocal
			}
			s, e = c.owned(ctx, p, true)
			if e != nil || len(s.members) != 1 || s.members[0].before != member.before {
				return changeplan.ErrLocal
			}
			if e := c.publish(ctx, p, s, false); e != nil {
				return e
			}
			c.pausedChecks[member.before.ID] = pausedCheckReceipt{p.ID, p.Digest, p.Actor, p.Intent, p.Changes[0], member.before}
			return nil
		}
		// A failed post-write readback or lease activation must not leave
		// an unverified new configuration selected. Roll back only the
		// exact revision owned by this operation. Never remove the hold.
		var undo func(context.Context)
		defer func() {
			if undo != nil {
				recoverCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
				defer cancel()
				undo(recoverCtx)
			}
		}()
		if p.Intent.Kind == changeplan.ReplaceApprovedExit || p.Intent.Kind == changeplan.RefreshApprovedFeed {
			nodes, e := c.m.nodes.Nodes(ctx)
			if e != nil {
				c.discard(ctx, p.ID)
				return changeplan.ErrLocal
			}
			sub, _, guarded, e := c.changedEndpoint(ctx, p.Intent, s.doc, nodes)
			if e != nil {
				c.discard(ctx, p.ID)
				return changeplan.ErrLocal
			}
			guarded.Devices = nil
			for _, m := range s.members {
				guarded.Devices = append(guarded.Devices, m.before.ID)
			}
			guarded.Held = func(check context.Context, doc *settings.Document) bool {
				for _, m := range s.members {
					i := findDevice(doc.StrictDevices, m.before.ID)
					if i < 0 || doc.StrictDevices[i] != m.before {
						return false
					}
					items, j, e := c.guard(check, m.before)
					if e != nil || items[j].Config != "" || items[j].MaintenanceHold != p.ID || items[j].MaintenanceReceipt != "" {
						return false
					}
				}
				return check.Err() == nil
			}
			if _, e := guarded.Publish(ctx, c.m.nodes, s.doc.Revision, sub); e != nil {
				c.discard(ctx, p.ID)
				return changeplan.ErrLocal
			}
			undo = func(safe context.Context) {
				for _, original := range s.doc.Subscriptions {
					if original.ID == sub.ID {
						_, _ = guarded.Publish(safe, c.m.nodes, s.doc.Revision+1, original)
						return
					}
				}
			}
			current, e := c.m.nodes.Nodes(ctx)
			if e != nil {
				c.discard(ctx, p.ID)
				return changeplan.ErrLocal
			}
			for _, m := range s.members {
				cfg, e := buildConfig(ctx, s.doc, m.after, current, c.m.resolve)
				if e != nil || sha256.Sum256(cfg.json) != c.runs[p.ID].trials[m.id].next {
					c.discard(ctx, p.ID)
					return changeplan.ErrLocal
				}
			}
		} else if p.Intent.Kind != changeplan.CheckProtected && p.Intent.Kind != changeplan.CheckChain {
			updated, e := c.m.store.Update(ctx, func(doc *settings.Document) error {
				if doc.Revision != s.doc.Revision {
					return changeplan.ErrConflict
				}
				for _, m := range s.members {
					i := findDevice(doc.StrictDevices, m.before.ID)
					if i < 0 || doc.StrictDevices[i] != m.before {
						return changeplan.ErrConflict
					}
					doc.StrictDevices[i] = m.after
				}
				if p.Intent.Kind == changeplan.EditChain {
					return c.replaceHops(doc, s.doc, s.candidate, p.Intent.TargetID)
				}
				return nil
			})
			if e != nil || updated == nil || updated.Revision != s.doc.Revision+1 {
				c.discard(ctx, p.ID)
				return changeplan.ErrLocal
			}
			undo = func(safe context.Context) {
				_, _ = c.m.store.Update(safe, func(doc *settings.Document) error {
					if doc.Revision != updated.Revision {
						return changeplan.ErrConflict
					}
					for _, m := range s.members {
						i := findDevice(doc.StrictDevices, m.after.ID)
						if i < 0 || doc.StrictDevices[i] != m.after {
							return changeplan.ErrConflict
						}
						doc.StrictDevices[i] = m.before
					}
					if p.Intent.Kind == changeplan.EditChain {
						return c.replaceHops(doc, s.candidate, s.doc, p.Intent.TargetID)
					}
					return nil
				})
			}
			if p.Intent.Kind == changeplan.EditChain {
				current, err := c.m.store.Load(ctx)
				if err != nil || current == nil || current.Revision != updated.Revision {
					c.discard(ctx, p.ID)
					return changeplan.ErrLocal
				}
				nodes, err := c.m.nodes.Nodes(ctx)
				if err != nil {
					c.discard(ctx, p.ID)
					return changeplan.ErrLocal
				}
				for _, m := range s.members {
					cfg, err := buildConfig(ctx, current, m.after, nodes, c.m.resolve)
					if err != nil || sha256.Sum256(cfg.json) != c.runs[p.ID].trials[m.id].next {
						c.discard(ctx, p.ID)
						return changeplan.ErrLocal
					}
				}
			}
		}
		if e := c.publish(ctx, p, s, false); e != nil {
			return e
		}
		undo = nil
		return nil
	})
}

func (c *ProductControls) RestoreOwned(ctx context.Context, p changeplan.Plan) error {
	return c.withManager(ctx, func() error {
		s, e := c.owned(ctx, p, true)
		old := c.runs[p.ID]
		c.discard(ctx, p.ID)
		if e != nil || old == nil || old.digest != p.Digest {
			return changeplan.ErrLocal
		}
		for _, t := range old.trials {
			if t.probe != nil && t.probe.Alive() {
				return changeplan.ErrLocal
			}
		}
		r := &controlRun{p.Digest, make(map[string]productTrial)}
		c.runs[p.ID] = r
		defer c.discard(ctx, p.ID)
		for _, m := range s.members {
			if m.before.Paused {
				continue
			}
			nodes, e := c.m.nodes.Nodes(ctx)
			if e != nil {
				return changeplan.ErrLocal
			}
			cfg, e := buildConfig(ctx, s.doc, m.before, nodes, c.m.resolve)
			if e != nil {
				return changeplan.ErrLocal
			}
			hash := sha256.Sum256(cfg.json)
			if p.Intent.Kind != changeplan.PauseProtected && old.trials[m.id].old != hash {
				return changeplan.ErrLocal
			}
			probe, e := c.startProbe(ctx, m.before, cfg)
			r.trials[m.id] = productTrial{device: m.before, next: hash, probe: probe, digest: p.Digest}
			if e != nil || verifyProductProbe(ctx, probe, m.old) != nil {
				return changeplan.ErrLocal
			}
		}
		return c.publish(ctx, p, s, true)
	})
}

func (c *ProductControls) Close() {
	_ = c.withManager(context.Background(), func() error {
		for id := range c.runs {
			c.discard(context.Background(), id)
		}
		return nil
	})
	c.ProductMaintenanceBackend.Close()
}
