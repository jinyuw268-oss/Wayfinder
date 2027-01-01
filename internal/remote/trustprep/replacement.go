package trustprep

import (
	"context"
	"crypto/ecdsa"
	"crypto/sha256"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ReplacementEvidence is built by the verified session adapter. New,
// unbound sessions have no Permit or MayReplace. The latter is an explicit
// local grant for replacing one's own enrolled device, never inferred from
// viewer permission and never read from request JSON.
type ReplacementEvidence struct {
	Principal  Principal
	Channel    string
	Permit     Permit
	MayReplace bool
}
type VerifyReplacementEvidence func(context.Context) (ReplacementEvidence, error)

type ReplacementChallenge struct {
	ID            string    `json:"id"`
	Nonce         string    `json:"nonce"`
	TrustIdentity string    `json:"trustIdentity"`
	Channel       string    `json:"channel"`
	OldDeviceID   string    `json:"oldDeviceId"`
	NewDeviceID   string    `json:"newDeviceId"`
	Alias         string    `json:"alias"`
	Epoch         uint64    `json:"epoch"`
	OldGeneration uint64    `json:"oldGeneration"`
	Scope         []string  `json:"scope"`
	ExpiresAt     time.Time `json:"expiresAt"`
}

func (r ReplacementChallenge) SigningBytes() []byte {
	return scopedBytes("wayfinder-voluntary-device-replacement-v1", r.ID, r.Nonce, r.TrustIdentity, r.Channel,
		r.OldDeviceID, r.NewDeviceID, r.Alias, strconv.FormatUint(r.Epoch, 10), strconv.FormatUint(r.OldGeneration, 10),
		strings.Join(r.Scope, "|"), r.ExpiresAt.UTC().Format(time.RFC3339Nano))
}
func (r ReplacementChallenge) ConfirmationCode() string { return hash(string(r.SigningBytes()))[:8] }

type replacementJob struct {
	claim     ReplacementChallenge
	newPublic string
	proved    bool
}

type ReplacementFlow struct {
	store   *Store
	read    VerifyReplacementEvidence
	guard   sync.Mutex
	pending map[string]replacementJob
}

func NewReplacementFlow(enabled bool, s *Store, read VerifyReplacementEvidence) (*ReplacementFlow, error) {
	if !enabled || s == nil || read == nil {
		return nil, ErrDenied
	}
	return &ReplacementFlow{store: s, read: read, pending: make(map[string]replacementJob)}, nil
}

func (f *ReplacementFlow) verified(ctx context.Context) (ReplacementEvidence, error) {
	if f == nil || ctx.Err() != nil {
		return ReplacementEvidence{}, ErrDenied
	}
	v, e := f.read(ctx)
	if e != nil || ctx.Err() != nil || !digestPattern.MatchString(v.Channel) {
		return ReplacementEvidence{}, ErrDenied
	}
	return v, nil
}

func (f *ReplacementFlow) Begin(ctx context.Context, oldID, public, alias string) (ReplacementChallenge, error) {
	ev, e := f.verified(ctx)
	if e != nil || !digestPattern.MatchString(oldID) || !validLabel(alias) {
		return ReplacementChallenge{}, ErrDenied
	}
	_, newIDString, e := parseKey(public)
	if e != nil || oldID == newIDString {
		return ReplacementChallenge{}, ErrDenied
	}
	s := f.store
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now().UTC()
	old, found := s.data.Devices[oldID]
	_, duplicated := s.data.Devices[newIDString]
	if !s.active(now) || !validPrincipal(ev.Principal, now) || !found || old.Revoked ||
		old.Issuer != ev.Principal.Issuer || old.Subject != ev.Principal.Subject || duplicated || len(s.data.Devices) >= maxDevices {
		return ReplacementChallenge{}, ErrDenied
	}
	f.guard.Lock()
	defer f.guard.Unlock()
	for id, p := range f.pending {
		if !now.Before(p.claim.ExpiresAt) || p.claim.Epoch != s.data.Epoch {
			delete(f.pending, id)
			continue
		}
		if p.claim.OldDeviceID == oldID || p.claim.NewDeviceID == newIDString {
			return ReplacementChallenge{}, ErrDenied
		}
	}
	if len(f.pending) >= maxInvites {
		return ReplacementChallenge{}, ErrDenied
	}
	ref, e := newID(24)
	if e != nil {
		return ReplacementChallenge{}, ErrUnsafe
	}
	nonce, e := newID(24)
	if e != nil {
		return ReplacementChallenge{}, ErrUnsafe
	}
	c := ReplacementChallenge{ref, nonce, s.data.Identity, ev.Channel, oldID, newIDString, alias,
		s.data.Epoch, old.Generation, slices.Clone(old.Scope), earlier(now.Add(inviteTTL), ev.Principal.Expiry)}
	f.pending[ref] = replacementJob{claim: c, newPublic: public}
	out := c
	out.Scope = slices.Clone(c.Scope)
	return out, nil
}
func (f *ReplacementFlow) ProveNew(ctx context.Context, id string, sig []byte) (string, error) {
	ev, e := f.verified(ctx)
	if e != nil || !canonicalBytes(id, 24) || len(sig) < 8 || len(sig) > 80 {
		return "", ErrDenied
	}
	s := f.store
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now().UTC()
	if !s.active(now) || !validPrincipal(ev.Principal, now) {
		return "", ErrDenied
	}
	f.guard.Lock()
	defer f.guard.Unlock()
	job, found := f.pending[id]
	c := job.claim
	if !found || job.proved || c.Channel != ev.Channel || !now.Before(c.ExpiresAt) || c.Epoch != s.data.Epoch || c.TrustIdentity != s.data.Identity {
		return "", ErrDenied
	}
	old := s.data.Devices[c.OldDeviceID]
	if old.Revoked || old.Generation != c.OldGeneration || old.Issuer != ev.Principal.Issuer || old.Subject != ev.Principal.Subject {
		return "", ErrDenied
	}
	key, id, e := parseKey(job.newPublic)
	d := sha256.Sum256(c.SigningBytes())
	if e != nil || id != c.NewDeviceID || !ecdsa.VerifyASN1(key, d[:], sig) {
		return "", ErrDenied
	}
	job.proved = true
	f.pending[c.ID] = job
	return c.ConfirmationCode(), nil
}

func samePermit(s *Store, p Permit, d Device, now time.Time) bool {
	return p.id == d.ID && p.issuer == d.Issuer && p.subject == d.Subject && p.generation == d.Generation &&
		p.instance == s.instance && p.identity == s.data.Identity && p.epoch == s.data.Epoch &&
		now.Before(p.until) && !d.Revoked
}

func (f *ReplacementFlow) ConfirmOld(ctx context.Context, ref, newDevice, code string) error {
	ev, e := f.verified(ctx)
	if e != nil || !ev.MayReplace || !canonicalBytes(ref, 24) || !digestPattern.MatchString(newDevice) || len(code) != 8 {
		return ErrDenied
	}
	s := f.store
	s.mu.Lock()
	defer s.mu.Unlock()
	f.guard.Lock()
	defer f.guard.Unlock()
	p, found := f.pending[ref]
	if !found || !p.proved || p.claim.NewDeviceID != newDevice || !exact(p.claim.ConfirmationCode(), code) {
		return ErrDenied
	}
	c := p.claim
	err := s.change("replace-self", c.OldDeviceID, func(n *stored, now time.Time) error {
		old, found := n.Devices[c.OldDeviceID]
		if !s.armed || n.Frozen || !found || !validPrincipal(ev.Principal, now) || !samePermit(s, ev.Permit, old, now) ||
			ctx.Err() != nil || old.Issuer != ev.Principal.Issuer || old.Subject != ev.Principal.Subject ||
			old.Generation != c.OldGeneration || n.Epoch != c.Epoch || n.Identity != c.TrustIdentity ||
			!now.Before(c.ExpiresAt) || !slices.Equal(c.Scope, old.Scope) || old.Generation == ^uint64(0) {
			return ErrDenied
		}
		if _, exists := n.Devices[c.NewDeviceID]; exists || len(n.Devices) >= maxDevices {
			return ErrDenied
		}
		old.Generation++
		old.Revoked = true
		n.Devices[old.ID] = old
		n.Devices[c.NewDeviceID] = Device{ID: c.NewDeviceID, PublicKey: p.newPublic, Issuer: old.Issuer,
			Subject: old.Subject, Alias: c.Alias, Role: old.Role, Scope: slices.Clone(old.Scope), Maintenance: cloneMaintenance(old.Maintenance), Generation: 1, RegisteredAt: now}
		if n.Recovery != nil && n.Recovery.ActivationDevice == old.ID && !n.Recovery.Confirmed {
			n.Recovery = nil
		}
		return nil
	})
	if err == nil {
		delete(f.pending, ref)
	}
	return err
}

// ReplaceLostLocally requires current local administrator reauthentication.
// It atomically revokes the old device before offering a one-use invitation.
// It cannot restore the old device, grant a larger scope, or bypass pairing.
func (a *Admin) ReplaceLostLocally(ctx context.Context, oldID string, requested []string) (Invitation, error) {
	if !digestPattern.MatchString(oldID) {
		return Invitation{}, ErrDenied
	}
	s := a.lockConfirmed(ctx, "replace-lost-local", true)
	if s == nil {
		return Invitation{}, ErrDenied
	}
	defer s.mu.Unlock()
	scope := slices.Clone(requested)
	slices.Sort(scope)
	if !scopeOK(scope) {
		return Invitation{}, ErrInvalid
	}
	raw, e := newID(32)
	if e != nil {
		return Invitation{}, ErrUnsafe
	}
	ref := hash(raw)
	var out Invitation
	err := s.change("replace-lost-local", oldID, func(n *stored, now time.Time) error {
		d, found := n.Devices[oldID]
		if !found || d.Revoked || !s.armed || n.Frozen || d.Generation == ^uint64(0) || ctx.Err() != nil {
			return ErrDenied
		}
		for _, target := range scope {
			if !slices.Contains(d.Scope, target) {
				return ErrDenied
			}
		}
		for id, i := range n.Invites {
			if !now.Before(i.Until) {
				delete(n.Invites, id)
			}
		}
		if _, exists := n.Invites[ref]; exists || len(n.Invites) >= maxInvites {
			return ErrDenied
		}
		d.Generation++
		d.Revoked = true
		n.Devices[oldID] = d
		until := now.Add(inviteTTL)
		n.Invites[ref] = invite{Epoch: n.Epoch, Until: until, Scope: scope}
		if n.Recovery != nil && n.Recovery.ActivationDevice == oldID && !n.Recovery.Confirmed {
			n.Recovery = nil
		}
		out = Invitation{raw, ref, until}
		return nil
	})
	return out, err
}
