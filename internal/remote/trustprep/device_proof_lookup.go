package trustprep

// Standing is why a phone that proves its device key still cannot open a
// session. The values are the wire error codes of the refusal.
type Standing string

const (
	DeviceRevoked    Standing = "deviceRevoked"
	RemoteFrozen     Standing = "remoteFrozen"
	ApprovalRequired Standing = "approvalRequired"
)

// DeviceChallenge binds an in-flight proof to the grant that existed when
// the device key was selected. Only an active grant receives a private stamp.
// No part of this value is sent to the phone.
type DeviceChallenge struct {
	PublicKey string
	Standing  Standing

	id, instance      string
	principal         Principal
	epoch, generation uint64
}

// PrepareDeviceProof returns the key a phone with this ID must prove, together with
// the standing that bars it from a session, if any. It covers registered keys,
// including revoked and frozen ones, and proven pairing claims still awaiting
// local approval, each only for the Access identity they belong to. It grants
// nothing. The caller must not disclose the standing, or whether a key was
// found, before the proof of that key has verified.
func (s *Store) PrepareDeviceProof(id string, p Principal) (DeviceChallenge, error) {
	if s == nil || !digestPattern.MatchString(id) {
		return DeviceChallenge{}, ErrDenied
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now().UTC()
	if brokenClock(now) {
		s.disarm()
		return DeviceChallenge{}, ErrDenied
	}
	if !s.intact() || !validPrincipal(p, now) {
		return DeviceChallenge{}, ErrDenied
	}
	if d, ok := s.data.Devices[id]; ok {
		switch {
		case d.Issuer != p.Issuer || d.Subject != p.Subject:
			return DeviceChallenge{}, ErrDenied
		case d.Revoked:
			return DeviceChallenge{PublicKey: d.PublicKey, Standing: DeviceRevoked}, nil
		case s.data.Frozen:
			return DeviceChallenge{PublicKey: d.PublicKey, Standing: RemoteFrozen}, nil
		case !s.armed:
			return DeviceChallenge{}, ErrDenied
		}
		return DeviceChallenge{PublicKey: d.PublicKey, id: id, instance: s.instance,
			principal: p, epoch: s.data.Epoch, generation: d.Generation}, nil
	}
	for _, i := range s.data.Invites {
		if i.Proved && i.Device.ID == id && i.Device.Issuer == p.Issuer && i.Device.Subject == p.Subject && now.Before(i.Claim.Until) {
			return DeviceChallenge{PublicKey: i.Device.PublicKey, Standing: ApprovalRequired}, nil
		}
	}
	return DeviceChallenge{}, ErrDenied
}

// PermitAfterChallenge is for a trusted adapter that just verified a fresh
// signature with the key returned by PrepareDeviceProof.
func (s *Store) PermitAfterChallenge(ch DeviceChallenge) (Permit, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, ok := s.data.Devices[ch.id]
	if !ok || ch.instance != s.instance || ch.epoch != s.data.Epoch ||
		ch.generation != d.Generation || ch.PublicKey != d.PublicKey {
		s.recordDenied("session", ch.id, "stale-or-unavailable")
		return Permit{}, ErrDenied
	}
	return s.permitLocked(ch.id, ch.principal)
}

// PublicKeyForDeviceProof may be invoked only after the transport has verified
// the Access assertion. It grants no permission. A subsequent successful
// fresh private-key proof and PermitAfterDeviceProof are still required.
func (s *Store) PublicKeyForDeviceProof(id string, p Principal) (string, error) {
	ch, err := s.PrepareDeviceProof(id, p)
	if err != nil || ch.Standing != "" {
		return "", ErrDenied
	}
	return ch.PublicKey, nil
}
