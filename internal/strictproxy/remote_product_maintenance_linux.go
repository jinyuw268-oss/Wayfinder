//go:build linux

package strictproxy

import (
	"context"
	"crypto/sha256"
	"net/netip"
	"regexp"
	"slices"
	"sync"
	"time"

	"wayfinder/internal/model"
	"wayfinder/internal/ports"
	"wayfinder/internal/remote/changeplan"
	"wayfinder/internal/settings"
)

// ProductExitChoice is provisioned locally, never decoded from a mobile
// maintenance request. ID is a locally assigned opaque reference; Exit binds
// it to a fixed configured node/chain and ExpectedIPv4 verifies the final hop.
type ProductExitChoice struct {
	ID           string
	Exit         model.ExitRef
	RequiredHops uint8
	ExpectedIPv4 netip.Addr
}

type ProductExitApproval struct {
	DeviceID string
	Choices  []ProductExitChoice
}

type ProductMaintenanceOptions struct {
	Explicit  bool
	Approvals []ProductExitApproval
}

// ProductMaintenanceBackend belongs to the trusted local Wayfinder process.
// Do not instantiate it in the remote transport or expose these methods
// directly. The caller must bind it to the scoped transaction engine, current
// local authority, device proofs, and a private durable engine journal.
type ProductMaintenanceBackend struct {
	m            *manager
	hub          *ports.Hub // pin the local observer registry even for a background rollback
	approved     map[string]map[string]ProductExitChoice
	mu           sync.Mutex // serializes independent calls into one manager
	closed       bool
	trial        map[string]productTrial
	installGuard func(context.Context, []identity, bool) error
}

type productTrial struct {
	digest string
	old    [sha256.Size]byte
	next   [sha256.Size]byte
	device model.StrictDevice
	probe  instance
}

var productChoiceID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

var _ changeplan.LabBackend = (*ProductMaintenanceBackend)(nil)

// NewProductMaintenanceBackend only attaches to the manager already running
// inside this process. It does not open a file selected by a remote peer and
// does not register an HTTP route or enable write capabilities.
func NewProductMaintenanceBackend(ctx context.Context, opt ProductMaintenanceOptions) (*ProductMaintenanceBackend, error) {
	if !opt.Explicit {
		return nil, changeplan.ErrOff
	}
	existing, err := ports.Use[service](ctx)
	m, ok := existing.(*manager)
	if err != nil || !ok || ctx.Err() != nil {
		return nil, changeplan.ErrUnavailable
	}
	b, err := newProductMaintenanceBackend(m, opt)
	if err == nil {
		b.hub = ports.HubFrom(ctx)
	}
	return b, err
}

func newProductMaintenanceBackend(m *manager, opt ProductMaintenanceOptions) (*ProductMaintenanceBackend, error) {
	if !opt.Explicit {
		return nil, changeplan.ErrOff
	}
	if m == nil || !m.backend.Supported() || len(opt.Approvals) == 0 || len(opt.Approvals) > maxDevices {
		return nil, changeplan.ErrInvalid
	}
	b := &ProductMaintenanceBackend{m: m, approved: make(map[string]map[string]ProductExitChoice), trial: make(map[string]productTrial), installGuard: m.installGuard}
	for _, a := range opt.Approvals {
		if !idPattern.MatchString(a.DeviceID) || b.approved[a.DeviceID] != nil || len(a.Choices) < 2 || len(a.Choices) > 16 {
			return nil, changeplan.ErrInvalid
		}
		approved := make(map[string]ProductExitChoice, len(a.Choices))
		refs := make(map[model.ExitRef]bool, len(a.Choices))
		for _, c := range a.Choices {
			ip := c.ExpectedIPv4
			if !productChoiceID.MatchString(c.ID) || approved[c.ID].ID != "" || refs[c.Exit] ||
				(c.Exit.Kind != model.RefNode && c.Exit.Kind != model.RefChain) || c.Exit.ID == "" || len(c.Exit.ID) > 200 ||
				(c.Exit.Kind == model.RefNode && c.RequiredHops != 1) || (c.Exit.Kind == model.RefChain && c.RequiredHops != 2) ||
				!ip.Is4() || !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLinkLocalUnicast() {
				return nil, changeplan.ErrInvalid
			}
			approved[c.ID], refs[c.Exit] = c, true
		}
		b.approved[a.DeviceID] = approved
	}
	return b, nil
}

