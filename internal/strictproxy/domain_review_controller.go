package strictproxy

import (
	"context"
	"reflect"
	"sync"
	"sync/atomic"

	"wayfinder/internal/ports"
	dp "wayfinder/internal/strictpolicy/domainpolicy"
)

// These dependencies must be provisioned by an authenticated local process
// authority and trusted human presentation layer, never request parameters.
// No default registrar, HTTP, CLI, on-disk policy or network listener supplies
// them. The binding includes the presently selected exact device/scope.
type DomainLocalAdministrator interface {
	CurrentDomainAdministrator(context.Context) (DomainLocalAdministratorBinding, error)
}
type DomainLocalAdministratorBinding struct {
	Device, Principal string
	Scope             dp.LocalScope
	Session           [32]byte
}
type DomainLocalPresenter interface {
	PresentDomainReview(context.Context, DomainLocalReviewPreview, func(DomainLocalReviewPreview) error) error
}

// Preview is detached policy intent; none of these counts represents an
// installation, measured denial, or transport permission.
type DomainLocalReviewPreview struct {
	Recovery                                                   bool
	Device, Principal                                          string
	ConfigRevision                                             uint64
	Operation                                                  dp.LocalReviewOperation
	Base, Draft                                                dp.LocalCheckpoint
	BeforeRules, BeforeExceptions, AfterRules, AfterExceptions int
}

type DomainLocalReviewController struct {
	lifetime  context.Context
	cancel    context.CancelFunc
	auth      DomainLocalAdministrator
	presenter DomainLocalPresenter
	binding   DomainLocalAdministratorBinding
	busy      atomic.Bool
	mu        sync.Mutex
	review    func(context.Context, DomainLocalReview) (DomainLocalRevoke, error)
	bound     bool
}

var _ DomainLocalReviewAuthority = (*DomainLocalReviewController)(nil)

func nilLocalSource(v any) bool {
	if v == nil {
		return true
	}
	x := reflect.ValueOf(v)
	switch x.Kind() {
	case reflect.Pointer, reflect.Interface, reflect.Func, reflect.Map, reflect.Chan, reflect.Slice:
		return x.IsNil()
	}
	return false
}
func validDomainAdministrator(b DomainLocalAdministratorBinding) bool {
	return idPattern.MatchString(b.Device) && b.Principal != "" && b.Scope != (dp.LocalScope{}) && b.Session != ([32]byte{})
}
func NewDomainLocalReviewController(ctx context.Context, a DomainLocalAdministrator, p DomainLocalPresenter) (*DomainLocalReviewController, error) {
	if !domainContext(ctx) || nilLocalSource(a) || nilLocalSource(p) {
		return nil, errDomainOwner
	}
	b, err := a.CurrentDomainAdministrator(ctx)
	if err != nil || !validDomainAdministrator(b) || !domainContext(ctx) {
		return nil, errDomainOwner
	}
	life, cancel := context.WithCancel(ctx)
	return &DomainLocalReviewController{lifetime: life, cancel: cancel, auth: a, presenter: p, binding: b}, nil
}
func (c *DomainLocalReviewController) current(ctx context.Context) error {
	if c == nil || !domainContext(ctx) || !domainContext(c.lifetime) || nilLocalSource(c.auth) || nilLocalSource(c.presenter) {
		return errDomainOwner
	}
	actual, err := c.auth.CurrentDomainAdministrator(ctx)
	if err != nil || actual != c.binding || !domainContext(c.lifetime) || !domainContext(ctx) {
		return errDomainOwner
	}
	return nil
}

// Only the owning product's explicit trusted local assembly calls this
// function, before modules start. No generic endpoint or command exposes it.
func RegisterDomainLocalReviewController(hub *ports.Hub, c *DomainLocalReviewController) error {
	if hub == nil || c == nil || c.current(c.lifetime) != nil {
		return errDomainOwner
	}
	if _, err := ports.Lookup[DomainLocalReviewAuthority](hub); err == nil {
		return errDomainOwner
	}
	ports.Provide[DomainLocalReviewAuthority](hub, c)
	return nil
}
func (c *DomainLocalReviewController) BindLocalDomainReview(ctx context.Context, f func(context.Context, DomainLocalReview) (DomainLocalRevoke, error)) error {
	if f == nil || c.current(ctx) != nil {
		return errDomainOwner
	}
	c.mu.Lock()
	if c.bound || !domainContext(c.lifetime) || !domainContext(ctx) {
		c.mu.Unlock()
		return errDomainOwner
	}
	c.review = f
	c.bound = true
	c.mu.Unlock()
	context.AfterFunc(ctx, c.Exit)
	return nil
}

// Exit revokes only this local editing session. It is deliberately not a
// rule-disable or a previously approved runtime withdrawal.
func (c *DomainLocalReviewController) Exit() {
	if c == nil || c.cancel == nil {
		return
	}
	c.cancel()
	c.mu.Lock()
	c.review = nil
	c.mu.Unlock()
}

// Bound reports whether the live local host actually acquired a mounted
// review callback. A missing private owner directory cannot enable editing.
func (c *DomainLocalReviewController) Bound(ctx context.Context) bool {
	if c == nil || c.current(ctx) != nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.bound && c.review != nil && domainContext(c.lifetime)
}
func (c *DomainLocalReviewController) Edit(ctx context.Context, cfg dp.Config) (DomainLocalRevoke, error) {
	return c.request(ctx, dp.ReviewLocalEdit, cfg, false)
}
func (c *DomainLocalReviewController) Rollback(ctx context.Context) (DomainLocalRevoke, error) {
	return c.request(ctx, dp.ReviewLocalRollback, dp.Config{}, false)
}

