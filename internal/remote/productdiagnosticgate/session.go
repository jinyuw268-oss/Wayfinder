package productdiagnosticgate

import (
	"context"
	json "encoding/json/v2"
	"sync"
	"time"
)

// A fixed, authorized session may opt in to the typed handler. This package
// does not register a route, negotiate an identity, or bring up a transport.
type Session struct {
	attempts map[string]bool
	scope    Scope
	provider *Provider
	current  func(context.Context, Scope) bool
	now      func() time.Time
	mu       sync.Mutex
	last     Receipt
}

func NewSession(enabled bool, scope Scope, provider *Provider, current func(context.Context, Scope) bool, now func() time.Time) (*Session, error) {
	if !enabled || !scope.valid() || provider == nil || !provider.opts.EnableLocally || current == nil || now == nil {
		return nil, ErrUnavailable
	}
	return &Session{scope: scope, provider: provider, current: current, now: now}, nil
}

func (s *Session) MatchesAuthenticatedIdentity(router, principal, device string, generation uint64) bool {
	return s != nil && s.scope.Router == router && s.scope.PrincipalDigest == principal &&
		s.scope.DeviceDigest == device && s.scope.Generation == generation
}

type commandFrame struct {
	Action    string `json:"action"`
	RequestID string `json:"requestId"`
	TargetID  string `json:"targetId"`
}

type responseFrame struct {
	TargetID   string `json:"targetId"`
	RequestID  string `json:"requestId"`
	State      string `json:"state"`
	DelayMS    int    `json:"delayMs,omitempty"`
	ObservedAt string `json:"observedAt,omitempty"`
}

// Handle receives only an authenticated framed message, not an arbitrary path.
// For status requestId names the original start. Status never obtains presence
// or invokes the provider; it reads only this live session's last receipt.
func (s *Session) Handle(ctx context.Context, frame []byte) ([]byte, error) {
	return s.handle(ctx, frame, nil)
}

func (s *Session) handle(ctx context.Context, frame []byte, exact *ApprovedNode) ([]byte, error) {
	if s == nil || s.provider == nil || ctx == nil || ctx.Err() != nil || len(frame) == 0 || len(frame) > 1024 {
		return nil, ErrUnavailable
	}
	var c commandFrame
	if json.Unmarshal(frame, &c, json.RejectUnknownMembers(true)) != nil || !requestID.MatchString(c.RequestID) ||
		c.TargetID != s.scope.TargetID || (c.Action != "probe.start" && c.Action != "probe.status") {
		return nil, ErrUnavailable
	}
	if !s.mu.TryLock() {
		return nil, ErrUnavailable
	}
	defer s.mu.Unlock()
	if !s.current(ctx, s.scope) || ctx.Err() != nil {
		s.last = Receipt{}
		return nil, ErrUnavailable
	}
	switch c.Action {
	case "probe.start":
		if s.attempts[c.RequestID] || len(s.attempts) >= 8 {
			return nil, ErrUnavailable
		}
		if s.attempts == nil {
			s.attempts = make(map[string]bool)
		}
		s.attempts[c.RequestID] = true
		s.last = Receipt{}
		observation, err := s.provider.measure(ctx, Request{Scope: s.scope, RequestID: c.RequestID}, exact)
		if err != nil {
			return nil, ErrUnavailable
		}
		s.last = observation
	case "probe.status":
		// No fallback, replay, or request to the measuring provider.
	}
	if !s.current(ctx, s.scope) || ctx.Err() != nil {
		s.last = Receipt{}
		return nil, ErrUnavailable
	}
	out := responseFrame{TargetID: s.scope.TargetID, RequestID: c.RequestID, State: "unavailable"}
	at := s.last.At
	now := s.now()
	if s.last.RequestID == c.RequestID && !at.IsZero() && !now.Before(at) && now.Before(at.Add(120*time.Second)) {
		out.State = "observed"
		out.DelayMS = s.last.DelayMS
		out.ObservedAt = at.UTC().Format(time.RFC3339Nano)
	}
	return json.Marshal(out, json.Deterministic(true))
}
