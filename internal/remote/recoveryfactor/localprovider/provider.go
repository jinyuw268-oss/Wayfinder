// Package localprovider verifies a separately operated recovery security key.
// It has no listener, signer, private key, or identity-provider client.
package localprovider

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	json "encoding/json/v2"
	"errors"
	"maps"
	"net"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"wayfinder/internal/remote/trustprep"
)

var ErrDenied = errors.New("independent recovery factor denied")
var ErrUnavailable = errors.New("independent recovery factor unavailable")

const maxCredentials = 64
const maxChallenges = 32
const challengeLife = 30 * time.Second
const assertionPrefix = "wf-webauthn1."

var accessIssuer = regexp.MustCompile("^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\\.cloudflareaccess\\.com$")
var routerID = regexp.MustCompile("^[a-zA-Z0-9_-]{1,64}$")
var channelID = regexp.MustCompile("^[a-f0-9]{64}$")
var hostID = regexp.MustCompile("^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\\.)+[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$")

// Profile is locally provisioned. Origin must be exactly https://RPID,
// served independently of the primary Access tenant.
type Profile struct {
	AccessIssuer, RouterID, RPID, Origin string
}

// A caller must check fresh trusted local authorization for the exact
// request. Approval from a remote Access session cannot stand in for this.
type LocalAction struct {
	Operation, RouterID, Subject, CredentialID, PublicKeySHA256 string
}

type LocalApproval func(context.Context, LocalAction) bool

// Enrollment imports a public key from a separately owner-verified
// registration. It does not verify registration attestation itself.
type Enrollment struct {
	CredentialID string
	PublicKey    string // canonical base64url P-256 SubjectPublicKeyInfo DER
	SignCount    uint32
}

type record struct {
	Principal string `json:"principal"`
	PublicKey string `json:"publicKey"`
	SignCount uint32 `json:"signCount"`
	Revoked   bool   `json:"revoked"`
}

type state struct {
	Version  uint32            `json:"version"`
	Scope    string            `json:"scope"`
	Revision uint64            `json:"revision"`
	Records  map[string]record `json:"records"`
}

type persistence interface {
	intact(state) bool
	save(state) error
	close() error
}
type pending struct {
	principal string
	challenge string
	until     time.Time
}

// Pending challenges do not survive restart, but counters and revocation do.
type Provider struct {
	mu       sync.Mutex
	profile  Profile
	disk     persistence
	data     state
	approve  LocalApproval
	pending  map[string]pending
	now      func() time.Time
	closed   bool
	fenced   bool
	lastWall time.Time
}

