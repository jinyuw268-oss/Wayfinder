package auth

import (
	"net/http"
	"time"

	"wayfinder/internal/apiregistry"
)

// livePanelSession pins a single login to the auth instance and generation
// which accepted it. It never holds the request, signed cookie or signing key.
type livePanelSession struct {
	svc           *service
	gen           int64
	id            [sessionIDLen]byte
	opened, until time.Time
}

func bindPanelSession(r *http.Request) (livePanelSession, error) {
	s := current.Load()
	if s == nil || r == nil {
		return livePanelSession{}, errNotReady
	}
	if r.Context().Err() != nil {
		return livePanelSession{}, errSessionInvalid
	}
	cookies := r.CookiesNamed(apiregistry.SessionCookie)
	if len(cookies) == 0 {
		return livePanelSession{}, errNotLoggedIn
	}
	if len(cookies) != 1 {
		return livePanelSession{}, errSessionInvalid
	}
	if err := s.refresh(r.Context()); err != nil {
		return livePanelSession{}, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed || !s.loaded || s.haveGen < s.wantGen.Load() || current.Load() != s {
		return livePanelSession{}, errNotReady
	}
	if s.hash == "" {
		return livePanelSession{}, errNoPassword
	}
	now := s.now()
	sess, err := openToken(s.key, cookies[0].Value, now)
	if err != nil || s.revoked.has(sess.id, now) || r.Context().Err() != nil {
		return livePanelSession{}, errSessionInvalid
	}
	return livePanelSession{svc: s, gen: s.haveGen, id: sess.id, opened: now, until: sess.expiry}, nil
}

func (p livePanelSession) validLocked() bool {
	s := p.svc
	now := s.now()
	return !s.closed && s.loaded && current.Load() == s &&
		p.gen == s.haveGen && p.gen >= s.wantGen.Load() &&
		!now.Before(p.opened) && now.Before(p.until) && !s.revoked.has(p.id, now)
}

// PrepareStreamSession validates once at upgrade. Both the idle monitor and
// each outgoing message check the same session without renewing its expiry.
func (authenticator) PrepareStreamSession(r *http.Request) (func() error, error) {
	p, err := bindPanelSession(r)
	if err != nil {
		return nil, err
	}
	return func() error {
		p.svc.mu.RLock()
		defer p.svc.mu.RUnlock()
		if !p.validLocked() {
			return errSessionInvalid
		}
		return nil
	}, nil
}