func (b *ProductMaintenanceBackend) withManager(ctx context.Context, op func() error) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || ctx.Err() != nil {
		return changeplan.ErrOff
	}
	b.m.mu.Lock()
	defer b.m.mu.Unlock()
	return op()
}

func (b *ProductMaintenanceBackend) choices(in changeplan.Intent, doc *settings.Document) (model.StrictDevice, ProductExitChoice, ProductExitChoice, error) {
	found := findDevice(doc.StrictDevices, in.TargetID)
	if in.Kind != changeplan.ChangeProtectedExit || found < 0 || doc.Revision <= 0 || uint64(doc.Revision) != in.ExpectedRevision {
		return model.StrictDevice{}, ProductExitChoice{}, ProductExitChoice{}, changeplan.ErrConflict
	}
	d := doc.StrictDevices[found]
	approved := b.approved[d.ID]
	next, ok := approved[in.CandidateID]
	if !ok || d.Failover != (model.StrictPairPlan{}) || d.Paused || !d.UpstreamConfirmed || conflict(d, doc.StrictDevices) {
		return model.StrictDevice{}, ProductExitChoice{}, ProductExitChoice{}, changeplan.ErrDenied
	}
	var previous ProductExitChoice
	for _, c := range approved {
		if c.Exit == d.Exit {
			previous = c
			break
		}
	}
	oldHops, _, oldErr := selectHops(doc, d.Exit)
	nextHops, _, nextErr := selectHops(doc, next.Exit)
	if previous.ID == "" || previous.ID == next.ID || previous.RequiredHops != next.RequiredHops ||
		oldErr != nil || nextErr != nil || len(oldHops) != int(previous.RequiredHops) || len(nextHops) != int(next.RequiredHops) {
		return model.StrictDevice{}, ProductExitChoice{}, ProductExitChoice{}, changeplan.ErrDenied
	}
	candidate := d
	candidate.Exit = next.Exit
	if !b.permitsProbe(d) || !b.permitsProbe(candidate) ||
		!b.m.unmanagedPath(d, doc.Revision) || !b.m.unmanagedPath(candidate, doc.Revision) {
		return model.StrictDevice{}, ProductExitChoice{}, ProductExitChoice{}, changeplan.ErrDenied
	}
	return d, previous, next, nil
}

func (b *ProductMaintenanceBackend) guard(ctx context.Context, dev model.StrictDevice) ([]identity, int, error) {
	items, err := readGuard(b.m.path)
	if err != nil {
		return nil, 0, changeplan.ErrEvidence
	}
	j := slices.IndexFunc(items, func(x identity) bool { return x.sameDevice(identityOf(dev)) })
	if j < 0 || !b.m.backend.GuardPresent(ctx, items) {
		return nil, 0, changeplan.ErrEvidence
	}
	return items, j, nil
}

func (b *ProductMaintenanceBackend) Resolve(ctx context.Context, in changeplan.Intent) (out []changeplan.Change, err error) {
	err = b.withManager(ctx, func() error {
		doc, e := b.m.store.Load(ctx)
		if e != nil {
			return changeplan.ErrUnavailable
		}
		d, prev, next, e := b.choices(in, doc)
		if e != nil {
			return e
		}
		items, j, e := b.guard(ctx, d)
		if e != nil || !items[j].allows(d, b.m.entries[d.ID], b.m.now()) {
			return changeplan.ErrEvidence
		}
		out = []changeplan.Change{{ObjectID: d.ID, Revision: in.ExpectedRevision, Previous: prev.ID, Next: next.ID, Protected: true, RequiredHops: next.RequiredHops}}
		return nil
	})
	return
}

type productExitState struct {
	doc      *settings.Document
	dev      model.StrictDevice
	previous ProductExitChoice
	next     ProductExitChoice
	items    []identity
	index    int
}

