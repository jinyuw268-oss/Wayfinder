package remote

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"time"

	"wayfinder/internal/remote/productdiagnosticgate"
	"wayfinder/internal/remote/trustprep"
)

const FixedDiagnosticHardwarePurpose = "diagnostic-confirm-v1"

type AndroidDiagnosticClaims struct {
	Purpose                                        string
	Challenge                                      [32]byte
	LoginDevice, PrincipalDigest, ConfirmationSPKI string
	Generation                                     uint64
	Hardware, PerOperation                         bool
}

// Verifier consumes only already chain-verified certificates. It implements
// the independently provisioned Android evidence policy; an omitted policy,
// empty trust roots or self-reported fields do not make the product eligible.
type AndroidDiagnosticVerifier func(context.Context, []*x509.Certificate, [32]byte) (AndroidDiagnosticClaims, error)
type DiagnosticLocalReauth func(context.Context, []byte) error

type DiagnosticAttestationOwner struct {
	store         *trustprep.Store
	registrations *productdiagnosticgate.OwnerPresenceRegistry
	roots         *x509.CertPool
	verify        AndroidDiagnosticVerifier
	reauth        DiagnosticLocalReauth
	now           func() time.Time
}

func NewDiagnosticAttestationOwner(explicit bool, store *trustprep.Store, registration *productdiagnosticgate.OwnerPresenceRegistry,
	roots *x509.CertPool, verify AndroidDiagnosticVerifier, reauth DiagnosticLocalReauth, now func() time.Time) (*DiagnosticAttestationOwner, error) {
	if !explicit || store == nil || registration == nil || roots == nil || len(roots.Subjects()) == 0 ||
		verify == nil || reauth == nil || now == nil {
		return nil, productdiagnosticgate.ErrUnavailable
	}
	return &DiagnosticAttestationOwner{store, registration, roots.Clone(), verify, reauth, now}, nil
}

func (a *DiagnosticAttestationOwner) Owns(router string, store *trustprep.Store) bool {
	return a != nil && store != nil && a.store == store && a.registrations.Owns(router)
}
func (a *DiagnosticAttestationOwner) Lookup(ctx context.Context, id productdiagnosticgate.RegistrationIdentity, login string) (string, error) {
	if a == nil {
		return "", productdiagnosticgate.ErrUnavailable
	}
	return a.registrations.Lookup(ctx, id, login)
}

func (a *DiagnosticAttestationOwner) Register(ctx context.Context, p trustprep.Principal,
	claim productdiagnosticgate.OwnerPresenceGrant, chain [][]byte, ownerSignature []byte) error {
	unavailable := productdiagnosticgate.ErrUnavailable
	if a == nil || ctx == nil || ctx.Err() != nil || !a.registrations.Owns(claim.Identity.Router) ||
		fingerprint([]byte(p.Issuer+"\x00"+p.Subject)) != claim.Identity.Principal {
		return unavailable
	}
	login, generation, err := a.store.CurrentDeviceProofBinding(ctx, claim.Identity.Device, p)
	if err != nil || login != claim.LoginSPKI || generation != claim.Identity.Generation {
		return unavailable
	}
	nonce, err := a.registrations.HardwareEnrollmentChallenge(claim.Identity, FixedDiagnosticHardwarePurpose)
	if err != nil || a.verifyExact(ctx, claim, chain, nonce) != nil {
		return unavailable
	}
	body, err := a.registrations.EnrollmentSigningBytes(claim)
	if err != nil || a.reauth(ctx, body) != nil || ctx.Err() != nil {
		return unavailable
	}
	current, version, err := a.store.CurrentDeviceProofBinding(ctx, claim.Identity.Device, p)
	if err != nil || current != login || version != generation {
		return unavailable
	}
	return a.registrations.Import(ctx, claim, ownerSignature)
}

func (a *DiagnosticAttestationOwner) verifyExact(ctx context.Context, claim productdiagnosticgate.OwnerPresenceGrant, raw [][]byte, nonce [32]byte) error {
	unavailable := productdiagnosticgate.ErrUnavailable
	if ctx == nil || ctx.Err() != nil || nonce == ([32]byte{}) || len(raw) < 2 || len(raw) > 6 {
		return unavailable
	}
	chain := make([]*x509.Certificate, len(raw))
	h := sha256.New()
	pool := x509.NewCertPool()
	for n, der := range raw {
		if len(der) < 64 || len(der) > 8192 {
			return unavailable
		}
		c, err := x509.ParseCertificate(der)
		if err != nil {
			return unavailable
		}
		_ = binary.Write(h, binary.BigEndian, uint32(len(der)))
		_, _ = h.Write(der)
		chain[n] = c
		if n > 0 {
			pool.AddCert(c)
		}
	}
	if hex.EncodeToString(h.Sum(nil)) != claim.AttestationDigest {
		return unavailable
	}
	leaf := chain[0]
	if leaf.IsCA || leaf.KeyUsage&x509.KeyUsageDigitalSignature == 0 ||
		!bytes.Equal([]byte(claim.PresenceSPKI), []byte(base64.RawURLEncoding.EncodeToString(leaf.RawSubjectPublicKeyInfo))) {
		return unavailable
	}
	now := a.now()
	if now.IsZero() {
		return unavailable
	}
	paths, err := leaf.Verify(x509.VerifyOptions{Roots: a.roots, Intermediates: pool, CurrentTime: now, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageAny}})
	if err != nil || len(paths) != 1 || len(paths[0]) != len(chain) {
		return unavailable
	}
	for j := range chain {
		if !bytes.Equal(chain[j].Raw, paths[0][j].Raw) {
			return unavailable
		}
	}
	result, err := a.verify(ctx, paths[0], nonce)
	if err != nil || ctx.Err() != nil || !result.Hardware || !result.PerOperation ||
		result.Purpose != FixedDiagnosticHardwarePurpose || result.Challenge != nonce || result.PrincipalDigest != claim.Identity.Principal ||
		result.LoginDevice != claim.Identity.Device || result.Generation != claim.Identity.Generation || result.ConfirmationSPKI != claim.PresenceSPKI {
		return unavailable
	}
	return nil
}
