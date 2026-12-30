package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"net/http"
)

// CurrentLocalSession returns an opaque, installation-specific binding for
// the verified panel session. Neither the cookie nor the session ID is exposed.
func (authenticator) CurrentLocalSession(r *http.Request) ([32]byte, error) {
	s := current.Load()
	if s == nil {
		return [32]byte{}, errNotReady
	}
	binding, _, err := s.localSession(r)
	return binding, err
}

// ReauthenticateLocalSession requires the existing panel cookie AND a fresh
// check of the current panel password. It neither rotates nor writes settings.
func (authenticator) ReauthenticateLocalSession(r *http.Request, password string) ([32]byte, error) {
	s := current.Load()
	if s == nil || len(password) == 0 || len(password) > 1024 {
		return [32]byte{}, errSessionInvalid
	}
	binding, encoded, err := s.localSession(r)
	if err != nil {
		return [32]byte{}, err
	}
	client := clientKey(r.RemoteAddr)
	if err := s.lockError(client, s.now()); err != nil {
		return [32]byte{}, err
	}
	release, err := acquireHashSlot(r.Context())
	if err != nil {
		return [32]byte{}, err
	}
	defer release()
	if err := s.lockError(client, s.now()); err != nil {
		return [32]byte{}, err
	}
	ok, _, err := matchPassword(password, encoded)
	if err != nil {
		return [32]byte{}, err
	}
	if !ok {
		s.throttle.fail(client, s.now())
		return [32]byte{}, errWrongPassword
	}
	latest, hash, err := s.localSession(r)
	if err != nil || !hmac.Equal(latest[:], binding[:]) || hash != encoded {
		return [32]byte{}, errSessionInvalid
	}
	s.throttle.reset(client)
	return binding, nil
}

func (s *service) localSession(r *http.Request) ([32]byte, string, error) {
	ctx := r.Context()
	v, err := s.view(ctx)
	if err != nil || v.store == nil || len(v.key) != sessionKeyLen || v.hash == "" || ctx.Err() != nil {
		return [32]byte{}, "", errSessionInvalid
	}
	// Fail closed on disk/read failure rather than using a cached password
	// generation for a sensitive approval. A concurrent settings update must
	// also be visible via its normal settings subscription.
	doc, err := v.store.Load(ctx)
	if err != nil || doc == nil || doc.Auth.PasswordHash != v.hash ||
		!hmac.Equal(decodeSessionKey(doc.Auth.SessionKey), v.key) {
		return [32]byte{}, "", errSessionInvalid
	}
	got, _, ok := s.sessionOf(r, v.key, s.now())
	if !ok || !s.fresh() || ctx.Err() != nil || current.Load() != s {
		return [32]byte{}, "", errSessionInvalid
	}
	m := hmac.New(sha256.New, v.key)
	_, _ = m.Write([]byte("wf-local-device-authority-session\x00"))
	_, _ = m.Write(got.id[:])
	_, _ = m.Write([]byte(v.hash))
	return [32]byte(m.Sum(nil)), v.hash, nil
}