func (b *ProductMaintenanceBackend) state(ctx context.Context, p changeplan.Plan) (productExitState, error) {
	if !productOperationID.MatchString(p.ID) || len(p.Changes) != 1 || len(p.Digest) != 64 {
		return productExitState{}, changeplan.ErrInvalid
	}
	doc, err := b.m.store.Load(ctx)
	if err != nil {
		return productExitState{}, changeplan.ErrUnavailable
	}
	d, prev, next, err := b.choices(p.Intent, doc)
	if err != nil {
		return productExitState{}, err
	}
	want := changeplan.Change{ObjectID: d.ID, Revision: p.Intent.ExpectedRevision, Previous: prev.ID, Next: next.ID, Protected: true, RequiredHops: next.RequiredHops}
	if p.Changes[0] != want {
		return productExitState{}, changeplan.ErrConflict
	}
	items, j, err := b.guard(ctx, d)
	if err != nil {
		return productExitState{}, err
	}
	return productExitState{doc, d, prev, next, items, j}, nil
}

func (b *ProductMaintenanceBackend) StillCurrent(ctx context.Context, p changeplan.Plan) error {
	return b.withManager(ctx, func() error {
		s, err := b.state(ctx, p)
		if err != nil {
			return err
		}
		if !s.items[s.index].allows(s.dev, b.m.entries[s.dev.ID], b.m.now()) {
			return changeplan.ErrEvidence
		}
		return nil
	})
}

// BlockProtected first disables reconciliation authorization durably. The live
// host nft block is then independently checked. Owner survives service/reboot.
func (b *ProductMaintenanceBackend) BlockProtected(ctx context.Context, p changeplan.Plan) error {
	return b.withManager(ctx, func() error {
		s, err := b.state(ctx, p)
		if err != nil {
			b.closeTrial(ctx, p.ID)
			return err
		}
		i := &s.items[s.index]
		if i.MaintenanceHold == p.ID && i.Config == "" {
			return nil
		}
		v := b.m.entries[s.dev.ID]
		if !i.allows(s.dev, v, b.m.now()) {
			return changeplan.ErrEvidence
		}
		// If this is an already restored product runtime and the engine
		// cannot persist its rollback result, revoke its volatile grant
		// before attempting any further persistence.
		if v != nil && v.productReceipt != "" {
			v.stop(ctx)
		}
		i.Config, i.MaintenanceHold, i.MaintenanceReceipt = "", p.ID, ""
		if b.installGuard(ctx, s.items, true) != nil || !b.m.backend.GuardPresent(ctx, s.items) {
			return changeplan.ErrEvidence
		}
		return nil
	})
}

func (b *ProductMaintenanceBackend) held(ctx context.Context, p changeplan.Plan) (productExitState, error) {
	s, err := b.state(ctx, p)
	if err != nil {
		return productExitState{}, err
	}
	if i := s.items[s.index]; i.MaintenanceHold != p.ID || i.Config != "" {
		return productExitState{}, changeplan.ErrEvidence
	}
	return s, nil
}

func (b *ProductMaintenanceBackend) CloseOldFlows(ctx context.Context, p changeplan.Plan) error {
	return b.withManager(ctx, func() error {
		s, err := b.held(ctx, p)
		if err != nil {
			return err
		}
		if v := b.m.entries[s.dev.ID]; v != nil && v.session != nil {
			session := v.session
			stop := session.Lease(ctx, false)
			v.stop(ctx)
			if stop != nil || session.Alive() {
				return changeplan.ErrEvidence
			}
		}
		b.m.invalidate(s.dev.ID)
		return nil
	})
}

func (b *ProductMaintenanceBackend) configs(ctx context.Context, s productExitState) (kernelConfig, kernelConfig, model.StrictDevice, error) {
	nodes, err := b.m.nodes.Nodes(ctx)
	if err != nil {
		return kernelConfig{}, kernelConfig{}, model.StrictDevice{}, changeplan.ErrUnavailable
	}
	old, err := buildConfig(ctx, s.doc, s.dev, nodes, b.m.resolve)
	if err != nil {
		return kernelConfig{}, kernelConfig{}, model.StrictDevice{}, changeplan.ErrEvidence
	}
	candidate := s.dev
	candidate.Exit = s.next.Exit // no change to identity, verification, or upstream confirmation
	next, err := buildConfig(ctx, s.doc, candidate, nodes, b.m.resolve)
	if err != nil {
		return kernelConfig{}, kernelConfig{}, model.StrictDevice{}, changeplan.ErrEvidence
	}
	return old, next, candidate, nil
}

