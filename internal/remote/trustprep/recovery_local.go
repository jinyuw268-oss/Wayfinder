package trustprep

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"slices"
	"sync"
	"time"
)

const maxRecoveryFailures = 8
const recoveryValidity = 365 * 24 * time.Hour

// recoverySlot is part of the independent local trust DB, never the business
// backup. Only a high-entropy salted verifier (not the printable code) is saved.
type recoverySlot struct {
	ID                string    `json:"id"`
	Salt              string    `json:"salt"`
	Verifier          string    `json:"verifier"`
	Issuer            string    `json:"issuer"`
	Subject           string    `json:"subject"`
	Scope             []string  `json:"scope"`
	Created           time.Time `json:"created"`
	Expires           time.Time `json:"expires"`
	Confirmed         bool      `json:"confirmed"`
	Failures          uint8     `json:"failures"`
	ActivationDevice  string    `json:"activationDevice,omitempty"`
	RemainingReissues uint8     `json:"successorReissues,omitempty"`
}

func cloneRecovery(r *recoverySlot) *recoverySlot {
	if r == nil {
		return nil
	}
	n := *r
	n.Scope = slices.Clone(r.Scope)
	return &n
}

func canonicalBytes(s string, bytes int) bool {
	x, err := base64.RawURLEncoding.DecodeString(s)
	return err == nil && len(x) == bytes && base64.RawURLEncoding.EncodeToString(x) == s
}

func validRecovery(r *recoverySlot) bool {
	return r == nil ||
		(canonicalBytes(r.ID, 24) && canonicalBytes(r.Salt, 16) && digestPattern.MatchString(r.Verifier) &&
			issuerPattern.MatchString(r.Issuer) && validSubject(r.Subject) && scopeOK(r.Scope) &&
			!brokenClock(r.Created) && r.Expires.Equal(r.Created.Add(recoveryValidity)) &&
			r.Failures <= maxRecoveryFailures && (r.Confirmed || r.Failures == 0) &&
			r.RemainingReissues <= 2 && (r.ActivationDevice != "" || r.RemainingReissues == 0) &&
			(r.ActivationDevice == "" || digestPattern.MatchString(r.ActivationDevice)))
}

func recoveryHash(identity, salt, printableCode string) string {
	sum := sha256.Sum256([]byte("wayfinder-recovery-code-v1\x00" + identity + "\x00" + salt + "\x00" + printableCode))
	return hex.EncodeToString(sum[:])
}

func (r *recoverySlot) inDate(now time.Time) bool {
	return r != nil && !now.Before(r.Created) && now.Before(r.Expires)
}

func (r *recoverySlot) match(identity, code string) bool {
	return canonicalBytes(code, 32) && exact(r.Verifier, recoveryHash(identity, r.Salt, code))
}

// RecoveryMaterial holds a one-time local display value. It is not accepted
// as an authority object and must not be passed to a generic response logger.
type RecoveryMaterial struct {
	mu   sync.Mutex
	code string
}

func (p *RecoveryMaterial) String() string   { return "[private one-time recovery material]" }
func (p *RecoveryMaterial) GoString() string { return p.String() }

func (p *RecoveryMaterial) TakeCodeForLocalDisplay() (string, bool) {
	if p == nil {
		return "", false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	out := p.code
	p.code = ""
	return out, out != ""
}

// RotateRecovery is deliberately local and requires the selected identity to
// prove a separately configured MFA factor when the code is later redeemed.
// The active source device limits the new grant to an existing viewer scope.
func (a *Admin) RotateRecovery(ctx context.Context, maximumFromDevice string, recoveryIssuer, recoverySubject string, targets []string) (*RecoveryMaterial, error) {
	if !digestPattern.MatchString(maximumFromDevice) ||
		!issuerPattern.MatchString(recoveryIssuer) || !validSubject(recoverySubject) {
		return nil, ErrDenied
	}
	s := a.lockConfirmed(ctx, "recovery-rotate", true)
	if s == nil {
		return nil, ErrDenied
	}
	defer s.mu.Unlock()
	scope := slices.Clone(targets)
	slices.Sort(scope)
	if !scopeOK(scope) {
		return nil, ErrInvalid
	}
	code, err := newID(32)
	if err != nil {
		return nil, ErrUnsafe
	}
	salt, err := newID(16)
	if err != nil {
		return nil, ErrUnsafe
	}
	id, err := newID(24)
	if err != nil {
		return nil, ErrUnsafe
	}
	err = s.change("recovery-rotate", maximumFromDevice, func(n *stored, now time.Time) error {
		source, found := n.Devices[maximumFromDevice]
		if n.Frozen || !s.armed || !found || source.Revoked || source.Role != Viewer {
			return ErrDenied
		}
		for _, target := range scope {
			if !slices.Contains(source.Scope, target) {
				return ErrDenied
			}
		}
		n.Recovery = &recoverySlot{ID: id, Salt: salt, Verifier: recoveryHash(n.Identity, salt, code),
			Issuer: recoveryIssuer, Subject: recoverySubject, Scope: scope,
			Created: now, Expires: now.Add(recoveryValidity)}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &RecoveryMaterial{code: code}, nil
}

// ConfirmRecoverySaved proves the administrator can re-enter the displayed
// code. Rotation invalidates the previous code before the new one is shown.
// A failed delivery never silently reinstates the previous grant.
func (a *Admin) ConfirmRecoverySaved(ctx context.Context, code string) error {
	s := a.lockConfirmed(ctx, "recovery-confirm", true)
	if s == nil {
		return ErrDenied
	}
	defer s.mu.Unlock()
	return s.change("recovery-confirm", "", func(n *stored, now time.Time) error {
		r := n.Recovery
		if !s.armed || n.Frozen || !r.inDate(now) || r.Confirmed || !r.match(n.Identity, code) {
			return ErrDenied
		}
		r.Confirmed = true
		return nil
	})
}

func (a *Admin) DisableRecovery(ctx context.Context) error {
	if !a.confirmed(ctx, "recovery-disable") {
		return ErrDenied
	}
	s := a.store
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.change("recovery-disable", "", func(n *stored, _ time.Time) error {
		n.Recovery = nil
		return nil
	})
}

type RecoveryStatus struct {
	State     string
	CreatedAt time.Time
	ExpiresAt time.Time
}

func (a *Admin) RecoveryStatus(ctx context.Context) (RecoveryStatus, error) {
	if !a.confirmed(ctx, "recovery-status") {
		return RecoveryStatus{}, ErrDenied
	}
	s := a.store
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.intact() {
		return RecoveryStatus{}, ErrUnsafe
	}
	r := s.data.Recovery
	if r == nil {
		return RecoveryStatus{State: "disabled"}, nil
	}
	now := s.now().UTC()
	out := RecoveryStatus{CreatedAt: r.Created, ExpiresAt: r.Expires}
	switch {
	case !r.inDate(now):
		out.State = "expired"
	case r.Failures >= maxRecoveryFailures:
		out.State = "locked"
	case s.data.Frozen || !s.armed || brokenClock(now):
		out.State = "disarmed"
	case !r.Confirmed:
		out.State = "awaiting-local-confirmation"
	default:
		out.State = "armed"
	}
	return out, nil
}
