package strictproxy

import (
	"context"
	"errors"
	"math"
	"reflect"
	"slices"
	"sync"
	"time"

	dp "wayfinder/internal/strictpolicy/domainpolicy"
)

type domainActivationSource interface {
	DomainSnapshot(context.Context, dp.ActivationKey) (dp.ActivationSnapshot, error)
	ConfirmDomainInstall(context.Context, dp.ActivationSnapshot, instance) (dp.ActivationReceipt, error)
	DomainReceiptCurrent(context.Context, dp.ActivationReceipt) bool
}

// Optional private adapters used by manager's trusted selection and stop path.
type domainActivationSelection interface {
	DomainSelectedKey(device, activeNode string, config uint64) (key dp.ActivationKey, required, exact bool)
}
type domainActivationStopSource interface {
	ConfirmDomainStop(context.Context, dp.ActivationKey, uint64, instance) error
}

var errDomainOwner = errors.New("trusted domain policy owner or current confirmation required")

const domainReviewLifetime = 2 * time.Minute

// A witness comes solely from the injected trusted backend reader for the exact
// session passed to it. Installation and health are distinct requirements.
type domainInstallWitness struct {
	key                dp.ActivationKey
	generation         uint64
	version            string
	installed, healthy bool
}

type domainInstallReader func(context.Context, instance) (domainInstallWitness, error)

// A non-nil enrollment fence is stricter on recreation: a fence only blocks
// blank registration, never authorizes a plan or restores a receipt.
type domainEnrollmentFence interface {
	required(string) (bool, error)
	markRequired(string) error
}

type domainOwner struct {
	mu          sync.Mutex
	now         func() time.Time
	read        domainInstallReader
	fence       domainEnrollmentFence
	devices     map[string]*domainEnrollment
	fenceStates map[string]domainFenceState
	fenceSlot   chan struct{}
	next        uint64
}

// newLocalDomainOwner is intentionally not registered by package initialization,
// HTTP, CLI, preview, or the settings store. Only trusted assembly may retain it.
func newLocalDomainOwner(now func() time.Time, read domainInstallReader, fence domainEnrollmentFence) *domainOwner {
	if now == nil {
		now = time.Now
	}
	return &domainOwner{now: now, read: read, fence: fence, devices: make(map[string]*domainEnrollment),
		fenceStates: make(map[string]domainFenceState), fenceSlot: make(chan struct{}, 1)}
}

type domainEnrollment struct {
	key                   dp.ActivationKey
	principal             string
	cp                    dp.LocalCheckpoint
	gen                   uint64
	known, stickyRequired bool
	marking               bool
	review                *domainReview
	pending               *domainPending
	receipt               dp.ActivationReceipt
	active                instance
	activePlan            *dp.LocalPlan
}

type domainReview struct {
	binding         dp.LocalReviewBinding
	key, next       dp.ActivationKey
	baseGeneration  uint64
	draft           dp.LocalCheckpoint
	op              dp.LocalReviewOperation
	until, prepared time.Time
}

type domainPending struct {
	plan            *dp.LocalPlan
	draft           dp.LocalCheckpoint
	until, prepared time.Time
	probing         bool
}

func validDomainKey(k dp.ActivationKey) bool {
	return idPattern.MatchString(k.Device) && k.ActiveNode != "" && k.Config != 0 && k.Instance != 0
}

func heldDomainInstance(p instance) bool {
	v := reflect.ValueOf(p)
	return v.IsValid() && v.Kind() == reflect.Pointer && !v.IsNil()
}

func sameDomainInstance(a, b instance) bool {
	if !heldDomainInstance(a) || !heldDomainInstance(b) || reflect.TypeOf(a) != reflect.TypeOf(b) {
		return false
	}
	v := reflect.ValueOf(a)
	return v.Comparable() && reflect.ValueOf(b).Comparable() && a == b
}

func domainContext(ctx context.Context) bool { return ctx != nil && ctx.Err() == nil }

func copyDomainCheckpoint(cp dp.LocalCheckpoint) dp.LocalCheckpoint {
	copyRules := func(set dp.VersionedLocalRules) dp.VersionedLocalRules {
		set.Config.Rules = slices.Clone(set.Config.Rules)
		set.Config.Exceptions = slices.Clone(set.Config.Exceptions)
		return set
	}
	cp.Current = copyRules(cp.Current)
	if cp.Previous != nil {
		p := copyRules(*cp.Previous)
		cp.Previous = &p
	}
	return cp
}

func (o *domainOwner) serial() (uint64, error) {
	if o.next == math.MaxUint64 {
		return 0, errDomainOwner
	}
	o.next++
	return o.next, nil
}

