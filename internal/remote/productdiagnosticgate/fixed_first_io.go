package productdiagnosticgate

import (
	"context"
	"sync/atomic"
)

type FixedFirstIOAuthority func(context.Context, ApprovedNode) bool

// OwnerSingleTransport is private in deployment. Its verified native leaf
// must call beforeIO immediately before its only HEAD, before touching I/O,
// and never invoke another dialer, retry, fallback or destination resolver.
// A transport that cannot make that promise is not an eligible leaf.
type OwnerSingleTransport interface {
	DoFixedHEAD(context.Context, ApprovedNode, func() bool) (int, error)
}
type FixedFirstIOLease struct {
	current   func(context.Context, Scope) (ApprovedNode, error)
	eligible  FixedFirstIOAuthority
	transport OwnerSingleTransport
}

func NewFixedFirstIOLease(explicit bool, current func(context.Context, Scope) (ApprovedNode, error),
	eligible FixedFirstIOAuthority, transport OwnerSingleTransport) (*FixedFirstIOLease, error) {
	if !explicit || current == nil || eligible == nil || transport == nil {
		return nil, ErrUnavailable
	}
	return &FixedFirstIOLease{current, eligible, transport}, nil
}
func (p *FixedFirstIOLease) authorized(ctx context.Context, expected ApprovedNode) bool {
	if ctx == nil || ctx.Err() != nil || !expected.Scope.valid() || !digest.MatchString(expected.NodeInstanceDigest) ||
		!digest.MatchString(expected.DestinationSeal) || !p.eligible(ctx, expected) {
		return false
	}
	actual, err := p.current(ctx, expected.Scope)
	return err == nil && actual == expected && ctx.Err() == nil
}
func (p *FixedFirstIOLease) WithApprovedInstance(ctx context.Context, expected ApprovedNode,
	use func(func(context.Context) (int, error)) error) error {
	if p == nil || use == nil || !p.authorized(ctx, expected) {
		return ErrUnavailable
	}
	var started, passed atomic.Bool
	var active atomic.Bool
	active.Store(true)
	defer active.Store(false)
	result := func(call context.Context) (int, error) {
		if call == nil || !active.Load() || !started.CompareAndSwap(false, true) || ctx.Err() != nil || !p.authorized(call, expected) {
			return 0, ErrUnavailable
		}
		var attempted, admitted atomic.Bool
		var live atomic.Bool
		live.Store(true)
		before := func() bool {
			if !live.Load() || !attempted.CompareAndSwap(false, true) || ctx.Err() != nil ||
				!p.authorized(call, expected) {
				return false
			}
			admitted.Store(true)
			return true
		}
		status, err := p.transport.DoFixedHEAD(call, expected, before)
		live.Store(false)
		if err != nil || !admitted.Load() || status < 200 || status >= 300 ||
			ctx.Err() != nil || !p.authorized(call, expected) {
			return 0, ErrUnavailable
		}
		passed.Store(true)
		return status, nil
	}
	if err := use(result); err != nil || !started.Load() || !passed.Load() || !p.authorized(ctx, expected) {
		return ErrUnavailable
	}
	return nil
}
