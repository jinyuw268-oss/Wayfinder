package trustprep

import (
	"context"
	"slices"
	"time"
)

// An opportunity to issue an invitation exists only in the process that
// durably revoked the lost phone. Neither a device ID nor an audit entry is
// authority to replace it.
type productLoss struct {
	admin, identity   string
	generation, epoch uint64
	at                time.Time
}

type productSponsor struct {
	Admin      string `json:"admin"`
	Lost       string `json:"lost"`
	Generation uint64 `json:"generation"`
}

type ProductInvitation struct {
	Invitation
	Scope []string
}

type ProductReplacement struct {
	DeviceID string
	Alias    string
	Scope    []string
}

func canSponsor(d Device) bool {
	has := func(action string) bool {
		return slices.ContainsFunc(d.Maintenance, func(g MaintenanceScope) bool {
			return g.Action == action && len(g.Targets) == 1 && g.Targets[0] == "catalog"
		})
	}
	return !d.Revoked && d.Role == LabAuthorizationAdmin && has("device.revoke") && has("device.invite")
}

func (s *Store) ProductInvitationEnabled(p Permit) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, ok := s.maintainLocked(p)
	return ok && canSponsor(d)
}

func replacementScope(n *stored, sponsor productSponsor) ([]string, bool) {
	d, ok := n.Devices[sponsor.Admin]
	lost, found := n.Devices[sponsor.Lost]
	if !ok || !found || !lost.Revoked || d.Generation != sponsor.Generation || d.ID == lost.ID || !canSponsor(d) {
		return nil, false
	}
	// Check the same principal, role and scope constraints as the revocation.
	lost.Revoked = false
	if !mayRevokePhone(d, lost) {
		return nil, false
	}
	return lost.Scope, true
}

// A change to a sponsor's generation invalidates unconsumed invitations
// in the same durable update that withdraws or replaces their grant.
func (i invite) currentSponsor(n *stored) bool {
	if i.Sponsor == nil {
		return true
	}
	scope, ok := replacementScope(n, *i.Sponsor)
	d := n.Devices[i.Sponsor.Admin]
	return ok && slices.Equal(scope, i.Scope) && (i.Device.ID == "" || i.Device.Issuer == d.Issuer && i.Device.Subject == d.Subject)
}

func (i invite) acceptsSponsor(n *stored, p Principal, now time.Time) bool {
	if i.Sponsor == nil {
		return true
	}
	owner := n.Devices[i.Sponsor.Admin]
	return i.currentSponsor(n) && owner.Issuer == p.Issuer && owner.Subject == p.Subject &&
		!now.Before(i.Until.Add(-inviteTTL)) && now.Before(i.Until)
}

func (s *Store) eligibleLoss(n *stored, p Permit, target string, now time.Time) ([]string, bool) {
	loss, ok := s.recentLosses[target]
	if !ok || !s.armed || n.Frozen || loss.admin != p.id || loss.generation != p.generation || loss.epoch != n.Epoch ||
		loss.identity != n.Identity || now.Before(loss.at) || !now.Before(loss.at.Add(10*time.Minute)) || !samePermit(s, p, n.Devices[p.id], now) {
		return nil, false
	}
	return replacementScope(n, productSponsor{p.id, target, p.generation})
}

func (s *Store) CanInviteReplacement(p Permit, target string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now().UTC()
	if !s.active(now) {
		return false
	}
	_, ok := s.eligibleLoss(&s.data, p, target, now)
	return ok
}

// IssueProductInvitation follows a fresh, device-signed command. Only the
// digest of the one-use secret is persisted. The local approval flow cannot
// approve these invitations on behalf of the issuing administrator.
func (s *Store) IssueProductInvitation(ctx context.Context, p Permit, target string) (ProductInvitation, error) {
	if ctx.Err() != nil || !digestPattern.MatchString(target) {
		return ProductInvitation{}, ErrDenied
	}
	raw, err := newID(32)
	if err != nil {
		return ProductInvitation{}, ErrUnsafe
	}
	ref := hash(raw)
	s.mu.Lock()
	defer s.mu.Unlock()
	var out ProductInvitation
	err = s.recordDevice("device-invite", p.id, func(n *stored, now time.Time) error {
		scope, ok := s.eligibleLoss(n, p, target, now)
		if !ok || ctx.Err() != nil {
			return ErrDenied
		}
		for key, v := range n.Invites {
			if !now.Before(v.Until) {
				delete(n.Invites, key)
			}
		}
		if _, found := n.Invites[ref]; found || len(n.Invites) >= maxInvites {
			return ErrDenied
		}
		until := now.Add(inviteTTL)
		n.Invites[ref] = invite{Epoch: n.Epoch, Until: until, Scope: slices.Clone(scope), Sponsor: &productSponsor{p.id, target, p.generation}}
		out = ProductInvitation{Invitation: Invitation{raw, ref, until}, Scope: slices.Clone(scope)}
		return nil
	})
	if err != nil {
		return ProductInvitation{}, err
	}
	delete(s.recentLosses, target)
	return out, nil
}

func (s *Store) pendingProductInvite(n *stored, p Permit, lost, code string, now time.Time) (string, invite, bool) {
	if !s.armed || n.Frozen || len(code) != 8 || !samePermit(s, p, n.Devices[p.id], now) {
		return "", invite{}, false
	}
	for ref, i := range n.Invites {
		if i.Sponsor == nil || i.Sponsor.Admin != p.id || i.Sponsor.Lost != lost || !i.Proved || i.Epoch != n.Epoch ||
			!now.Before(i.Claim.Until) || !exact(i.Claim.ConfirmationCode(), code) ||
			!i.acceptsSponsor(n, Principal{Issuer: p.issuer, Subject: p.subject, Expiry: p.until}, now) ||
			i.Device.Issuer != p.issuer || i.Device.Subject != p.subject || i.Device.Role != Viewer ||
			len(i.Device.Maintenance) != 0 || i.Device.SelfReplace || i.Device.Revoked {
			continue
		}
		return ref, i, true
	}
	return "", invite{}, false
}

func (s *Store) PendingProductReplacement(p Permit, lost, code string) (ProductReplacement, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now().UTC()
	if !s.active(now) {
		return ProductReplacement{}, ErrDenied
	}
	_, i, ok := s.pendingProductInvite(&s.data, p, lost, code, now)
	if !ok {
		return ProductReplacement{}, ErrDenied
	}
	return ProductReplacement{i.Device.ID, i.Device.Alias, slices.Clone(i.Scope)}, nil
}

func (s *Store) ConfirmProductInvitation(ctx context.Context, p Permit, lost, code string, expected ProductReplacement) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.recordDevice("device-confirm-invite", p.id, func(n *stored, now time.Time) error {
		ref, i, ok := s.pendingProductInvite(n, p, lost, code, now)
		if !ok || ctx.Err() != nil || i.Device.ID != expected.DeviceID || i.Device.Alias != expected.Alias ||
			!slices.Equal(i.Scope, expected.Scope) || len(n.Devices) >= maxDevices {
			return ErrDenied
		}
		if _, exists := n.Devices[expected.DeviceID]; exists {
			return ErrDenied
		}
		d := i.Device
		d.Generation, d.RegisteredAt = 1, now
		n.Devices[d.ID] = d
		delete(n.Invites, ref)
		return nil
	})
}
