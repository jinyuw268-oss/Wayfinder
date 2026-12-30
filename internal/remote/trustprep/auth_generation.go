package trustprep

import "time"

// FreezeOnAdministrativeChange is the fail-closed trust reaction to the
// actual local settings module's committed password/key generation event.
// It never grants a device permission and needs no remote caller or identity.
func (s *Store) FreezeOnAdministrativeChange() error {
	if s == nil {
		return ErrUnsafe
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.disarm()
	return s.change("local-auth-changed", "", func(d *stored, _ time.Time) error {
		if d.Epoch == ^uint64(0) {
			return ErrUnsafe
		}
		d.Epoch++
		d.Frozen = true
		d.Invites = make(map[string]invite)
		if d.Recovery != nil {
			d.Recovery = nil
		}
		return nil
	})
}
