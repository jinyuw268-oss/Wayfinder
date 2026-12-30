package trustprep

// Standing is why a phone that proves its device key still cannot open a
// session. The values are the wire error codes of the refusal.
type Standing string

const (
	DeviceRevoked    Standing = "deviceRevoked"
	RemoteFrozen     Standing = "remoteFrozen"
	ApprovalRequired Standing = "approvalRequired"
)

// ProductProofKey returns the key a phone with this ID must prove, together with
// the standing that bars it from a session, if any. It covers registered keys,
// including revoked and frozen ones, and proven pairing claims still awaiting
// local approval, each only for the Access identity they belong to. It grants
// nothing. The caller must not disclose the standing, or whether a key was
// found, before the proof of that key has verified.
func (s *Store) ProductProofKey(id string, p Principal) (string, Standing, error) {
	if s == nil || !digestPattern.MatchString(id) {
		return "", "", ErrDenied
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now().UTC()
	if brokenClock(now) {
		s.disarm()
		return "", "", ErrDenied
	}
	if !s.intact() || !validPrincipal(p, now) {
		return "", "", ErrDenied
	}
	if d, ok := s.data.Devices[id]; ok {
		switch {
		case d.Issuer != p.Issuer || d.Subject != p.Subject:
			return "", "", ErrDenied
		case d.Revoked:
			return d.PublicKey, DeviceRevoked, nil
		case s.data.Frozen:
			return d.PublicKey, RemoteFrozen, nil
		case !s.armed:
			return "", "", ErrDenied
		}
		return d.PublicKey, "", nil
	}
	for _, i := range s.data.Invites {
		if i.Proved && i.Device.ID == id && i.Device.Issuer == p.Issuer && i.Device.Subject == p.Subject && now.Before(i.Claim.Until) {
			return i.Device.PublicKey, ApprovalRequired, nil
		}
	}
	return "", "", ErrDenied
}

// PublicKeyForDeviceProof may be invoked only after the transport has verified
// the Access assertion. It grants no permission. A subsequent successful
// fresh private-key proof and PermitAfterDeviceProof are still required.
func (s *Store) PublicKeyForDeviceProof(id string, p Principal) (string, error) {
	if s == nil || !digestPattern.MatchString(id) {
		return "", ErrDenied
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now().UTC()
	if !s.active(now) || !validPrincipal(p, now) {
		return "", ErrDenied
	}
	d, ok := s.data.Devices[id]
	if !ok || d.Revoked || d.Issuer != p.Issuer || d.Subject != p.Subject {
		return "", ErrDenied
	}
	return d.PublicKey, nil
}