func (p Profile) valid() bool {
	team, ok := strings.CutPrefix(p.AccessIssuer, "https://")
	return ok && accessIssuer.MatchString(team) && routerID.MatchString(p.RouterID) &&
		len(p.RPID) <= 253 && hostID.MatchString(p.RPID) && net.ParseIP(p.RPID) == nil && p.Origin == "https://"+p.RPID &&
		p.RPID != "cloudflareaccess.com" && !strings.HasSuffix(p.RPID, ".cloudflareaccess.com")
}
func safeSubject(s string) bool {
	return s != "" && len(s) <= 256 && utf8.ValidString(s) && strings.TrimSpace(s) == s &&
		!strings.ContainsFunc(s, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) })
}
func digest(label string, fields ...string) string {
	h := sha256.New()
	for _, f := range append([]string{label}, fields...) {
		var length [4]byte
		binary.BigEndian.PutUint32(length[:], uint32(len(f)))
		_, _ = h.Write(length[:])
		_, _ = h.Write([]byte(f))
	}
	return hex.EncodeToString(h.Sum(nil))
}
func (p Profile) scope() string {
	return digest("wayfinder-recovery-local-profile-v1", p.AccessIssuer, p.RouterID, p.RPID, p.Origin)
}
func (p Profile) principal(subject string) string {
	return digest("wayfinder-recovery-local-principal-v1", p.AccessIssuer, p.RouterID, subject)
}
func sane(now time.Time) bool { return now.Year() >= 2024 && now.Year() <= 2100 }
func (p Profile) accepts(principal trustprep.Principal, now time.Time) bool {
	return sane(now) && principal.Issuer == p.AccessIssuer && safeSubject(principal.Subject) && now.Before(principal.Expiry)
}
func canonical64(s string, min, max int) ([]byte, bool) {
	if s == "" || len(s) > base64.RawURLEncoding.EncodedLen(max) {
		return nil, false
	}
	b, err := base64.RawURLEncoding.Strict().DecodeString(s)
	return b, err == nil && len(b) >= min && len(b) <= max && base64.RawURLEncoding.EncodeToString(b) == s
}
func parsePublic(s string) (*ecdsa.PublicKey, bool) {
	b, ok := canonical64(s, 65, 128)
	if !ok {
		return nil, false
	}
	k, err := x509.ParsePKIXPublicKey(b)
	pub, valid := k.(*ecdsa.PublicKey)
	if err != nil || !valid || pub.Curve != elliptic.P256() || !pub.Curve.IsOnCurve(pub.X, pub.Y) {
		return nil, false
	}
	derived, err := x509.MarshalPKIXPublicKey(pub)
	return pub, err == nil && subtle.ConstantTimeCompare(derived, b) == 1
}
func checkState(s state, scope string) bool {
	if s.Version != 1 || s.Scope != scope || s.Revision == 0 || s.Records == nil || len(s.Records) > maxCredentials {
		return false
	}
	active := make(map[string]bool)
	keys := make(map[string]bool)
	for id, rec := range s.Records {
		if _, ok := canonical64(id, 16, 256); !ok || !channelID.MatchString(rec.Principal) || keys[rec.PublicKey] {
			return false
		}
		if _, ok := parsePublic(rec.PublicKey); !ok {
			return false
		}
		keys[rec.PublicKey] = true
		if !rec.Revoked {
			if active[rec.Principal] {
				return false
			}
			active[rec.Principal] = true
		}
	}
	return true
}
func (v *Provider) active() bool {
	if v.closed || v.fenced || v.disk == nil {
		return false
	}
	now := v.now().UTC()
	if !sane(now) || (!v.lastWall.IsZero() && now.Before(v.lastWall)) || !v.disk.intact(v.data) {
		v.fenced = true
		clear(v.pending)
		return false
	}
	v.lastWall = now
	return true
}
func (v *Provider) write(next state) error {
	if v.data.Revision == ^uint64(0) {
		return ErrUnavailable
	}
	next.Revision = v.data.Revision + 1
	if !checkState(next, v.profile.scope()) || v.disk.save(next) != nil {
		v.fenced = true
		clear(v.pending)
		return ErrUnavailable
	}
	v.data = next
	return nil
}
func (v *Provider) clearScope(subject string) {
	for ch, item := range v.pending {
		if item.principal == subject {
			// Keep a short-lived channel tombstone even after revocation.
			item.challenge = ""
			v.pending[ch] = item
		}
	}
}
func (v *Provider) Enroll(ctx context.Context, subject string, x Enrollment) error {
	if v == nil || v.approve == nil || ctx.Err() != nil || !safeSubject(subject) {
		return ErrDenied
	}
	if _, ok := canonical64(x.CredentialID, 16, 256); !ok {
		return ErrDenied
	}
	pub, ok := parsePublic(x.PublicKey)
	if !ok {
		return ErrDenied
	}
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		return ErrDenied
	}
	hash := sha256.Sum256(der)
	if !v.approve(ctx, LocalAction{"enroll", v.profile.RouterID, subject, x.CredentialID, hex.EncodeToString(hash[:])}) {
		return ErrDenied
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if !v.active() || ctx.Err() != nil || !sane(v.now().UTC()) || len(v.data.Records) >= maxCredentials {
		return ErrUnavailable
	}
	principal := v.profile.principal(subject)
	for id, previous := range v.data.Records {
		if id == x.CredentialID || previous.PublicKey == x.PublicKey || (previous.Principal == principal && !previous.Revoked) {
			return ErrDenied
		}
	}
	next := v.data
	next.Records = maps.Clone(v.data.Records)
	next.Records[x.CredentialID] = record{principal, x.PublicKey, x.SignCount, false}
	if err := v.write(next); err != nil {
		return err
	}
	v.clearScope(principal)
	return nil
}
func (v *Provider) Revoke(ctx context.Context, subject, credentialID string) error {
	if v == nil || ctx.Err() != nil || !safeSubject(subject) {
		return ErrDenied
	}
	if _, ok := canonical64(credentialID, 16, 256); !ok ||
		!v.approve(ctx, LocalAction{Operation: "revoke", RouterID: v.profile.RouterID, Subject: subject, CredentialID: credentialID}) {
		return ErrDenied
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if !v.active() || ctx.Err() != nil || !sane(v.now().UTC()) {
		return ErrUnavailable
	}
	principal := v.profile.principal(subject)
	old, ok := v.data.Records[credentialID]
	if !ok || old.Principal != principal || old.Revoked {
		return ErrDenied
	}
	next := v.data
	next.Records = maps.Clone(v.data.Records)
	old.Revoked = true
	next.Records[credentialID] = old
	if err := v.write(next); err != nil {
		return err
	}
	v.clearScope(principal)
	return nil
}

// Challenge gives only a public challenge bound to the exact Access
// principal, router, and live inner TLS exporter. The independent RP must
// invoke WebAuthn with userVerification set to required.
func (v *Provider) Challenge(ctx context.Context, principal trustprep.Principal, channel string) (string, error) {
	if v == nil || v.now == nil || ctx.Err() != nil || !channelID.MatchString(channel) {
		return "", ErrDenied
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	now := v.now().UTC()
	if !v.active() || !v.profile.accepts(principal, now) {
		return "", ErrDenied
	}
	id := v.profile.principal(principal.Subject)
	found := false
	for _, rec := range v.data.Records {
		found = found || (!rec.Revoked && rec.Principal == id)
	}
	for k, saved := range v.pending {
		if !now.Before(saved.until) {
			delete(v.pending, k)
		}
	}
	if !found || len(v.pending) >= maxChallenges {
		return "", ErrDenied
	}
	if _, present := v.pending[channel]; present {
		return "", ErrDenied
	}
	var entropy [32]byte
	if _, err := rand.Read(entropy[:]); err != nil {
		return "", ErrUnavailable
	}
	h := digest("wayfinder-recovery-local-challenge-v1", v.profile.scope(), id, channel, hex.EncodeToString(entropy[:]))
	raw, err := hex.DecodeString(h)
	if err != nil {
		return "", ErrUnavailable
	}
	exp := now.Add(challengeLife)
	if principal.Expiry.Before(exp) {
		exp = principal.Expiry
	}
	c := base64.RawURLEncoding.EncodeToString(raw)
	v.pending[channel] = pending{id, c, exp}
	return c, nil
}

type assertion struct {
	CredentialID      string `json:"credentialId"`
	ClientDataJSON    string `json:"clientDataJson"`
	AuthenticatorData string `json:"authenticatorData"`
	Signature         string `json:"signature"`
}
type clientData struct {
	Type        string `json:"type"`
	Challenge   string `json:"challenge"`
	Origin      string `json:"origin"`
	CrossOrigin *bool  `json:"crossOrigin,omitempty"`
}

func parseAssertion(encoded string) (assertion, clientData, []byte, []byte, []byte, bool) {
	var a assertion
	var c clientData
	text, hasPrefix := strings.CutPrefix(encoded, assertionPrefix)
	raw, ok := canonical64(text, 2, 2048)
	if !hasPrefix || !ok || json.Unmarshal(raw, &a, json.RejectUnknownMembers(true)) != nil {
		return a, c, nil, nil, nil, false
	}
	if _, ok := canonical64(a.CredentialID, 16, 256); !ok {
		return a, c, nil, nil, nil, false
	}
	cd, ok := canonical64(a.ClientDataJSON, 8, 768)
	auth, authOK := canonical64(a.AuthenticatorData, 37, 37)
	sig, sigOK := canonical64(a.Signature, 8, 72)
	if !ok || !authOK || !sigOK || json.Unmarshal(cd, &c, json.RejectUnknownMembers(true)) != nil ||
		c.Type != "webauthn.get" || (c.CrossOrigin != nil && *c.CrossOrigin) {
		return a, c, nil, nil, nil, false
	}
	return a, c, cd, auth, sig, true
}

// VerifiedKey is trusted local verification evidence, not a WebAuthn
// response or a device authorization. KeyID hashes canonical P-256 SPKI.
// Neither field is returned to a remote recovery client by the product.
type VerifiedKey struct {
	At    time.Time
	KeyID string
}

// Verify is the timestamp-only adapter. The WebAuthn product uses
// VerifyKey so it can reject reuse of a phone's device-signing key.
func (v *Provider) Verify(ctx context.Context, principal trustprep.Principal, channel string, encoded string) (time.Time, error) {
	proof, e := v.VerifyKey(ctx, principal, channel, encoded)
	return proof.At, e
}

// VerifyKey returns evidence only after a successful independent signature and
// durable, strictly increasing counter. Synced or counterless passkeys are
// unavailable for recovery rather than treated as an MFA downgrade.
func (v *Provider) VerifyKey(ctx context.Context, principal trustprep.Principal, channel string, encoded string) (VerifiedKey, error) {
	if v == nil || ctx.Err() != nil || !channelID.MatchString(channel) {
		return VerifiedKey{}, ErrDenied
	}
	a, c, clientRaw, auth, sig, parsed := parseAssertion(encoded)
	if !parsed {
		return VerifiedKey{}, ErrDenied
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	now := v.now().UTC()
	if !v.active() || ctx.Err() != nil || !v.profile.accepts(principal, now) {
		return VerifiedKey{}, ErrDenied
	}
	id := v.profile.principal(principal.Subject)
	p, ok := v.pending[channel]
	if !ok || p.challenge == "" || p.principal != id || !now.Before(p.until) || c.Origin != v.profile.Origin ||
		subtle.ConstantTimeCompare([]byte(c.Challenge), []byte(p.challenge)) != 1 {
		return VerifiedKey{}, ErrDenied
	}
	p.challenge = ""
	v.pending[channel] = p
	rec, ok := v.data.Records[a.CredentialID]
	proofRP := sha256.Sum256([]byte(v.profile.RPID))
	count := binary.BigEndian.Uint32(auth[33:])
	if !ok || rec.Revoked || rec.Principal != id || subtle.ConstantTimeCompare(auth[:32], proofRP[:]) != 1 ||
		auth[32] != 0x05 || count == 0 || count <= rec.SignCount {
		return VerifiedKey{}, ErrDenied
	}
	public, ok := parsePublic(rec.PublicKey)
	clientDigest := sha256.Sum256(clientRaw)
	var message [69]byte
	copy(message[:37], auth)
	copy(message[37:], clientDigest[:])
	verification := sha256.Sum256(message[:])
	if !ok || !ecdsa.VerifyASN1(public, verification[:], sig) || ctx.Err() != nil || !v.now().UTC().Before(p.until) {
		return VerifiedKey{}, ErrDenied
	}
	next := v.data
	next.Records = maps.Clone(v.data.Records)
	rec.SignCount = count
	next.Records[a.CredentialID] = rec
	if err := v.write(next); err != nil {
		return VerifiedKey{}, err
	}
	if ctx.Err() != nil || !v.profile.accepts(principal, v.now().UTC()) || !v.now().UTC().Before(p.until) {
		return VerifiedKey{}, ErrDenied
	}
	rawKey, e := x509.MarshalPKIXPublicKey(public)
	if e != nil || ctx.Err() != nil {
		return VerifiedKey{}, ErrDenied
	}
	fingerprint := sha256.Sum256(rawKey)
	return VerifiedKey{At: now, KeyID: hex.EncodeToString(fingerprint[:])}, nil
}
func (v *Provider) Close() error {
	if v == nil {
		return nil
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.closed || v.disk == nil {
		return nil
	}
	v.closed = true
	clear(v.pending)
	return v.disk.close()
}
