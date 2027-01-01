package trustprep

import "time"

// A disappearing channel can only withdraw its own still-pending grant.
// Never require a fresh credential to take away this ephemeral capability.
func (s *Store) DiscardPhoneInvitation(ref, expected string) error {
	if !digestPattern.MatchString(ref) || !digestPattern.MatchString(expected) {
		return ErrDenied
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	i, ok := s.data.Invites[ref]
	if !ok || i.Sponsor != nil || i.Expected != expected {
		return ErrDenied
	}
	return s.change("phone-cancel", expected, func(n *stored, _ time.Time) error {
		delete(n.Invites, ref)
		return nil
	})
}
