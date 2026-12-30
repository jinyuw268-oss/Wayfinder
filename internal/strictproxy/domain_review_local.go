package strictproxy

import (
	"context"
	"sync"

	"wayfinder/internal/model"
	"wayfinder/internal/ports"
	dp "wayfinder/internal/strictpolicy/domainpolicy"
)

// Bind the review callback only to an explicitly provided, trusted local
// authority. The authority is distinct from the independently provisioned
// runtime fact provider; implementing both interfaces is not evidence.
func bindLocalDomainReview(ctx context.Context, env *ports.Env, m *manager, o *domainOwner) error {
	if !domainContext(ctx) || env == nil || m == nil || o == nil {
		return errDomainOwner
	}
	a, err := ports.Lookup[DomainLocalReviewAuthority](env.Hub)
	if err != nil || a == nil {
		return nil
	}
	ctl := &domainLocalMount{m: m, owner: o}
	return a.BindLocalDomainReview(ctx, ctl.review)
}

// A presentation session is detached from the authoritative enrollment and
// reservation maps until the local authority has returned the exact approved
// draft. The review's original deadline and complete version binding are
// kept even when allocation is deferred.
type localDomainReviewSession struct {
	before     dp.ActivationKey
	prior      *domainEnrollment
	generation uint64
	base       dp.LocalCheckpoint
	review     *domainReview
}

func (c *domainLocalMount) beginReview(ctx context.Context, in DomainLocalReview, d model.StrictDevice, rev uint64) (localDomainReviewSession, error) {
	var s localDomainReviewSession
	o := c.owner
	// Recheck the pinned requirement using the original bounded preparation
	// path, never inside the manager or owner lock.
	if o.fence != nil {
		_ = o.primeDomainDevice(ctx, d.ID)
	}
	c.m.mu.Lock()
	defer c.m.mu.Unlock()
	o.mu.Lock()
	defer o.mu.Unlock()
	if !domainContext(ctx) || c.m.domainSource != o {
		return s, errDomainOwner
	}
	s.before = c.m.domainReservations[d.ID]
	if e := o.devices[d.ID]; e != nil {
		if s.before != e.key || e.key.Config > rev || e.principal != in.Principal || e.cp.Scope != in.Scope ||
			!e.known || e.pending != nil || e.marking || e.review != nil {
			return s, errDomainOwner
		}
		s.prior, s.generation, s.base = e, e.gen, copyDomainCheckpoint(e.cp)
	} else {
		if s.before.Instance != 0 || o.fence != nil && o.fenceStates[d.ID] != domainFenceAbsent {
			return s, errDomainOwner
		}
		for _, e := range o.devices {
			if e.cp.Scope == in.Scope {
				return s, errDomainOwner
			}
		}
		cp, err := dp.NewLocalCheckpoint(in.Scope)
		if err != nil {
			return s, err
		}
		s.base = cp
	}
	r, err := makeDomainReview(s.base, in.Config, in.Operation, o.now)
	if err != nil {
		return s, err
	}
	s.review = r
	return s, nil
}

// Attach an already presented proposal to the existing owner approval path.
// Registration and reservation are both delayed until after presentation. A
// failed attach cannot erase another principal or a previously approved key.
func (c *domainLocalMount) attachReview(ctx context.Context, s localDomainReviewSession, in DomainLocalReview, next dp.ActivationKey, created *domainEnrollment) (dp.ActivationKey, error) {
	m, o := c.m, c.owner
	m.mu.Lock()
	defer m.mu.Unlock()
	o.mu.Lock()
	defer o.mu.Unlock()
	r := s.review
	e := o.devices[next.Device]
	if !domainContext(ctx) || m.domainSource != o || m.domainReservations[next.Device] != next || r == nil || e == nil ||
		e.principal != in.Principal || e.cp.Scope != in.Scope || !e.known || e.pending != nil || e.marking || e.review != nil ||
		next.Config < e.key.Config {
		return dp.ActivationKey{}, errDomainOwner
	}
	if s.prior == nil {
		if e != created || e.key != next || !o.discardableBlank(e) {
			return dp.ActivationKey{}, errDomainOwner
		}
	} else if e != s.prior || e.key != s.before || e.gen != s.generation || next.Instance <= e.key.Instance {
		return dp.ActivationKey{}, errDomainOwner
	}
	before, err := e.cp.Anchor()
	if err != nil {
		return dp.ActivationKey{}, err
	}
	base, err := s.base.Anchor()
	if err != nil || before != base || o.now().Before(r.prepared) || !o.now().Before(r.until) {
		return dp.ActivationKey{}, errDomainOwner
	}
	r.key, r.next, r.baseGeneration = e.key, next, e.gen
	e.review = r
	return e.key, nil
}

