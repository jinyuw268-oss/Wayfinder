package auth

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"time"

	"wayfinder/internal/apiregistry"
)

const strictCheckPinLifetime = 2 * time.Second

// PrepareStrictCheckSession binds experimental local diagnostics to a live
// signed panel session. Refresh is performed before the device provider may
// acquire its own settings/runtime locks. The returned closure retains a
// short-lived session identity, never the cookie or request, then checks only
// in-memory generation/revocation/expiry while pinning a bounded memory
// transition. The returned principal is for this operation only, not export.
func (authenticator) PrepareStrictCheckSession(r *http.Request) (string, func(context.Context, func() error) error, error) {
	s := current.Load()
	if s == nil || r == nil {
		return "", nil, errNotReady
	}
	if r.Context().Err() != nil {
		return "", nil, errSessionInvalid
	}
	cookies := r.CookiesNamed(apiregistry.SessionCookie)
	if len(cookies) == 0 {
		return "", nil, errNotLoggedIn
	}
	if len(cookies) != 1 {
		return "", nil, errSessionInvalid
	}
	if err := s.refresh(r.Context()); err != nil {
		return "", nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed || !s.loaded || s.haveGen < s.wantGen.Load() || current.Load() != s {
		return "", nil, errNotReady
	}
	if s.hash == "" {
		return "", nil, errNoPassword
	}
	now := s.now()
	sess, err := openToken(s.key, cookies[0].Value, now)
	if err != nil || s.revoked.has(sess.id, now) || r.Context().Err() != nil {
		return "", nil, errSessionInvalid
	}
	mac := hmac.New(sha256.New, s.key)
	_, _ = mac.Write([]byte("wayfinder-strict-check-principal-v1\x00"))
	_, _ = mac.Write(sess.id[:])
	principal := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	lifetime := strictCheckPinLifetime
	// A single explicitly started measurement can take ten seconds. Every
	// effect still pins the same live generation, session, revocation and expiry.
	switch r.Method {
	case http.MethodPost:
		lifetime = 15 * time.Second
	case http.MethodGet:
		// A read can revalidate several independent, bounded mTLS receipts.
		lifetime = 10 * time.Second
	}
	gen, until := s.haveGen, now.Add(lifetime)
	if sess.expiry.Before(until) {
		until = sess.expiry
	}
	id := sess.id
	pin := func(ctx context.Context, use func() error) error {
		if ctx == nil || use == nil || ctx.Err() != nil {
			return errSessionInvalid
		}
		s.mu.RLock()
		defer s.mu.RUnlock()
		check := s.now()
		if ctx.Err() != nil || s.closed || !s.loaded || current.Load() != s ||
			s.haveGen != gen || gen < s.wantGen.Load() ||
			check.Before(now) || !check.Before(until) || s.revoked.has(id, check) {
			return errSessionInvalid
		}
		return use()
	}
	return principal, pin, nil
}
