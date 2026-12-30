package strictproxy

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"os"
	"sync"
	"wayfinder/internal/model"
	dp "wayfinder/internal/strictpolicy/domainpolicy"
)

// Recovery can only stage a new positive proposal. It cannot restore an
// approval, convert a fence into an empty checkpoint or grant a lease.
type domainRecoveryBackend interface {
	domainRecoveryStopped(context.Context, model.StrictDevice) bool
}

type domainRecoveryState struct {
	entry      *observed
	old        *domainEnrollment
	generation uint64
	prior      dp.ActivationKey
}

func (c *domainLocalMount) recoveryStateLocked(in DomainLocalReview, d model.StrictDevice, revision uint64) (domainRecoveryState, bool) {
	m, o := c.m, c.owner
	v := m.entries[d.ID]
	state := domainRecoveryState{entry: v, old: o.devices[d.ID], prior: m.domainReservations[d.ID]}
	if m.domainSource != o || o.fenceStates[d.ID] != domainFenceRequired || v == nil || v.view.Device != d || !v.view.ResidentGuard || v.view.State == model.StrictReady || !v.domain.required || v.domain.fenceUnknown || v.domain.uncertain || v.session != nil || v.pair != nil || v.productReceipt != "" || !v.lease.IsZero() || v.fieldGeneration != 0 || v.domain.receipt.Installed || (v.domain.last != nil && (!heldDomainInstance(v.domain.last) || v.domain.last.Alive())) {
		return state, false
	}
	for id, e := range o.devices {
		if id != d.ID && e.cp.Scope == in.Scope {
			return state, false
		}
	}
	if e := state.old; e != nil {
		state.generation = e.gen
		if e.known || !e.stickyRequired || e.key != state.prior || e.key.Config > revision || e.key.ActiveNode != string(d.Exit.Kind)+":"+d.Exit.ID || e.principal != in.Principal || e.cp.Scope != in.Scope || e.marking || e.pending != nil || e.review != nil || e.active != nil || e.receipt.Installed {
			return state, false
		}
	} else if state.prior != (dp.ActivationKey{}) {
		return state, false
	}
	return state, true
}

// Re-read the real private marker even when its existence was previously
// cached. Missing, damaged, or replaced records cannot authorize recovery.
func (c *domainLocalMount) recoveryMarker(ctx context.Context, d model.StrictDevice, prior os.FileInfo) (os.FileInfo, error) {
	b, ok := c.m.backend.(domainRecoveryBackend)
	f, real := c.owner.fence.(domainFileFence)
	if !ok || !real || f.root == nil || !b.domainRecoveryStopped(ctx, d) {
		return nil, errDomainOwner
	}
	var info os.FileInfo
	current, err := c.owner.runFenceIO(ctx, func() (bool, error) {
		name, e := domainFenceName(d.ID)
		if e != nil {
			return false, e
		}
		before, e := f.root.Lstat(name)
		if e != nil || !validDomainFenceInfo(before) || before.Mode().Perm() != 0600 || prior != nil && (!os.SameFile(prior, before) || !prior.ModTime().Equal(before.ModTime())) {
			return false, errDomainOwner
		}
		if yes, e := f.required(d.ID); e != nil || !yes {
			return false, errDomainOwner
		}
		after, e := f.root.Lstat(name)
		if e != nil || !os.SameFile(before, after) || !before.ModTime().Equal(after.ModTime()) {
			return false, errDomainOwner
		}
		info = after
		return true, nil
	})
	if err != nil || !current {
		return nil, errDomainOwner
	}
	return info, nil
}
func (c *domainLocalMount) recoverLocalDomain(ctx context.Context, in DomainLocalReview) (DomainLocalRevoke, error) {
	if in.presentBound == nil || in.authorityCurrent == nil || in.Operation != dp.ReviewLocalEdit || !in.Config.Enabled || len(in.Config.Rules) == 0 || in.authorityCurrent(ctx) != nil {
		return nil, errDomainOwner
	}
	d, rev, err := c.device(ctx, in.Device)
	if err != nil || d.Paused || !d.UpstreamConfirmed {
		return nil, errDomainOwner
	}
	m, o := c.m, c.owner
	m.mu.Lock()
	o.mu.Lock()
	state, ready := c.recoveryStateLocked(in, d, rev)
	o.mu.Unlock()
	m.mu.Unlock()
	if !ready {
		return nil, errDomainOwner
	}
	marker, err := c.recoveryMarker(ctx, d, nil)
	if err != nil {
		return nil, err
	}
	base, err := dp.NewLocalCheckpoint(in.Scope)
	if err != nil {
		return nil, errDomainOwner
	}
	review, err := makeDomainReview(base, in.Config, dp.ReviewLocalEdit, o.now)
	if err != nil {
		return nil, errDomainOwner
	}
	preview, err := buildDomainReviewPreview(in.Device, in.Principal, rev, in.Operation, base, review.draft)
	if err != nil || preview.AfterRules == 0 {
		return nil, errDomainOwner
	}
	preview.Recovery = true
	presented, err := in.presentBound(ctx, preview)
	if err != nil || dp.CheckLocalReview(review.binding, base, presented, in.Operation) != nil || in.authorityCurrent(ctx) != nil {
		return nil, errDomainOwner
	}
	plan, err := dp.BuildLocalPlan(presented.Current.Config)
	if err != nil || plan == nil || plan.Version() != review.draft.Current.Version {
		return nil, errDomainOwner
	}
	if _, err = c.recoveryMarker(ctx, d, marker); err != nil {
		return nil, err
	}
	now, currentRev, err := c.device(ctx, d.ID)
	if err != nil || now != d || currentRev != rev || in.authorityCurrent(ctx) != nil {
		return nil, errDomainOwner
	}

	// Existing enrollment and reservation stay blocked until all the exact
	// guards still match. Replace them together with a fresh pending plan.
	if !m.mu.TryLock() {
		return nil, errDomainOwner
	}
	defer m.mu.Unlock()
	o.mu.Lock()
	defer o.mu.Unlock()
	live, ready := c.recoveryStateLocked(in, d, rev)
	if !ready || live != state || !domainContext(ctx) || o.now().Before(review.prepared) || !o.now().Before(review.until) {
		return nil, errDomainOwner
	}
	gen, err := o.serial()
	if err != nil {
		return nil, err
	}
	// Mix a fresh local epoch into the first recovered reservation after a
	// restart. A historical key must never become a new runtime capability.
	if state.old == nil {
		var epoch [8]byte
		rand.Read(epoch[:])
		m.domainSerial = max(m.domainSerial, binary.BigEndian.Uint64(epoch[:])>>12)
	}
	next, err := m.reserveDomainActivationLocked(d, rev, &state.prior)
	if err != nil {
		return nil, err
	}
	o.devices[d.ID] = &domainEnrollment{key: next, principal: in.Principal, cp: base, gen: gen, known: true, stickyRequired: true,
		pending: &domainPending{plan: plan, draft: copyDomainCheckpoint(presented), prepared: review.prepared, until: review.until}}
	m.trigger()
	var once sync.Once
	return func(c context.Context) bool {
		if !domainContext(c) {
			return false
		}
		revoked := false
		once.Do(func() {
			revoked = o.revoke(next, in.Principal)
			if revoked {
				m.trigger()
			}
		})
		return revoked
	}, nil
}