func verifyProductProbe(ctx context.Context, test instance, c ProductExitChoice) error {
	if !productProbeClosed(ctx, test) {
		return changeplan.ErrEvidence
	}
	if _, err := test.Check(ctx, false); err != nil {
		return changeplan.ErrEvidence
	}
	got, err := test.Check(ctx, true)
	ip, parseErr := netip.ParseAddr(got)
	if err != nil || parseErr != nil || ip != c.ExpectedIPv4 || !test.Alive() || ctx.Err() != nil {
		return changeplan.ErrEvidence
	}
	return nil
}

func productProof(c ProductExitChoice) changeplan.Evidence {
	return changeplan.Evidence{IndependentGuard: true, DNSVerified: true, IdentityVerified: true, ExitVerified: true, VerifiedHops: c.RequiredHops}
}

func (b *ProductMaintenanceBackend) VerifyCandidate(ctx context.Context, p changeplan.Plan) (proof changeplan.Evidence, err error) {
	err = b.withManager(ctx, func() error {
		s, e := b.held(ctx, p)
		if e != nil {
			return e
		}
		if _, exists := b.trial[p.ID]; exists {
			return changeplan.ErrConflict
		}
		if v := b.m.entries[s.dev.ID]; v != nil && v.session != nil {
			return changeplan.ErrEvidence
		}
		old, next, candidate, e := b.configs(ctx, s)
		if e != nil {
			return e
		}
		// Preserve old fingerprint even if candidate startup fails, allowing the
		// engine to restore the original verified path when it is still valid.
		t := productTrial{digest: p.Digest, old: sha256.Sum256(old.json), next: sha256.Sum256(next.json), device: candidate}
		b.trial[p.ID] = t
		test, e := b.startProbe(ctx, candidate, next)
		if e != nil || test == nil {
			return changeplan.ErrEvidence
		}
		t.probe = test
		b.trial[p.ID] = t
		if e := verifyProductProbe(ctx, test, s.next); e != nil || !b.m.backend.GuardPresent(ctx, s.items) {
			return changeplan.ErrEvidence
		}
		proof = productProof(s.next)
		return nil
	})
	return
}

// ApplyOwned records no active settings change. The following trial uses the
// configured candidate only inside a sealed namespace with its lease closed.
func (b *ProductMaintenanceBackend) ApplyOwned(ctx context.Context, p changeplan.Plan) error {
	return b.withManager(ctx, func() error {
		s, err := b.checkTrial(ctx, p, false)
		if err == nil && ctx.Err() == nil {
			b.publishTrialBlock(p.ID, s)
		}
		return err
	})
}

func (b *ProductMaintenanceBackend) checkTrial(ctx context.Context, p changeplan.Plan, recheck bool) (productExitState, error) {
	s, e := b.held(ctx, p)
	if e != nil {
		return productExitState{}, e
	}
	t, ok := b.trial[p.ID]
	if !ok || t.digest != p.Digest || t.probe == nil || !t.probe.Alive() {
		return productExitState{}, changeplan.ErrEvidence
	}
	old, next, candidate, e := b.configs(ctx, s)
	if e != nil || t.device != candidate || t.old != sha256.Sum256(old.json) || t.next != sha256.Sum256(next.json) {
		return productExitState{}, changeplan.ErrConflict
	}
	if recheck && verifyProductProbe(ctx, t.probe, s.next) != nil {
		return productExitState{}, changeplan.ErrEvidence
	}
	return s, nil
}

