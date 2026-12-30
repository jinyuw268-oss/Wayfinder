package trustprep

// SessionCurrent re-checks the authenticated device and trust generations
// without inventing an object scope or writing denied-request audit entries.
// Callers still need Allows for every action and each returned row.
func (s *Store) SessionCurrent(p Permit) bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now().UTC()
	if !s.active(now) || !now.Before(p.until) || p.instance != s.instance ||
		p.identity != s.data.Identity || p.epoch != s.data.Epoch {
		return false
	}
	d, ok := s.data.Devices[p.id]
	return ok && !d.Revoked && p.generation == d.Generation && p.issuer == d.Issuer && p.subject == d.Subject
}
