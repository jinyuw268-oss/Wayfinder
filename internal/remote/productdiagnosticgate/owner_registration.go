package productdiagnosticgate

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"strconv"
	"strings"
	"sync"
	"time"
)

type RegistrationIdentity struct {
	Router, Principal, Device string
	Generation                uint64
}

type OwnerPresenceGrant struct {
	Identity                RegistrationIdentity
	LoginSPKI, PresenceSPKI string
	// Exact attestation record never enters the diagnostic frames. The independent
	// registrar must validate hardware/app policy before signing this digest.
	AttestationDigest         string
	IssuedUnixMS, UntilUnixMS int64
}

const maxOwnerRegistrations = 128
const maxOwnerPresenceLifetime = 8 * time.Hour

type registrationRecord struct {
	grant    OwnerPresenceGrant
	deadline time.Time
	revoked  bool
}

// OwnerPresenceRegistry is a local-only, boot-scoped trust import, not an
// authentication endpoint. Its pinned signer must independently validate
// platform attestation before issuing proofs. No HTTP or phone self-registration.
type OwnerPresenceRegistry struct {
	router    string
	authority ed25519.PublicKey
	boot      [32]byte
	now       func() time.Time
	mu        sync.Mutex
	entries   map[string]registrationRecord
}

func NewOwnerPresenceRegistry(explicit bool, router string, owner ed25519.PublicKey, now func() time.Time) (*OwnerPresenceRegistry, error) {
	if !explicit || !id.MatchString(router) || len(owner) != ed25519.PublicKeySize || now == nil {
		return nil, ErrUnavailable
	}
	var blank [32]byte
	if string(owner) == string(blank[:]) {
		return nil, ErrUnavailable
	}
	r := &OwnerPresenceRegistry{router: router, authority: append(ed25519.PublicKey(nil), owner...), now: now, entries: make(map[string]registrationRecord)}
	if _, err := rand.Read(r.boot[:]); err != nil {
		return nil, ErrUnavailable
	}
	return r, nil
}
func (r *OwnerPresenceRegistry) Owns(router string) bool { return r != nil && r.router == router }

func (r *OwnerPresenceRegistry) EnrollmentSigningBytes(g OwnerPresenceGrant) ([]byte, error) {
	if r == nil || !r.valid(g) {
		return nil, ErrUnavailable
	}
	i := g.Identity
	fields := []string{"wayfinder-fixed-diagnostic-owner-registration-v1", base64.RawURLEncoding.EncodeToString(r.boot[:]),
		i.Router, i.Principal, i.Device, strconv.FormatUint(i.Generation, 10), g.LoginSPKI, g.PresenceSPKI,
		g.AttestationDigest, strconv.FormatInt(g.IssuedUnixMS, 10), strconv.FormatInt(g.UntilUnixMS, 10)}
	return []byte(strings.Join(fields, "\x00")), nil
}
func (r *OwnerPresenceRegistry) valid(g OwnerPresenceGrant) bool {
	i := g.Identity
	if i.Router != r.router || !digest.MatchString(i.Principal) || !digest.MatchString(i.Device) || i.Generation == 0 ||
		!digest.MatchString(g.AttestationDigest) || g.IssuedUnixMS <= 0 || g.UntilUnixMS <= g.IssuedUnixMS ||
		g.UntilUnixMS-g.IssuedUnixMS > maxOwnerPresenceLifetime.Milliseconds() {
		return false
	}
	login, ok := presencePublic(g.LoginSPKI)
	if !ok {
		return false
	}
	key, ok := presencePublic(g.PresenceSPKI)
	if !ok || key.Equal(login) {
		return false
	}
	der, err := base64.RawURLEncoding.DecodeString(g.LoginSPKI)
	if err != nil {
		return false
	}
	fingerprint := sha256.Sum256(der)
	return hex.EncodeToString(fingerprint[:]) == i.Device
}

func (r *OwnerPresenceRegistry) Import(ctx context.Context, g OwnerPresenceGrant, signature []byte) error {
	if r == nil || ctx == nil || ctx.Err() != nil {
		return ErrUnavailable
	}
	bytes, err := r.EnrollmentSigningBytes(g)
	if err != nil || len(signature) != ed25519.SignatureSize || !ed25519.Verify(r.authority, bytes, signature) {
		return ErrUnavailable
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.now()
	if now.IsZero() || now.UnixMilli() < g.IssuedUnixMS || now.UnixMilli() >= g.UntilUnixMS ||
		now.UnixMilli()-g.IssuedUnixMS > 30_000 || ctx.Err() != nil || len(r.entries) >= maxOwnerRegistrations {
		return ErrUnavailable
	}
	if _, exists := r.entries[g.Identity.Device]; exists {
		return ErrUnavailable
	}
	r.entries[g.Identity.Device] = registrationRecord{grant: g, deadline: now.Add(time.Duration(g.UntilUnixMS-now.UnixMilli()) * time.Millisecond)}
	return nil
}

// Revoke retires the local proof for this process epoch. It cannot be
// resurrected using a formerly signed grant. A fresh process has a fresh challenge.
func (r *OwnerPresenceRegistry) Revoke(who RegistrationIdentity) bool {
	if !r.Owns(who.Router) {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	item, ok := r.entries[who.Device]
	if !ok || item.grant.Identity != who || item.revoked {
		return false
	}
	item.revoked = true
	r.entries[who.Device] = item
	return true
}
func (r *OwnerPresenceRegistry) Lookup(ctx context.Context, who RegistrationIdentity, loginSPKI string) (string, error) {
	if !r.Owns(who.Router) || ctx == nil || ctx.Err() != nil {
		return "", ErrUnavailable
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	item, ok := r.entries[who.Device]
	now := r.now()
	if !ok || item.revoked || item.grant.Identity != who || loginSPKI != item.grant.LoginSPKI ||
		now.IsZero() || now.UnixMilli() < item.grant.IssuedUnixMS || now.UnixMilli() >= item.grant.UntilUnixMS ||
		!now.Before(item.deadline) || ctx.Err() != nil {
		return "", ErrUnavailable
	}
	return item.grant.PresenceSPKI, nil
}

func (r *OwnerPresenceRegistry) HardwareEnrollmentChallenge(who RegistrationIdentity, purpose string) ([32]byte, error) {
	if !r.Owns(who.Router) || !id.MatchString(purpose) || !digest.MatchString(who.Principal) ||
		!digest.MatchString(who.Device) || who.Generation == 0 {
		return [32]byte{}, ErrUnavailable
	}
	fields := []string{"wayfinder-fixed-diagnostic-attestation-v1", base64.RawURLEncoding.EncodeToString(r.boot[:]), purpose,
		who.Router, who.Principal, who.Device, strconv.FormatUint(who.Generation, 10)}
	return sha256.Sum256([]byte(strings.Join(fields, "\x00"))), nil
}