// Recover always needs a new, non-empty human review in the authenticated
// local terminal. Neither an ordinary edit nor a stored checkpoint can
// re-enroll a fenced device.
func (c *DomainLocalReviewController) Recover(ctx context.Context, cfg dp.Config) (DomainLocalRevoke, error) {
	if c == nil {
		return nil, errDomainOwner
	}
	_, session := c.auth.(*DomainLocalAdminSession)
	_, private := c.presenter.(*DomainLocalHumanPresenter)
	if !session || !private || !cfg.Enabled || len(cfg.Rules) == 0 {
		return nil, errDomainOwner
	}
	return c.request(ctx, dp.ReviewLocalEdit, cfg, true)
}
func (c *DomainLocalReviewController) request(ctx context.Context, op dp.LocalReviewOperation, cfg dp.Config, recovery bool) (DomainLocalRevoke, error) {
	if c.current(ctx) != nil || !c.busy.CompareAndSwap(false, true) {
		return nil, errDomainOwner
	}
	defer c.busy.Store(false)
	c.mu.Lock()
	callback := c.review
	c.mu.Unlock()
	if callback == nil {
		return nil, errDomainOwner
	}
	call, cancel := context.WithCancel(ctx)
	unbind := context.AfterFunc(c.lifetime, cancel)
	defer func() { unbind(); cancel() }()
	b := c.binding
	revoke, err := callback(call, DomainLocalReview{
		Device: b.Device, Principal: b.Principal, Scope: b.Scope, Config: cfg, Operation: op,
		presentBound: func(ctx context.Context, v DomainLocalReviewPreview) (dp.LocalCheckpoint, error) {
			if v.Recovery != recovery {
				return dp.LocalCheckpoint{}, errDomainOwner
			}
			return c.present(ctx, v)
		}, authorityCurrent: c.current, recovery: recovery,
	})
	if err != nil {
		return nil, err
	}
	if revoke == nil {
		return nil, errDomainOwner
	}
	// The returned capability still requires the original authenticated local
	// editing session. Never turn exit into implicit disable or a new grant.
	return func(ctx context.Context) bool {
		if c.current(ctx) != nil {
			return false
		}
		return revoke(ctx)
	}, nil
}
func cloneDomainReviewPreview(p DomainLocalReviewPreview) DomainLocalReviewPreview {
	p.Base = copyDomainCheckpoint(p.Base)
	p.Draft = copyDomainCheckpoint(p.Draft)
	return p
}
func buildDomainReviewPreview(d, principal string, rev uint64, op dp.LocalReviewOperation, base, draft dp.LocalCheckpoint) (DomainLocalReviewPreview, error) {
	p := DomainLocalReviewPreview{Device: d, Principal: principal, ConfigRevision: rev, Operation: op, Base: copyDomainCheckpoint(base), Draft: copyDomainCheckpoint(draft)}
	before, err := dp.BuildLocalPlan(base.Current.Config)
	if err != nil {
		return DomainLocalReviewPreview{}, err
	}
	after, err := dp.BuildLocalPlan(draft.Current.Config)
	if err != nil {
		return DomainLocalReviewPreview{}, err
	}
	p.BeforeRules, p.BeforeExceptions = before.Counters()
	p.AfterRules, p.AfterExceptions = after.Counters()
	return p, nil
}
func (c *DomainLocalReviewController) present(ctx context.Context, p DomainLocalReviewPreview) (dp.LocalCheckpoint, error) {
	if c.current(ctx) != nil || p.Device != c.binding.Device || p.Principal != c.binding.Principal || p.Base.Scope != c.binding.Scope ||
		p.Draft.Scope != c.binding.Scope || p.ConfigRevision == 0 {
		return dp.LocalCheckpoint{}, errDomainOwner
	}
	retained := cloneDomainReviewPreview(p)
	original, err := dp.BindLocalReview(retained.Base, retained.Draft, retained.Operation)
	if err != nil {
		return dp.LocalCheckpoint{}, err
	}
	var mu sync.Mutex
	open, attempted, accepted := true, false, false
	confirm := func(shown DomainLocalReviewPreview) error {
		// Independent local authentication is rechecked, not supplied by the
		// confirmation callback, and no manager/owner lock spans human display.
		current := c.current(ctx)
		mu.Lock()
		defer mu.Unlock()
		if !open || attempted {
			accepted = false
			return errDomainOwner
		}
		attempted = true
		if current != nil || !reflect.DeepEqual(retained, shown) || dp.CheckLocalReview(original, retained.Base, shown.Draft, retained.Operation) != nil {
			return errDomainOwner
		}
		accepted = true
		return nil
	}
	err = c.presenter.PresentDomainReview(ctx, cloneDomainReviewPreview(retained), confirm)
	mu.Lock()
	open = false
	ok := attempted && accepted
	mu.Unlock()
	if err != nil {
		return dp.LocalCheckpoint{}, err
	}
	if !ok || c.current(ctx) != nil {
		return dp.LocalCheckpoint{}, errDomainOwner
	}
	return copyDomainCheckpoint(retained.Draft), nil
}
