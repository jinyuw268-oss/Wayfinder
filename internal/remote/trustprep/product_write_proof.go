package trustprep

import "context"

// CurrentDeviceProofBinding returns the current registered verification key
// and its per-device generation to a trusted adapter which has already
// verified the Access assertion. This is intentionally not a Permit: it
// performs no private-key verification, records no verified presence and
// grants no authority to read or write. A fully verified request must obtain
// a fresh Permit and check that the current generation still matches.
func (s *Store) CurrentDeviceProofBinding(ctx context.Context, id string, p Principal) (publicKey string, generation uint64, err error) {
	if s == nil || ctx == nil || ctx.Err() != nil || !digestPattern.MatchString(id) {
		return "", 0, ErrDenied
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now().UTC()
	if ctx.Err() != nil || !s.active(now) || !validPrincipal(p, now) {
		return "", 0, ErrDenied
	}
	d, ok := s.data.Devices[id]
	if !ok || d.Revoked || d.Issuer != p.Issuer || d.Subject != p.Subject || d.Generation == 0 || d.PublicKey == "" {
		return "", 0, ErrDenied
	}
	return d.PublicKey, d.Generation, nil
}
