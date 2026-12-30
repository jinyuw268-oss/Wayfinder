package remote

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	json "encoding/json/v2"
	"errors"
	"io"
	"math/big"
	"net"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
)

var errAssertion = errors.New("access assertion rejected")
var teamIssuer = regexp.MustCompile(`^https://[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.cloudflareaccess\.com$`)
var kidPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

type Principal struct {
	Issuer, Subject string
	Expiry          time.Time
}

type AssertionVerifier interface {
	Verify(context.Context, string) (Principal, error)
}

// Access validates only assertions forwarded by the configured Access tenant.
// It never takes a key or URL from the token and never accepts a client bearer as a JWT.
type Access struct {
	issuer, aud             string
	client                  *http.Client
	now                     func() time.Time
	mu                      sync.Mutex
	keys                    map[string]*rsa.PublicKey
	validUntil, lastAttempt time.Time
	clockMu                 sync.Mutex
	clockBase, clockLast    time.Time
	clockFenced             bool
}

func NewAccess(issuer, audience string) (*Access, error) {
	return NewAccessWithDialer(issuer, audience, nil)
}

// NewAccessWithDialer keeps the fixed key endpoint and TLS policy while
// allowing the local product to create its TCP socket as a dedicated user.
func NewAccessWithDialer(issuer, audience string, dial func(context.Context, string, string) (net.Conn, error)) (*Access, error) {
	if !teamIssuer.MatchString(issuer) || audience == "" || len(audience) > 160 || strings.TrimSpace(audience) != audience {
		return nil, errors.New("configure a specific Cloudflare Access issuer and audience")
	}
	a := &Access{issuer: issuer, aud: audience, now: time.Now, client: &http.Client{
		Timeout:       5 * time.Second,
		Transport:     &http.Transport{DialContext: dial, DisableKeepAlives: dial != nil, TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
	if _, sane := a.checkedNow(); !sane {
		return nil, errors.New("local clock is not dependable for Access")
	}
	return a, nil
}

type tokenHeader struct {
	Alg   string   `json:"alg"`
	KeyID string   `json:"kid"`
	Crit  []string `json:"crit"`
}

type tokenClaims struct {
	Iss string   `json:"iss"`
	Sub string   `json:"sub"`
	Aud []string `json:"aud"`
	Exp int64    `json:"exp"`
	Nbf *int64   `json:"nbf"`
	Iat int64    `json:"iat"`
}

func decodePart(src string, dst any) error {
	data, err := base64.RawURLEncoding.DecodeString(src)
	if err != nil || base64.RawURLEncoding.EncodeToString(data) != src || json.Unmarshal(data, dst) != nil {
		return errAssertion
	}
	return nil
}

func (a *Access) Verify(ctx context.Context, raw string) (Principal, error) {
	if len(raw) < 16 || len(raw) > 16<<10 {
		return Principal{}, errAssertion
	}
	parts := strings.Split(raw, ".")
	if len(parts) != 3 {
		return Principal{}, errAssertion
	}
	var h tokenHeader
	var p tokenClaims
	if decodePart(parts[0], &h) != nil || h.Alg != "RS256" || len(h.Crit) > 0 || !kidPattern.MatchString(h.KeyID) ||
		decodePart(parts[1], &p) != nil || p.Iss != a.issuer || !safeSubject(p.Sub) {
		return Principal{}, errAssertion
	}
	audOK := false
	for _, v := range p.Aud {
		if v == a.aud {
			audOK = true
		}
	}
	at, sane := a.checkedNow()
	now := at.Unix()
	if !sane || !audOK || p.Exp <= now || p.Iat <= 0 || p.Iat > now+30 || p.Iat >= p.Exp ||
		p.Nbf != nil && (*p.Nbf > now || *p.Nbf >= p.Exp) {
		return Principal{}, errAssertion
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || len(sig) < 256 || len(sig) > 512 || base64.RawURLEncoding.EncodeToString(sig) != parts[2] {
		return Principal{}, errAssertion
	}
	key, err := a.key(ctx, h.KeyID)
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err != nil || rsa.VerifyPKCS1v15(key, crypto.SHA256, digest[:], sig) != nil {
		return Principal{}, errAssertion
	}
	if at, sane := a.checkedNow(); !sane || !at.Before(time.Unix(p.Exp, 0)) {
		return Principal{}, errAssertion
	}
	return Principal{p.Iss, p.Sub, time.Unix(p.Exp, 0)}, nil
}

func (a *Access) key(ctx context.Context, id string) (*rsa.PublicKey, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	now, sane := a.checkedNow()
	if !sane {
		return nil, errAssertion
	}
	if key := a.keys[id]; key != nil && now.Before(a.validUntil) {
		return key, nil
	}
	if now.Sub(a.lastAttempt) < 5*time.Second {
		return nil, errAssertion
	}
	a.lastAttempt = now
	keys, err := a.fetch(ctx)
	if err != nil {
		return nil, errAssertion
	}
	now, sane = a.checkedNow()
	if !sane {
		return nil, errAssertion
	}
	a.keys = keys
	a.validUntil = now.Add(5 * time.Minute)
	key := keys[id]
	if key == nil {
		return nil, errAssertion
	}
	return key, nil
}

// CheckKeyEndpoint tests the configured public key request independently
// of real assertions. It neither consults nor changes the verification cache.
func (a *Access) CheckKeyEndpoint(ctx context.Context) bool {
	if a == nil || ctx == nil || ctx.Err() != nil || a.client == nil {
		return false
	}
	if _, sane := a.checkedNow(); !sane {
		return false
	}
	probe, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	_, err := a.fetch(probe)
	_, sane := a.checkedNow()
	return err == nil && sane && probe.Err() == nil
}

func (a *Access) fetch(ctx context.Context) (map[string]*rsa.PublicKey, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.issuer+"/cdn-cgi/access/certs", nil)
	if err != nil {
		return nil, errAssertion
	}
	resp, err := a.client.Do(req)
	if err != nil {
		return nil, errAssertion
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, errAssertion
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, (64<<10)+1))
	var doc struct {
		Keys []struct {
			Kid string `json:"kid"`
			Kty string `json:"kty"`
			Alg string `json:"alg"`
			Use string `json:"use"`
			N   string `json:"n"`
			E   string `json:"e"`
		} `json:"keys"`
	}
	if err != nil || len(raw) > 64<<10 || json.Unmarshal(raw, &doc) != nil || len(doc.Keys) == 0 || len(doc.Keys) > 8 {
		return nil, errAssertion
	}
	out := map[string]*rsa.PublicKey{}
	for _, v := range doc.Keys {
		if v.Kty != "RSA" || v.Alg != "RS256" || v.Use != "sig" || v.E != "AQAB" || !kidPattern.MatchString(v.Kid) || out[v.Kid] != nil {
			return nil, errAssertion
		}
		mod, err := base64.RawURLEncoding.DecodeString(v.N)
		key := &rsa.PublicKey{N: new(big.Int).SetBytes(mod), E: 65537}
		if err != nil || key.N.BitLen() < 2048 || key.N.BitLen() > 4096 || key.N.Bit(0) != 1 {
			return nil, errAssertion
		}
		out[v.Kid] = key
	}
	return out, nil
}

func safeSubject(s string) bool {
	return s != "" && len(s) <= 256 && !strings.ContainsAny(s, "\x00\r\n") && strings.TrimSpace(s) == s
}
