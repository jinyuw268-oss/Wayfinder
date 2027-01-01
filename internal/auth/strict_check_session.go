package auth

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"time"
)

const strictCheckPinLifetime = 2 * time.Second

// PrepareStrictCheckSession binds experimental local diagnostics to a live
// signed panel session. Refresh is performed before the device provider may
// acquire its own settings/runtime locks. The returned closure retains a
// short-lived session identity, never the cookie or request, then checks only
// in-memory generation/revocation/expiry while pinning a bounded memory
// transition. The returned principal is for this operation only, not export.
func (authenticator) PrepareStrictCheckSession(r *http.Request) (string, func(context.Context, func() error) error, error) {
	p, err := bindPanelSession(r)
	if err != nil {
		return "", nil, err
	}
	s := p.svc
	s.mu.RLock()
	defer s.mu.RUnlock()
	if !p.validLocked() {
		return "", nil, errSessionInvalid
	}
	mac := hmac.New(sha256.New, s.key)
	_, _ = mac.Write([]byte("wayfinder-strict-check-principal-v1\x00"))
	_, _ = mac.Write(p.id[:])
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
	if limit := p.opened.Add(lifetime); limit.Before(p.until) {
		p.until = limit
	}
	pin := func(ctx context.Context, use func() error) error {
		if ctx == nil || use == nil || ctx.Err() != nil {
			return errSessionInvalid
		}
		s.mu.RLock()
		defer s.mu.RUnlock()
		if ctx.Err() != nil || !p.validLocked() {
			return errSessionInvalid
		}
		return use()
	}
	return principal, pin, nil
}
