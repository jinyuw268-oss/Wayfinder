package trustprep

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/binary"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const emergencyProofTTL = 90 * time.Second
const emergencySlots = 8

// RecoveryEvidence comes only from a trusted, live inner-transport verifier.
// IndependentMFAAt is the verified time of a separate factor, never a field
// supplied by a remote request or a substitute for the signed Access identity.
type RecoveryEvidence struct {
	Principal        Principal
	ChannelBinding   string
	IndependentMFAAt time.Time
	// IndependentKeyID is the canonical P-256 SPKI digest produced by
	// the trusted WebAuthn verifier. Empty is the separate signer mode,
	// never an option for product WebAuthn.
	IndependentKeyID string
	// A successor code may only be confirmed/re-issued from a verified
	// enrolled device. Empty is valid during the unbound emergency handshake.
	BoundDeviceID string
	// The original local permit must remain valid at the durable commit.
	BoundPermit Permit
}

type VerifyRecoveryEvidence func(context.Context) (RecoveryEvidence, error)

func (r RecoveryEvidence) valid(now time.Time) bool {
	return validPrincipal(r.Principal, now) && digestPattern.MatchString(r.ChannelBinding) &&
		!r.IndependentMFAAt.IsZero() && !r.IndependentMFAAt.After(now) &&
		now.Sub(r.IndependentMFAAt) <= emergencyProofTTL &&
		(r.BoundDeviceID == "" || digestPattern.MatchString(r.BoundDeviceID)) &&
		(r.IndependentKeyID == "" || digestPattern.MatchString(r.IndependentKeyID))
}

type EmergencyChallenge struct {
	ID            string
	Nonce         string
	TrustIdentity string
	Channel       string
	PrincipalHash string
	DeviceID      string
	Alias         string
	Scope         []string
	Epoch         uint64
	ExpiresAt     time.Time
}

func (s EmergencyChallenge) SigningBytes() []byte {
	return scopedBytes("wayfinder-emergency-recovery-v1",
		s.ID, s.Nonce, s.TrustIdentity, s.Channel, s.PrincipalHash, s.DeviceID, s.Alias,
		strings.Join(s.Scope, "|"), strconv.FormatUint(s.Epoch, 10), s.ExpiresAt.UTC().Format(time.RFC3339Nano))
}

func scopedBytes(purpose string, fields ...string) []byte {
	var b bytes.Buffer
	b.WriteString(purpose)
	b.WriteByte(0)
	for _, f := range fields {
		var n [4]byte
		binary.BigEndian.PutUint32(n[:], uint32(len(f)))
		b.Write(n[:])
		b.WriteString(f)
	}
	return b.Bytes()
}

type emergencyPending struct {
	challenge EmergencyChallenge
	public    string
	slot      string
	factorKey string
}

type EmergencyRecovery struct {
	local *Store
	read  VerifyRecoveryEvidence
	mu    sync.Mutex
	jobs  map[string]emergencyPending
}

// NewEmergencyRecovery creates no public listener. A disabled or unproved
// isolated deployment has no recovery path, even with a valid printed code.
func NewEmergencyRecovery(enabled bool, s *Store, read VerifyRecoveryEvidence) (*EmergencyRecovery, error) {
	if !enabled || s == nil || read == nil {
		return nil, ErrDenied
	}
	return &EmergencyRecovery{local: s, read: read, jobs: make(map[string]emergencyPending)}, nil
}

func (f *EmergencyRecovery) available(ctx context.Context) (RecoveryEvidence, error) {
	if f == nil || ctx.Err() != nil {
		return RecoveryEvidence{}, ErrDenied
	}
	ev, e := f.read(ctx)
	if e != nil || ctx.Err() != nil {
		return RecoveryEvidence{}, ErrDenied
	}
	return ev, nil
}

func matchingPrincipal(r *recoverySlot, ev RecoveryEvidence) bool {
	return r != nil && r.Issuer == ev.Principal.Issuer && r.Subject == ev.Principal.Subject
}

// Normalize the key before comparing it; existing phone IDs still use
// their historical DER hashes. Different keys are required here, but
// do not by themselves prove physically separate authenticators.
func recoveryCanonicalKey(pub *ecdsa.PublicKey) string {
	if pub == nil {
		return ""
	}
	raw, e := x509.MarshalPKIXPublicKey(pub)
	if e != nil || len(raw) == 0 {
		return ""
	}
	return hash(string(raw))
}