// discardableBlank is only used under the owner's mutex. A requirement
// marker, an uncertain/retired owner, an active/old receipt, any retained
// version or pending approval makes a record non-discardable. Never erase a
// durable fence, including when writing it may have started.
func (o *domainOwner) discardableBlank(e *domainEnrollment) bool {
	return e != nil && e.known && !e.stickyRequired && !e.marking && e.review == nil && e.pending == nil &&
		e.active == nil && e.activePlan == nil && e.receipt == (dp.ActivationReceipt{}) &&
		e.cp.Revision == 0 && e.cp.Current.Version == "" && e.cp.Previous == nil &&
		(o.fence == nil || o.fenceStates[e.key.Device] == domainFenceAbsent)
}

// A failed confirmation restores only its own reservation. If the owner has
// entered durable protection or another binding has taken over, do not treat
// it as blank. Never decrement the manager or owner serial, remove a user
// file, or restore authorization from a review draft.
func (c *domainLocalMount) releaseUncommitted(s localDomainReviewSession, next dp.ActivationKey, created *domainEnrollment, createdGeneration uint64) {
	m, o := c.m, c.owner
	m.mu.Lock()
	defer m.mu.Unlock()
	o.mu.Lock()
	defer o.mu.Unlock()
	if m.domainSource != o || m.domainReservations[next.Device] != next {
		return
	}
	e := o.devices[next.Device]
	if s.prior == nil {
		if e != nil {
			if e != created || e.key != next || e.gen != createdGeneration || !o.discardableBlank(e) {
				return
			}
			delete(o.devices, next.Device)
		}
		delete(m.domainReservations, next.Device)
		return
	}
	if e == s.prior && e.key == s.before {
		m.domainReservations[next.Device] = s.before
	}
}

func (c *domainLocalMount) review(ctx context.Context, in DomainLocalReview) (DomainLocalRevoke, error) {
	if !domainContext(ctx) || (in.Present == nil) == (in.presentBound == nil) || in.Principal == "" || in.Scope == (dp.LocalScope{}) ||
		(in.Operation != dp.ReviewLocalEdit && in.Operation != dp.ReviewLocalRollback) || !c.reviewing.CompareAndSwap(false, true) {
		return nil, errDomainOwner
	}
	defer c.reviewing.Store(false)
	if in.recovery {
		return c.recoverLocalDomain(ctx, in)
	}
	d, rev, err := c.device(ctx, in.Device)
	if err != nil {
		return nil, err
	}
	s, err := c.beginReview(ctx, in, d, rev)
	if err != nil {
		return nil, err
	}
	// Never hold the owner or manager lock across a trusted human presentation.
	var presented dp.LocalCheckpoint
	if in.presentBound != nil {
		preview, e := buildDomainReviewPreview(d.ID, in.Principal, rev, in.Operation, s.base, s.review.draft)
		if e != nil {
			return nil, e
		}
		presented, err = in.presentBound(ctx, preview)
	} else {
		presented, err = in.Present(ctx, copyDomainCheckpoint(s.review.draft))
	}
	if err != nil {
		return nil, err
	}
	if !domainContext(ctx) || dp.CheckLocalReview(s.review.binding, s.base, presented, s.review.op) != nil ||
		c.owner.now().Before(s.review.prepared) || !c.owner.now().Before(s.review.until) {
		return nil, errDomainOwner
	}
	now, revision, err := c.device(ctx, in.Device)
	if err != nil || rev != revision || now.Exit != d.Exit {
		return nil, errDomainOwner
	}
	if in.authorityCurrent != nil && in.authorityCurrent(ctx) != nil {
		return nil, errDomainOwner
	}
	next, err := c.m.reserveDomainActivationExpected(d, rev, &s.before)
	if err != nil {
		return nil, err
	}
	var created *domainEnrollment
	var createdGeneration uint64
	committed := false
	defer func() {
		if !committed {
			c.releaseUncommitted(s, next, created, createdGeneration)
		}
	}()
	if s.prior == nil {
		created, createdGeneration, err = c.owner.registerDomainEnrollment(next, in.Principal, in.Scope)
		if err != nil {
			return nil, err
		}
	}
	key, err := c.attachReview(ctx, s, in, next, created)
	if err != nil {
		return nil, err
	}
	defer c.owner.cancelReview(key, in.Principal, s.review)
	if in.authorityCurrent != nil && in.authorityCurrent(ctx) != nil {
		return nil, errDomainOwner
	}
	if err = c.owner.approve(ctx, key, in.Principal, s.review, presented); err != nil {
		return nil, err
	}
	committed = true
	c.m.trigger()
	principal := in.Principal
	var once sync.Once
	return func(ctx context.Context) bool {
		if !domainContext(ctx) {
			return false
		}
		revoked := false
		once.Do(func() {
			revoked = c.owner.revoke(next, principal)
			if revoked {
				c.m.trigger()
			}
		})
		return revoked
	}, nil
}
