package productdiagnosticgate

import (
	"context"
	"errors"
	"regexp"
	"sync"
	"time"
)

// This is an unmounted admission boundary. It neither accepts URLs nor owns a
// dialer. A separate reviewed owner component must implement the fixed effects.
var ErrUnavailable = errors.New("approved diagnostic unavailable")

var id = regexp.MustCompile("^[A-Za-z0-9_-]{1,64}$")
var digest = regexp.MustCompile("^[0-9a-f]{64}$")
var requestID = regexp.MustCompile("^[A-Za-z0-9_-]{16,64}$")

type Scope struct {
	Router, PrincipalDigest, DeviceDigest, TargetID string
	Generation, ProfileRevision                     uint64
}

// ApprovedNode comes only from the fixed owner profile, never the phone.
type ApprovedNode struct {
	Scope                               Scope
	NodeInstanceDigest, DestinationSeal string
}

type Request struct {
	Scope     Scope
	RequestID string
}

type Receipt struct {
	RequestID string
	DelayMS   int
	At        time.Time
}

type Options struct {
	EnableLocally bool
	// Current returns a zero value or an error until this exact scope is authorized.
	Current func(context.Context, Scope) (ApprovedNode, error)
	// ConsumePresence validates fresh, single-use presence for this exact request.
	ConsumePresence func(context.Context, Request) bool
	// Measure may run only the immutable owner-approved node/target pair.
	Measure func(context.Context, ApprovedNode) (int, error)
	// Reserve binds a trusted mount-wide claim before the first possible effect.
	Reserve func(context.Context, Request, ApprovedNode) (func(), bool)
	Now     func() time.Time
}

type Provider struct {
	opts Options
	busy sync.Mutex
}

func New(o Options) (*Provider, error) {
	if !o.EnableLocally || o.Current == nil || o.ConsumePresence == nil || o.Measure == nil || o.Now == nil {
		return nil, ErrUnavailable
	}
	return &Provider{opts: o}, nil
}

func (s Scope) valid() bool {
	return id.MatchString(s.Router) && id.MatchString(s.TargetID) && digest.MatchString(s.PrincipalDigest) &&
		digest.MatchString(s.DeviceDigest) && s.Generation != 0 && s.ProfileRevision != 0
}

func (p *Provider) Measure(ctx context.Context, request Request) (Receipt, error) {
	return p.measure(ctx, request, nil)
}

func (p *Provider) measure(ctx context.Context, request Request, exact *ApprovedNode) (Receipt, error) {
	if p == nil || !p.opts.EnableLocally || ctx == nil || ctx.Err() != nil || !request.Scope.valid() ||
		!requestID.MatchString(request.RequestID) || !p.busy.TryLock() {
		return Receipt{}, ErrUnavailable
	}
	defer p.busy.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()

	approved, err := p.opts.Current(ctx, request.Scope)
	if err != nil || approved.Scope != request.Scope || (exact != nil && approved != *exact) || !digest.MatchString(approved.NodeInstanceDigest) ||
		!digest.MatchString(approved.DestinationSeal) || ctx.Err() != nil ||
		!p.opts.ConsumePresence(ctx, request) {
		return Receipt{}, ErrUnavailable
	}

	// The independent presence check may block; don't dispatch if the owner
	// changed identity, node instance or approval while it was pending.
	live, err := p.opts.Current(ctx, request.Scope)
	if err != nil || live != approved || ctx.Err() != nil {
		return Receipt{}, ErrUnavailable
	}

	if p.opts.Reserve != nil {
		finish, ok := p.opts.Reserve(ctx, request, approved)
		if !ok || finish == nil {
			return Receipt{}, ErrUnavailable
		}
		defer finish()
	}
	if ctx.Err() != nil {
		return Receipt{}, ErrUnavailable
	}
	delay, err := p.opts.Measure(ctx, approved)
	if err != nil || delay < 1 || delay > 1500 || ctx.Err() != nil {
		return Receipt{}, ErrUnavailable
	}
	live, err = p.opts.Current(ctx, request.Scope)
	if err != nil || live != approved || ctx.Err() != nil {
		return Receipt{}, ErrUnavailable
	}
	at := p.opts.Now().UTC()
	if at.IsZero() || ctx.Err() != nil {
		return Receipt{}, ErrUnavailable
	}
	return Receipt{RequestID: request.RequestID, DelayMS: delay, At: at}, nil
}
