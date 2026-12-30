// Package recoveryfactor verifies a locally pinned independent recovery signature.
// A normal Access assertion alone cannot authorize recovery.
package recoveryfactor

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"regexp"
	"strings"
	"sync"
	"time"

	json "encoding/json/v2"

	"wayfinder/internal/remote/trustprep"
)

const prefix = "wf-factor1"
const userPresence = "independent-user-presence"
const signedDomain = "wayfinder-independent-factor-v1\x00"
const maxSamples = 128
const factorLife = 30 * time.Second

var issuerID = regexp.MustCompile(`^[a-z][a-z0-9-]{2,39}$`)
var routerID = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)
var digest = regexp.MustCompile(`^[a-f0-9]{64}$`)

// Statement is interpreted only after its exact independent signature is verified.
type Statement struct {
	Version   int    `json:"version"`
	Issuer    string `json:"issuer"`
	Router    string `json:"router"`
	Principal string `json:"principal"`
	Channel   string `json:"channel"`
	Nonce     string `json:"nonce"`
	Method    string `json:"method"`
	Verified  string `json:"verifiedAt"`
	Expires   string `json:"expiresAt"`
}

type Verifier struct {
	issuer, router string
	pub            ed25519.PublicKey
	mu             sync.Mutex
	usedNonce      map[string]time.Time
	usedChannel    map[string]time.Time
	now            func() time.Time
}

func NewIsolated(explicit bool, issuer, router, publicKey string) (*Verifier, error) {
	return NewPinned(explicit, issuer, router, publicKey)
}

// NewPinned pins the public verification key of a separately operated
// user-presence signer. It never supplies or contacts that issuer.
func NewPinned(explicit bool, issuer, router, publicKey string) (*Verifier, error) {
	key, err := decode(publicKey, ed25519.PublicKeySize)
	if !explicit || !issuerID.MatchString(issuer) || !routerID.MatchString(router) || err != nil ||
		len(key) != ed25519.PublicKeySize || bytes.Equal(key, make([]byte, ed25519.PublicKeySize)) {
		return nil, trustprep.ErrDenied
	}
	return &Verifier{issuer: issuer, router: router, pub: ed25519.PublicKey(key), usedNonce: map[string]time.Time{},
		usedChannel: map[string]time.Time{}, now: time.Now}, nil
}

// PrincipalDigest binds the assertion to the exact Access account as seen
// by both independently configured parties, without persisting that identity.
func PrincipalDigest(issuer, subject string) string {
	sum := sha256.Sum256([]byte(issuer + "\x00" + subject))
	return hex.EncodeToString(sum[:])
}

// SigningMessage defines the canonical bytes for the separate verifier.
// Real user presence must be established by that issuer, not by this code.
func SigningMessage(s Statement) ([]byte, error) {
	body, err := json.Marshal(s)
	if err != nil {
		return nil, trustprep.ErrDenied
	}
	return append([]byte(signedDomain), body...), nil
}

func decode(raw string, max int) ([]byte, error) {
	if len(raw) == 0 || len(raw) > base64.RawURLEncoding.EncodedLen(max) {
		return nil, trustprep.ErrDenied
	}
	d, err := base64.RawURLEncoding.Strict().DecodeString(raw)
	if err != nil || base64.RawURLEncoding.EncodeToString(d) != raw {
		return nil, trustprep.ErrDenied
	}
	return d, nil
}

func strictTime(raw string) (time.Time, bool) {
	t, err := time.Parse(time.RFC3339Nano, raw)
	return t, err == nil && t.UTC().Format(time.RFC3339Nano) == raw
}

// Verify consumes at most one short-lived nonce per authenticated TLS
// channel; it returns only the trusted issuer's observed time.
func (v *Verifier) Verify(ctx context.Context, principal trustprep.Principal, channel, assertion string) (time.Time, error) {
	if v == nil || ctx.Err() != nil || !digest.MatchString(channel) || len(assertion) > 1536 {
		return time.Time{}, trustprep.ErrDenied
	}
	parts := strings.Split(assertion, ".")
	if len(parts) != 3 || parts[0] != prefix {
		return time.Time{}, trustprep.ErrDenied
	}
	body, err := decode(parts[1], 1024)
	if err != nil {
		return time.Time{}, trustprep.ErrDenied
	}
	defer clear(body)
	sig, err := decode(parts[2], ed25519.SignatureSize)
	if err != nil || len(sig) != ed25519.SignatureSize {
		return time.Time{}, trustprep.ErrDenied
	}
	var s Statement
	if json.Unmarshal(body, &s, json.RejectUnknownMembers(true)) != nil ||
		s.Version != 1 || s.Issuer != v.issuer || s.Router != v.router || s.Method != userPresence ||
		s.Channel != channel || s.Principal != PrincipalDigest(principal.Issuer, principal.Subject) || !digest.MatchString(s.Nonce) {
		return time.Time{}, trustprep.ErrDenied
	}
	message, err := SigningMessage(s)
	if err != nil {
		return time.Time{}, trustprep.ErrDenied
	}
	defer clear(message)
	if !bytes.Equal(body, message[len(signedDomain):]) || !ed25519.Verify(v.pub, message, sig) {
		return time.Time{}, trustprep.ErrDenied
	}
	from, ok := strictTime(s.Verified)
	until, validUntil := strictTime(s.Expires)
	if !ok || !validUntil || !from.Before(until) || until.Sub(from) > factorLife || until.After(principal.Expiry) {
		return time.Time{}, trustprep.ErrDenied
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	now := v.now().UTC()
	if ctx.Err() != nil || from.After(now) || !now.Before(until) || now.Year() < 2024 || now.Year() > 2100 {
		return time.Time{}, trustprep.ErrDenied
	}
	for n, t := range v.usedNonce {
		if !now.Before(t) {
			delete(v.usedNonce, n)
		}
	}
	for ch, t := range v.usedChannel {
		if !now.Before(t) {
			delete(v.usedChannel, ch)
		}
	}
	if len(v.usedNonce) >= maxSamples || !v.usedNonce[s.Nonce].IsZero() || !v.usedChannel[channel].IsZero() {
		return time.Time{}, trustprep.ErrDenied
	}
	v.usedNonce[s.Nonce] = until
	v.usedChannel[channel] = until
	return from.UTC(), nil
}