func independentRecoveryKey(n *stored, factor string, successor *ecdsa.PublicKey) bool {
	if factor == "" {
		return true
	}
	if n == nil || !digestPattern.MatchString(factor) {
		return false
	}
	if successor != nil {
		k := recoveryCanonicalKey(successor)
		if k == "" || k == factor {
			return false
		}
	}
	// Include revoked phones. A former device signing key does not become
	// independent simply because its phone's application grant was revoked.
	for _, phone := range n.Devices {
		pub, _, e := parseKey(phone.PublicKey)
		if e != nil {
			return false
		}
		k := recoveryCanonicalKey(pub)
		if k == "" || k == factor {
			return false
		}
	}
	return true
}

func (f *EmergencyRecovery) Begin(ctx context.Context, code, publicKey, alias string) (EmergencyChallenge, error) {
	ev, err := f.available(ctx)
	if err != nil || !validLabel(alias) {
		return EmergencyChallenge{}, ErrDenied
	}
	pub, device, err := parseKey(publicKey)
	if err != nil {
		return EmergencyChallenge{}, ErrDenied
	}
	s := f.local
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now().UTC()
	r := s.data.Recovery
	if !s.active(now) || !ev.valid(now) || !matchingPrincipal(r, ev) || !r.inDate(now) ||
		!r.Confirmed || r.Failures >= maxRecoveryFailures || ctx.Err() != nil || !independentRecoveryKey(&s.data, ev.IndependentKeyID, pub) {
		s.recordDenied("emergency-begin", device, "unavailable-or-unverified")
		return EmergencyChallenge{}, ErrDenied
	}
	if !r.match(s.data.Identity, code) {
		err = s.change("recovery-denied", device, func(n *stored, stamp time.Time) error {
			if !n.Recovery.inDate(stamp) || n.Recovery.Failures >= maxRecoveryFailures {
				return ErrDenied
			}
			n.Recovery.Failures++
			return nil
		})
		s.recordDenied("emergency-begin", device, "recovery-proof-denied")
		if err != nil {
			return EmergencyChallenge{}, err
		}
		return EmergencyChallenge{}, ErrDenied
	}
	if _, exists := s.data.Devices[device]; exists || len(s.data.Devices) >= maxDevices {
		return EmergencyChallenge{}, ErrDenied
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for key, x := range f.jobs {
		if x.slot != r.ID || !now.Before(x.challenge.ExpiresAt) {
			delete(f.jobs, key)
		}
	}
	if len(f.jobs) >= emergencySlots {
		return EmergencyChallenge{}, ErrDenied
	}
	id, err := newID(24)
	if err != nil {
		return EmergencyChallenge{}, ErrUnsafe
	}
	n, err := newID(24)
	if err != nil {
		return EmergencyChallenge{}, ErrUnsafe
	}
	deadline := earlier(earlier(r.Expires, ev.Principal.Expiry), earlier(now.Add(emergencyProofTTL), ev.IndependentMFAAt.Add(emergencyProofTTL)))
	if !now.Before(deadline) {
		return EmergencyChallenge{}, ErrDenied
	}
	ch := EmergencyChallenge{id, n, s.data.Identity, ev.ChannelBinding, hash(r.Issuer + "\x00" + r.Subject),
		device, alias, slices.Clone(r.Scope), s.data.Epoch, deadline}
	f.jobs[id] = emergencyPending{challenge: ch, public: publicKey, slot: r.ID, factorKey: ev.IndependentKeyID}
	out := ch
	out.Scope = slices.Clone(ch.Scope)
	return out, nil
}

type EmergencyCompletion struct {
	DeviceID     string
	RevokedCount int
	Successor    *RecoveryMaterial
}

func successorFor(n *stored, now time.Time, device string, r *recoverySlot) (*recoverySlot, *RecoveryMaterial, error) {
	id, e := newID(24)
	if e != nil {
		return nil, nil, ErrUnsafe
	}
	code, e := newID(32)
	if e != nil {
		return nil, nil, ErrUnsafe
	}
	salt, e := newID(16)
	if e != nil {
		return nil, nil, ErrUnsafe
	}
	return &recoverySlot{ID: id, Salt: salt, Verifier: recoveryHash(n.Identity, salt, code), Issuer: r.Issuer,
		Subject: r.Subject, Scope: slices.Clone(r.Scope), Created: now, Expires: now.Add(recoveryValidity),
		ActivationDevice: device}, &RecoveryMaterial{code: code}, nil
}

func (f *EmergencyRecovery) Finish(ctx context.Context, id string, proof []byte) (EmergencyCompletion, error) {
	ev, err := f.available(ctx)
	if err != nil || !canonicalBytes(id, 24) || len(proof) < 8 || len(proof) > 80 {
		return EmergencyCompletion{}, ErrDenied
	}
	s := f.local
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now().UTC()
	if !s.active(now) || !ev.valid(now) || ctx.Err() != nil {
		return EmergencyCompletion{}, ErrDenied
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	job, found := f.jobs[id]
	if !found {
		return EmergencyCompletion{}, ErrDenied
	}
	ch := job.challenge
	if ev.ChannelBinding != ch.Channel || ev.IndependentKeyID != job.factorKey || hash(ev.Principal.Issuer+"\x00"+ev.Principal.Subject) != ch.PrincipalHash {
		return EmergencyCompletion{}, ErrDenied
	}
	delete(f.jobs, id)
	pub, device, e := parseKey(job.public)
	d := sha256.Sum256(ch.SigningBytes())
	if e != nil || device != ch.DeviceID || !ecdsa.VerifyASN1(pub, d[:], proof) {
		s.recordDenied("emergency-proof", ch.DeviceID, "invalid-device-proof")
		return EmergencyCompletion{}, ErrDenied
	}
	var out EmergencyCompletion
	err = s.change("emergency-redeem", ch.DeviceID, func(n *stored, stamp time.Time) error {
		r := n.Recovery
		if ctx.Err() != nil || n.Frozen || !s.armed || !ev.valid(stamp) || !matchingPrincipal(r, ev) ||
			!r.inDate(stamp) || r.ID != job.slot || !r.Confirmed || r.Failures >= maxRecoveryFailures ||
			n.Identity != ch.TrustIdentity || n.Epoch != ch.Epoch || !stamp.Before(ch.ExpiresAt) ||
			!slices.Equal(ch.Scope, r.Scope) || n.Epoch == ^uint64(0) || !independentRecoveryKey(n, ev.IndependentKeyID, pub) {
			return ErrDenied
		}
		if _, exists := n.Devices[ch.DeviceID]; exists || len(n.Devices) >= maxDevices {
			return ErrDenied
		}
		revoked := 0
		for key, old := range n.Devices {
			if old.Revoked {
				continue
			}
			if old.Generation == ^uint64(0) {
				return ErrUnsafe
			}
			old.Generation++
			old.Revoked = true
			n.Devices[key] = old
			revoked++
		}
		n.Devices[ch.DeviceID] = Device{ID: ch.DeviceID, PublicKey: job.public, Issuer: r.Issuer,
			Subject: r.Subject, Alias: ch.Alias, Role: Viewer, Scope: slices.Clone(r.Scope), Generation: 1, RegisteredAt: stamp}
		clear(n.Invites)
		n.Epoch++
		next, material, err := successorFor(n, stamp, ch.DeviceID, r)
		if err != nil {
			return err
		}
		n.Recovery = next
		out = EmergencyCompletion{ch.DeviceID, revoked, material}
		return nil
	})
	if err != nil {
		return EmergencyCompletion{}, err
	}
	clear(f.jobs)
	return out, nil
}

func (f *EmergencyRecovery) successor(ctx context.Context, action, code string) (*RecoveryMaterial, error) {
	ev, err := f.available(ctx)
	if err != nil || ev.BoundDeviceID == "" {
		return nil, ErrDenied
	}
	s := f.local
	s.mu.Lock()
	defer s.mu.Unlock()
	var out *RecoveryMaterial
	err = s.change(action, ev.BoundDeviceID, func(n *stored, now time.Time) error {
		r := n.Recovery
		device, found := n.Devices[ev.BoundDeviceID]
		if ctx.Err() != nil || !s.armed || n.Frozen || !ev.valid(now) || !matchingPrincipal(r, ev) || !r.inDate(now) ||
			!found || !samePermit(s, ev.BoundPermit, device, now) || !slices.Equal(r.Scope, device.Scope) || r.Confirmed ||
			r.ActivationDevice != ev.BoundDeviceID || !independentRecoveryKey(n, ev.IndependentKeyID, nil) {
			return ErrDenied
		}
		if action == "recovery-successor-confirm" {
			if !r.match(n.Identity, code) {
				return ErrDenied
			}
			r.Confirmed = true
			return nil
		}
		next, m, err := successorFor(n, now, ev.BoundDeviceID, r)
		if err != nil {
			return err
		}
		// An authenticated successor can recover a lost delivery, but not
		// create a stream of arbitrary new recovery tokens.
		next.RemainingReissues = r.RemainingReissues + 1
		if next.RemainingReissues > 2 {
			return ErrDenied
		}
		n.Recovery = next
		out = m
		return nil
	})
	return out, err
}

func (f *EmergencyRecovery) ReissueSuccessor(ctx context.Context) (*RecoveryMaterial, error) {
	return f.successor(ctx, "recovery-successor-reissue", "")
}

func (f *EmergencyRecovery) ConfirmSuccessorSaved(ctx context.Context, code string) error {
	_, err := f.successor(ctx, "recovery-successor-confirm", code)
	return err
}