func (b *ProductMaintenanceBackend) VerifyTrial(ctx context.Context, p changeplan.Plan) (proof changeplan.Evidence, err error) {
	err = b.withManager(ctx, func() error {
		s, e := b.checkTrial(ctx, p, true)
		if e != nil {
			return e
		}
		proof = productProof(s.next)
		return nil
	})
	return
}

// Make the observation available to the first same-operation status read
// without waiting for a periodic reconciliation. No exit lease is granted.
func (b *ProductMaintenanceBackend) publishTrialBlock(id string, s productExitState) {
	m := b.m
	v := m.entries[s.dev.ID]
	current := m.view.Load()
	if v == nil || current == nil || !current.view.GuardHealthy {
		return
	}
	v.trialBlock = &trialBlock{id: id, device: s.dev, revision: s.doc.Revision, probe: b.trial[id].probe}
	if !m.observeTrialBlock(s.doc, s.dev, s.items, v) {
		return
	}
	for i, row := range current.view.Devices {
		if row.Device == s.dev {
			next := &snapshot{view: current.view, ends: current.ends}
			next.view.Devices = slices.Clone(current.view.Devices)
			next.view.Devices[i] = v.view
			m.view.Store(next)
			return
		}
	}
}

// The changeplan engine persists final authorization after this method.
// There must not be a settings write or an open lease in this step.
func (b *ProductMaintenanceBackend) FinalizeOwned(ctx context.Context, p changeplan.Plan) error {
	return b.ApplyOwned(ctx, p)
}

// AfterDurableCommit is only called after the engine has checked the mobile
// signature/authority and durably committed Confirm. No network service may
// turn the value of a request field into invocation of this method.
func (b *ProductMaintenanceBackend) AfterDurableCommit(ctx context.Context, p changeplan.Plan) error {
	return b.withManager(ctx, func() error {
		if b.commitEffective(ctx, p) {
			return nil
		}
		s, e := b.checkTrial(ctx, p, true)
		if e != nil {
			b.closeTrial(ctx, p.ID)
			return changeplan.ErrLocal
		}
		t := b.trial[p.ID]
		updated, e := b.m.store.Update(ctx, func(doc *settings.Document) error {
			if doc.Revision != s.doc.Revision || doc.Revision >= int64(^uint64(0)>>1)-2 {
				return changeplan.ErrConflict
			}
			i := findDevice(doc.StrictDevices, s.dev.ID)
			if i < 0 || doc.StrictDevices[i] != s.dev {
				return changeplan.ErrConflict
			}
			doc.StrictDevices[i].Exit = t.device.Exit
			return nil
		})
		if e != nil || updated == nil || updated.Revision != s.doc.Revision+1 {
			b.closeTrial(ctx, p.ID)
			return changeplan.ErrLocal
		}
		held := slices.Clone(s.items)
		s.items[s.index] = identityOf(t.device)
		s.items[s.index].MaintenanceReceipt = p.ID
		var active *observed
		if b.installGuard(ctx, s.items, true) == nil && b.m.backend.GuardPresent(ctx, s.items) {
			active = b.activateProbe(ctx, t, p.ID)
		}
		if active == nil {
			b.closeTrial(ctx, p.ID)
			local, cancel := context.WithTimeout(context.WithoutCancel(ctx), 4*time.Second)
			defer cancel()
			_ = b.installGuard(local, held, true)
			// Compare-and-update only what this operation wrote. Leave persisted
			// hold in place on conflict, uncertain writes, or failed recovery.
			_, _ = b.m.store.Update(local, func(doc *settings.Document) error {
				i := findDevice(doc.StrictDevices, s.dev.ID)
				if i < 0 || doc.Revision != updated.Revision || doc.StrictDevices[i] != t.device {
					return changeplan.ErrConflict
				}
				doc.StrictDevices[i] = s.dev
				return nil
			})
			return changeplan.ErrLocal
		}
		// This volatile receipt grant is minted after every activation step
		// succeeded. A persisted seal written before an error, on its own,
		// cannot authorize fresh traffic or be reconstructed on restart.
		b.m.invalidate(s.dev.ID)
		b.m.entries[s.dev.ID] = active
		delete(b.trial, p.ID)
		b.m.trigger()
		return nil
	})
}