// register is local trusted enrollment for one already authenticated principal
// and current single-outlet binding. It cannot overwrite a previous identity.
// Existing CLI checkpoints are advisory and never an enrollment input.
func (o *domainOwner) register(k dp.ActivationKey, principal string, scope dp.LocalScope) error {
	_, _, err := o.registerDomainEnrollment(k, principal, scope)
	return err
}

// Return the exact freshly created record and serial for conditional,
// same-session cleanup. Other callers retain the original registration API.
func (o *domainOwner) registerDomainEnrollment(k dp.ActivationKey, principal string, scope dp.LocalScope) (*domainEnrollment, uint64, error) {
	if o == nil || !validDomainKey(k) || principal == "" {
		return nil, 0, errDomainOwner
	}
	cp, err := dp.NewLocalCheckpoint(scope)
	if err != nil {
		return nil, 0, err
	}
	if o.fence != nil {
		_ = o.primeDomainDevice(context.Background(), k.Device)
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.devices[k.Device] != nil {
		return nil, 0, errDomainOwner
	}
	for _, e := range o.devices {
		if e.cp.Scope == scope {
			return nil, 0, errDomainOwner
		}
	}
	if o.fence != nil && o.fenceStates[k.Device] != domainFenceAbsent {
		return nil, 0, errDomainOwner
	}
	n, err := o.serial()
	if err != nil {
		return nil, 0, err
	}
	e := &domainEnrollment{key: k, principal: principal, cp: cp, gen: n, known: true}
	o.devices[k.Device] = e
	return e, n, nil
}

func (o *domainOwner) byKey(k dp.ActivationKey) *domainEnrollment {
	e := o.devices[k.Device]
	if e == nil || e.key != k {
		return nil
	}
	return e
}

// invalidate retains the selected policy requirement and checkpoint, never
// drops to a rule-free known configuration, and invalidates every old receipt.
func (o *domainOwner) invalidate(e *domainEnrollment) {
	e.stickyRequired = e.stickyRequired || e.cp.Current.Version != "" || e.pending != nil
	e.known = false
	e.marking = false
	e.review = nil
	e.pending = nil
	e.receipt = dp.ActivationReceipt{}
	e.active = nil
	e.activePlan = nil
	if n, err := o.serial(); err == nil {
		e.gen = n
	}
}

func (o *domainOwner) revoke(k dp.ActivationKey, principal string) bool {
	if o == nil {
		return false
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	e := o.byKey(k)
	if e == nil || principal != e.principal {
		return false
	}
	o.invalidate(e)
	return true
}

// prepare runs only after a trusted owner presentation. requested is detached
// from every pending decision; the review pointer is a one-use local capability.
func (o *domainOwner) prepareFor(k dp.ActivationKey, next dp.ActivationKey, principal string, requested dp.Config, op dp.LocalReviewOperation) (*domainReview, dp.LocalCheckpoint, error) {
	if o == nil {
		return nil, dp.LocalCheckpoint{}, errDomainOwner
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	e := o.byKey(k)
	if e == nil || e.principal != principal || !e.known || e.pending != nil || e.review != nil || e.marking ||
		!validDomainKey(next) || next.Device != k.Device || next.Config < k.Config ||
		(next != k && next.Instance <= k.Instance) || (next == k && e.active != nil) {
		return nil, dp.LocalCheckpoint{}, errDomainOwner
	}
	r, err := makeDomainReview(e.cp, requested, op, o.now)
	if err != nil {
		return nil, dp.LocalCheckpoint{}, err
	}
	r.key, r.next, r.baseGeneration = k, next, e.gen
	e.review = r
	return r, copyDomainCheckpoint(r.draft), nil
}

// Construct a detached review from an exact checkpoint, with the original
// preparation deadline. No enrollment, reservation or durable write occurs.
func makeDomainReview(cp dp.LocalCheckpoint, requested dp.Config, op dp.LocalReviewOperation, now func() time.Time) (*domainReview, error) {
	base, err := cp.Anchor()
	if err != nil {
		return nil, err
	}
	var draft dp.LocalCheckpoint
	switch op {
	case dp.ReviewLocalEdit:
		draft, err = dp.PrepareLocalChange(cp, base, requested)
	case dp.ReviewLocalRollback:
		if requested.Enabled || len(requested.Rules) != 0 || len(requested.Exceptions) != 0 {
			return nil, errDomainOwner
		}
		draft, err = dp.PrepareLocalRollback(cp, base)
	default:
		return nil, errDomainOwner
	}
	if err != nil {
		return nil, err
	}
	if draft.Current.Version == cp.Current.Version {
		return nil, errDomainOwner
	}
	binding, err := dp.BindLocalReview(cp, draft, op)
	if err != nil {
		return nil, err
	}
	at := now()
	return &domainReview{binding: binding, draft: copyDomainCheckpoint(draft), op: op, until: at.Add(domainReviewLifetime), prepared: at}, nil
}

// approve checks the exact trusted key, principal, original retained review,
// live base and presented complete draft; it consumes a matching review once.
// The caller closes the old runtime before trying the next snapshot.
func (o *domainOwner) approve(ctx context.Context, k dp.ActivationKey, principal string, r *domainReview, presented dp.LocalCheckpoint) error {
	if o == nil || !domainContext(ctx) {
		return errDomainOwner
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	e := o.byKey(k)
	if e == nil || !e.known || e.principal != principal || r == nil || e.review != r || e.pending != nil || e.marking {
		return errDomainOwner
	}
	e.review = nil
	now := o.now()
	if r.key != k || r.baseGeneration != e.gen || now.Before(r.prepared) || !now.Before(r.until) {
		return errDomainOwner
	}
	if err := dp.CheckLocalReview(r.binding, e.cp, presented, r.op); err != nil {
		return err
	}
	if err := dp.CheckLocalReview(r.binding, e.cp, r.draft, r.op); err != nil {
		return err
	}
	p, err := dp.BuildLocalPlan(r.draft.Current.Config)
	if err != nil {
		return err
	}
	if (p == nil) != (r.draft.Current.Version == "") || (p != nil && p.Version() != r.draft.Current.Version) {
		return errDomainOwner
	}
	if o.fence != nil && p != nil {
		// Publish a blocking transition before slow storage. A stale read
		// must never replace this requirement with an absence.
		e.marking = true
		e.stickyRequired = true
		o.fenceStates[k.Device] = domainFenceRequired
		o.mu.Unlock()
		_, err = o.runFenceIO(ctx, func() (bool, error) { return true, o.fence.markRequired(k.Device) })
		o.mu.Lock()
		if o.byKey(k) != e || !e.marking || e.gen != r.baseGeneration || !e.known {
			return errDomainOwner
		}
		e.marking = false
		now = o.now()
		if err != nil || !domainContext(ctx) || now.Before(r.prepared) || !now.Before(r.until) {
			o.invalidate(e)
			if err != nil {
				return err
			}
			return errDomainOwner
		}
	}
	if !domainContext(ctx) {
		o.invalidate(e)
		e.stickyRequired = e.stickyRequired || p != nil
		return errDomainOwner
	}
	n, err := o.serial()
	if err != nil {
		o.invalidate(e)
		return err
	}
	e.gen = n
	e.key = r.next
	e.receipt = dp.ActivationReceipt{}
	e.pending = &domainPending{plan: p, draft: r.draft, until: r.until, prepared: r.prepared}
	e.stickyRequired = e.stickyRequired || p != nil
	return nil
}

func (o *domainOwner) cancelReview(k dp.ActivationKey, principal string, r *domainReview) bool {
	if o == nil || r == nil {
		return false
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	e := o.byKey(k)
	if e == nil || e.principal != principal || e.review != r {
		return false
	}
	e.review = nil
	return true
}

func (o *domainOwner) expirePending(e *domainEnrollment) {
	if p := e.pending; p != nil {
		now := o.now()
		if now.Before(p.prepared) || !now.Before(p.until) {
			o.invalidate(e)
		}
	}
}

// DomainSelectedKey supplies only the already registered reservation, never a
// newly derived identity or authorization. A lost reservation stays required.
func (o *domainOwner) DomainSelectedKey(device, activeNode string, config uint64) (dp.ActivationKey, bool, bool) {
	if o == nil {
		return dp.ActivationKey{}, false, false
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	e := o.devices[device]
	if e == nil {
		return dp.ActivationKey{}, o.fence != nil && o.fenceStates[device] != domainFenceAbsent, false
	}
	o.expirePending(e)
	if e.key.ActiveNode != activeNode || e.key.Config != config || !validDomainKey(e.key) {
		return dp.ActivationKey{}, e.stickyRequired, false
	}
	return e.key, e.stickyRequired, true
}

func (o *domainOwner) DomainSnapshot(ctx context.Context, k dp.ActivationKey) (dp.ActivationSnapshot, error) {
	s := dp.ActivationSnapshot{Key: k}
	if o == nil || !domainContext(ctx) {
		return s, errDomainOwner
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	e := o.byKey(k)
	if e == nil {
		if prior := o.devices[k.Device]; prior != nil {
			// An out-of-date report cannot invalidate a newer selected key.
			s.Required = prior.stickyRequired
		} else {
			s.Required = o.fence != nil && o.fenceStates[k.Device] != domainFenceAbsent
		}
		return s, errDomainOwner
	}
	o.expirePending(e)
	s.Generation = e.gen
	if !e.known || e.marking {
		s.Required = e.stickyRequired
		return s, errDomainOwner
	}
	s.Known = true
	switch {
	case e.pending != nil:
		// A pending transition to off is still a transition; never allow the
		// snapshot alone to clear a previously installed requirement.
		if e.pending.plan == nil && e.cp.Current.Version != "" {
			s.Known = false
			s.Required = true
			return s, errDomainOwner
		}
		s.Plan = e.pending.plan
	case e.cp.Current.Version != "":
		p := e.activePlan
		if p == nil || p.Version() != e.cp.Current.Version {
			o.invalidate(e)
			s.Known = false
			s.Required = true
			return s, errDomainOwner
		}
		s.Plan = p
	}
	s.Required = s.Plan != nil
	return s, nil
}

// ConfirmDomainStop completes an explicitly reviewed move to off only after the
// caller demonstrably stopped the exact previous instance. It never opens a
// lease. R does not close or start instances; the manager owns that operation.
func (o *domainOwner) ConfirmDomainStop(ctx context.Context, k dp.ActivationKey, gen uint64, old instance) error {
	if o == nil || !domainContext(ctx) || !heldDomainInstance(old) || old.Alive() {
		return errDomainOwner
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	e := o.byKey(k)
	if e == nil {
		return errDomainOwner
	}
	o.expirePending(e)
	if e.pending == nil || e.pending.plan != nil || e.gen != gen || !e.known || !sameDomainInstance(e.active, old) {
		return errDomainOwner
	}
	e.cp = e.pending.draft
	e.pending = nil
	e.active = nil
	e.activePlan = nil
	return nil
}

func (o *domainOwner) ConfirmDomainInstall(ctx context.Context, s dp.ActivationSnapshot, session instance) (dp.ActivationReceipt, error) {
	var empty dp.ActivationReceipt
	if o == nil || !domainContext(ctx) || !heldDomainInstance(session) || o.read == nil || !s.Known || !s.Required || s.Plan == nil {
		return empty, errDomainOwner
	}
	o.mu.Lock()
	e := o.byKey(s.Key)
	if e == nil {
		o.mu.Unlock()
		return empty, errDomainOwner
	}
	o.expirePending(e)
	p := e.pending
	if p == nil || !e.known || e.gen != s.Generation || p.plan != s.Plan || p.probing {
		o.mu.Unlock()
		return empty, errDomainOwner
	}
	if e.active != nil && sameDomainInstance(e.active, session) {
		o.mu.Unlock()
		return empty, errDomainOwner
	}
	p.probing = true
	prior := e.active
	o.mu.Unlock()
	var w domainInstallWitness
	var err error
	priorStopped := prior == nil || !prior.Alive()
	if priorStopped && session.Alive() {
		w, err = o.read(ctx, session)
	}
	alive := session.Alive()
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.byKey(s.Key) != e || e.pending != p || e.gen != s.Generation {
		return empty, errDomainOwner
	}
	o.expirePending(e)
	if e.pending != p {
		return empty, errDomainOwner
	}
	if err != nil || !priorStopped || !domainContext(ctx) || !alive || !w.installed || !w.healthy || w.key != s.Key || w.generation != s.Generation || w.version != p.plan.Version() {
		o.invalidate(e)
		return empty, errDomainOwner
	}
	e.cp = p.draft
	e.pending = nil
	e.active = session
	e.activePlan = p.plan
	e.receipt = dp.NewActivationReceipt(s.Key, s.Generation, w.version)
	return e.receipt, nil
}

func (o *domainOwner) DomainReceiptCurrent(ctx context.Context, r dp.ActivationReceipt) bool {
	if o == nil || !domainContext(ctx) {
		return false
	}
	o.mu.Lock()
	e := o.byKey(r.Key)
	if e == nil || !e.known || e.marking || e.pending != nil || !e.receipt.Same(r) {
		o.mu.Unlock()
		return false
	}
	active := e.active
	o.mu.Unlock()
	if !heldDomainInstance(active) || !active.Alive() {
		return false
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	return domainContext(ctx) && o.byKey(r.Key) == e && e.known && !e.marking && e.pending == nil && e.receipt.Same(r)
}

// domainLegacyCurrent rechecks the selected owner's process-local state
// after a potentially slow legacy backend operation, without filesystem I/O.
func (o *domainOwner) domainLegacyCurrent(device, node string, revision uint64) bool {
	if o == nil {
		return false
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	e := o.devices[device]
	if e == nil {
		return o.fence == nil || o.fenceStates[device] == domainFenceAbsent
	}
	o.expirePending(e)
	if !e.known || e.marking || e.pending != nil || e.cp.Current.Version != "" {
		return false
	}
	return !e.stickyRequired || (e.key.ActiveNode == node && e.key.Config == revision)
}
