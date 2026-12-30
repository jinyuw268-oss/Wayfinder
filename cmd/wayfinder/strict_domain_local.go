package main

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"sync/atomic"

	dp "wayfinder/internal/strictpolicy/domainpolicy"
	"wayfinder/internal/strictproxy"
)

// strictDomainLocalHost is an explicitly supplied, process-local composition.
// The optional Linux console must first acquire a private authenticated
// terminal. No settings, HTTP, stdin or flag can confer approval. The host owns
// the real authentication/presentation and
// independent observation sources; wrappers are not independent ownership.
type strictDomainLocalHost struct {
	sources   strictLocalSources
	life      context.Context
	cancel    context.CancelFunc
	admin     *strictproxy.DomainLocalAdminSession
	presenter *strictproxy.DomainLocalHumanPresenter
	review    *strictproxy.DomainLocalReviewController
	observer  *strictproxy.DomainDNSObservationAuthority
	once      sync.Once
	serving   atomic.Bool
}

var errStrictDomainLocalHost = errors.New("trusted local domain host unavailable")

func strictDomainNilSource(v any) bool {
	if v == nil {
		return true
	}
	p := reflect.ValueOf(v)
	switch p.Kind() {
	case reflect.Pointer, reflect.Interface, reflect.Func, reflect.Map, reflect.Chan, reflect.Slice:
		return p.IsNil()
	}
	return false
}

// Compare the actual supplied source, before any adapter can obscure the
// owner. Direct role overlap is also rejected below. No reflection into
// private objects or attempt to authenticate arbitrary third-party wrappers.
func sameStrictDomainOwner(a, b any) bool {
	if strictDomainNilSource(a) || strictDomainNilSource(b) {
		return false
	}
	x, y := reflect.ValueOf(a), reflect.ValueOf(b)
	if x.Kind() == reflect.Pointer && y.Kind() == reflect.Pointer {
		return x.Pointer() == y.Pointer()
	}
	return x.Type() == y.Type() && x.Comparable() && x.Interface() == y.Interface()
}

func newStrictDomainLocalHost(ctx context.Context, base strictLocalSources, session strictproxy.DomainLocalHostSession, interaction strictproxy.DomainLocalPrivateInteraction, observation strictproxy.DomainDNSObservationSource) (*strictDomainLocalHost, error) {
	if ctx == nil || ctx.Err() != nil || base.domainReview != nil || base.domainObservation != nil {
		return nil, errStrictDomainLocalHost
	}
	// A typed nil is not a working source, and partial approval capability is
	// never accepted. An explicitly absent observer leaves evidence unknown.
	for _, src := range []any{session, interaction, observation} {
		if src != nil && strictDomainNilSource(src) {
			return nil, errStrictDomainLocalHost
		}
	}
	if (session == nil) != (interaction == nil) {
		return nil, errStrictDomainLocalHost
	}
	if observation != nil {
		if sameStrictDomainOwner(observation, session) || sameStrictDomainOwner(observation, interaction) {
			return nil, errStrictDomainLocalHost
		}
		if _, ok := observation.(strictproxy.DomainLocalHostSession); ok {
			return nil, errStrictDomainLocalHost
		}
		if _, ok := observation.(strictproxy.DomainLocalPrivateInteraction); ok {
			return nil, errStrictDomainLocalHost
		}
		if _, ok := observation.(strictproxy.DomainLocalAdministrator); ok {
			return nil, errStrictDomainLocalHost
		}
		if _, ok := observation.(strictproxy.DomainLocalPresenter); ok {
			return nil, errStrictDomainLocalHost
		}
		if _, ok := observation.(strictproxy.DomainLocalReviewAuthority); ok {
			return nil, errStrictDomainLocalHost
		}
		if _, ok := observation.(interface {
			ReadLocalDomainInstallation(context.Context) (dp.ActivationKey, uint64, string, bool, bool, error)
		}); ok {
			return nil, errStrictDomainLocalHost
		}
	}
	life, cancel := context.WithCancel(ctx)
	h := &strictDomainLocalHost{sources: base, life: life, cancel: cancel}
	built := false
	defer func() {
		if !built {
			h.Close()
		}
	}()
	if session != nil {
		var e error
		h.admin, e = strictproxy.NewDomainLocalAdminSession(life, session)
		if e != nil {
			return nil, errStrictDomainLocalHost
		}
		h.presenter, e = strictproxy.NewDomainLocalHumanPresenter(h.admin.Context(), interaction)
		if e != nil {
			return nil, errStrictDomainLocalHost
		}
		h.review, e = strictproxy.NewDomainLocalReviewController(h.presenter.Context(), h.admin, h.presenter)
		if e != nil {
			return nil, errStrictDomainLocalHost
		}
		h.sources.domainReview = h.review
	}
	if observation != nil {
		var e error
		h.observer, e = strictproxy.NewDomainDNSObservationAuthority(life, observation)
		if e != nil {
			return nil, errStrictDomainLocalHost
		}
		h.sources.domainObservation = h.observer
	}
	if h.life.Err() != nil {
		return nil, errStrictDomainLocalHost
	}
	context.AfterFunc(life, h.Close)
	built = true
	return h, nil
}

// Edit and rollback are the only editing requests returned to the owning
// local host. The controller still performs its live identity, exact review
// and local confirmation checks, and returns an exact-instance revoke only.
func (h *strictDomainLocalHost) Edit(ctx context.Context, cfg dp.Config) (strictproxy.DomainLocalRevoke, error) {
	if h == nil || h.life == nil || h.life.Err() != nil || h.review == nil {
		return nil, errStrictDomainLocalHost
	}
	return h.review.Edit(ctx, cfg)
}
func (h *strictDomainLocalHost) Rollback(ctx context.Context) (strictproxy.DomainLocalRevoke, error) {
	if h == nil || h.life == nil || h.life.Err() != nil || h.review == nil {
		return nil, errStrictDomainLocalHost
	}
	return h.review.Rollback(ctx)
}
func (h *strictDomainLocalHost) Close() {
	if h == nil {
		return
	}
	h.once.Do(func() {
		if h.cancel != nil {
			h.cancel()
		}
		if h.observer != nil {
			h.observer.Close()
		}
		if h.review != nil {
			h.review.Exit()
		}
		if h.presenter != nil {
			h.presenter.Close()
		}
		if h.admin != nil {
			h.admin.Close()
		}
	})
}

// A local host may elect the existing service assembly once. This does not
// add a CLI, relax the loopback guard, or create any default provider. The
// underlying server continues to own starting and stopping its modules.
func serveWithStrictDomainLocal(args []string, h *strictDomainLocalHost) error {
	if h == nil || h.life == nil || h.life.Err() != nil || !h.serving.CompareAndSwap(false, true) {
		return errStrictDomainLocalHost
	}
	defer h.Close()
	return serveWithStrictSources(args, h.sources)
}
