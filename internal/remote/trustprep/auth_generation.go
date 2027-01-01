package trustprep

import (
	"encoding/hex"
	"time"
)

// BindAdministrativeGeneration must run before exposing a product listener.
// read is an atomic snapshot lookup. It must never acquire a settings lock or
// invoke subscribers. Only its digest is persisted in the private trust store.
func (s *Store) BindAdministrativeGeneration(read func() ([32]byte, uint64)) error {
	if s == nil || read == nil {
		return ErrUnsafe
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.readAuth != nil || s.armed {
		return ErrUnsafe
	}
	s.readAuth = read
	_, s.authVersion = read()
	return s.reconcileAuth(false)
}

// Distinguish a cleared password from a store awaiting its first binding.
const missingAuth = "0000000000000000000000000000000000000000000000000000000000000000"

func (s *Store) authGeneration() (string, uint64) {
	if s.readAuth == nil {
		return "", 0
	}
	digest, version := s.readAuth()
	return hex.EncodeToString(digest[:]), version
}

// Compare the published snapshot on every use, including while settings
// notification delivery or the durable freeze is still pending.
func (s *Store) authCurrent() bool {
	if s.readAuth == nil {
		return s.data.AuthGeneration == ""
	}
	digest, version := s.authGeneration()
	return digest != missingAuth && digest == s.data.AuthGeneration && version == s.authVersion
}

// RefreshAdministrativeGeneration coalesces delayed or duplicate callbacks
// without undoing a newer administrator decision.
func (s *Store) RefreshAdministrativeGeneration() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.readAuth == nil {
		return ErrUnsafe
	}
	return s.reconcileAuth(false)
}

// FreezeOnAdministrativeChange is the fail-closed trust reaction to the
// actual local settings module's committed password/key generation event.
// It never grants a device permission and needs no remote caller or identity.
func (s *Store) FreezeOnAdministrativeChange() error {
	if s == nil {
		return ErrUnsafe
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reconcileAuth(true)
}

func (s *Store) reconcileAuth(force bool) error {
	if !s.storageIntact() || s.readAuth == nil && s.data.AuthGeneration != "" {
		return ErrUnsafe
	}
	digest, version := s.authGeneration()
	if !force && digest == s.data.AuthGeneration && version == s.authVersion {
		return nil
	}
	s.disarm()
	err := s.commit("local-auth-changed", "", "", "", func(d *stored, _ time.Time) error {
		if d.Epoch == ^uint64(0) {
			return ErrUnsafe
		}
		// A brand-new store is already frozen and has no grant to invalidate.
		if !d.Frozen || len(d.Devices) != 0 || d.Recovery != nil {
			d.Epoch++
		}
		d.AuthGeneration = digest
		d.Frozen = true
		clear(d.Invites)
		d.Recovery = nil
		return nil
	})
	if err == nil {
		s.authVersion = version
	}
	return err
}