func (b *ProductMaintenanceBackend) commitEffective(ctx context.Context, p changeplan.Plan) bool {
	if !productOperationID.MatchString(p.ID) || p.Intent.Kind != changeplan.ChangeProtectedExit || len(p.Changes) != 1 {
		return false
	}
	choice, ok := b.approved[p.Intent.TargetID][p.Intent.CandidateID]
	if !ok {
		return false
	}
	doc, e := b.m.store.Load(ctx)
	if e != nil || doc.Revision <= 0 || uint64(doc.Revision) != p.Intent.ExpectedRevision+1 {
		return false
	}
	i := findDevice(doc.StrictDevices, p.Intent.TargetID)
	if i < 0 || doc.StrictDevices[i].Exit != choice.Exit {
		return false
	}
	d := doc.StrictDevices[i]
	items, j, err := b.guard(ctx, d)
	v := b.m.entries[d.ID]
	return err == nil && items[j].allows(d, b.m.entries[d.ID], b.m.now()) && items[j].MaintenanceReceipt == p.ID &&
		v != nil && v.session != nil && v.session.Alive() && b.m.now().Before(v.lease)
}

func (b *ProductMaintenanceBackend) CommitEffective(ctx context.Context, p changeplan.Plan) (ok bool) {
	_ = b.withManager(ctx, func() error {
		ok = b.commitEffective(ctx, p)
		return nil
	})
	return
}

func (b *ProductMaintenanceBackend) closeTrial(ctx context.Context, id string) productTrial {
	t := b.trial[id]
	delete(b.trial, id)
	if v := b.m.entries[t.device.ID]; v != nil && v.trialBlock != nil && v.trialBlock.id == id {
		v.trialBlock = nil
		b.m.invalidate(t.device.ID)
	}
	if t.probe != nil {
		local, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		t.probe.Close(local)
	}
	return t
}

// Prior active settings have not been altered before durable Commit. Restore
// an old lease only after proving the original configuration, topology,
// guard, final IP and DNS again. A process restart lacks the old live
// fingerprint, so it holds the persistent guard for local inspection.
func (b *ProductMaintenanceBackend) RestoreOwned(ctx context.Context, p changeplan.Plan) error {
	return b.withManager(ctx, func() error {
		t := b.closeTrial(ctx, p.ID)
		s, e := b.held(ctx, p)
		if e != nil || t.digest != p.Digest || (t.probe != nil && t.probe.Alive()) {
			return changeplan.ErrLocal
		}
		nodes, e := b.m.nodes.Nodes(ctx)
		if e != nil {
			return changeplan.ErrLocal
		}
		old, e := buildConfig(ctx, s.doc, s.dev, nodes, b.m.resolve)
		if e != nil || sha256.Sum256(old.json) != t.old {
			return changeplan.ErrLocal
		}
		oldInstance, e := b.startProbe(ctx, s.dev, old)
		if e != nil || oldInstance == nil {
			return changeplan.ErrLocal
		}
		local, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		keep := false
		defer func() {
			if !keep {
				oldInstance.Close(local)
			}
		}()
		if verifyProductProbe(ctx, oldInstance, s.previous) != nil {
			return changeplan.ErrLocal
		}
		held := slices.Clone(s.items)
		s.items[s.index] = identityOf(s.dev)
		s.items[s.index].MaintenanceReceipt = p.ID
		var active *observed
		if b.installGuard(ctx, s.items, true) == nil && b.m.backend.GuardPresent(ctx, s.items) {
			active = b.activateProbe(ctx, productTrial{device: s.dev, next: t.old, probe: oldInstance}, p.ID)
		}
		if active == nil {
			_ = b.installGuard(local, held, true)
			return changeplan.ErrLocal
		}
		b.m.entries[s.dev.ID] = active
		keep = true
		b.m.trigger()
		return nil
	})
}

// Close destroys only private probes; any unfinished persistent hold survives.
func (b *ProductMaintenanceBackend) Close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.m.mu.Lock()
	defer b.m.mu.Unlock()
	b.closed = true
	for id := range b.trial {
		b.closeTrial(context.Background(), id)
	}
}
