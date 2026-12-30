package trustprep

import (
	"context"
	"slices"
	"time"
)

type ProductPhone struct {
	ID        string `json:"id"`
	Alias     string `json:"alias"`
	Self      bool   `json:"self"`
	CanRevoke bool   `json:"canRevoke"`
}

type ProductEvent struct {
	OperationID string    `json:"operationId,omitempty"`
	Result      string    `json:"result,omitempty"`
	Alias       string    `json:"alias,omitempty"`
	At          time.Time `json:"at"`
	Action      string    `json:"action"`
	Revision    uint64    `json:"revision"`
}

type ProductAccount struct {
	Role       string         `json:"role,omitempty"`
	Phones     []ProductPhone `json:"phones,omitempty"`
	Events     []ProductEvent `json:"events,omitempty"`
	NextBefore uint64         `json:"nextBefore,omitzero"`
}

// Administrative scope never crosses an Access principal. Only the owner
// can revoke a different administrator. A viewer may always revoke itself.
func mayRevokePhone(d, target Device) bool {
	if d.Revoked || target.Revoked {
		return false
	}
	if d.ID == target.ID {
		return true
	}
	if d.Issuer != target.Issuer || d.Subject != target.Subject || target.Role == LabAuthorizationAdmin ||
		d.Role != LabAuthorizationAdmin || !slices.ContainsFunc(d.Maintenance, func(g MaintenanceScope) bool {
		return g.Action == "device.revoke" && slices.Contains(g.Targets, "catalog")
	}) {
		return false
	}
	for _, id := range target.Scope {
		if !slices.Contains(d.Scope, id) {
			return false
		}
	}
	return true
}

func (s *Store) ProductAccount(p Permit, before uint64, overview bool) (ProductAccount, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var a ProductAccount
	d := s.data.Devices[p.id]
	now := s.now().UTC()
	if !s.active(now) || !samePermit(s, p, d, now) {
		return a, ErrDenied
	}
	if !overview {
		return a, nil
	}
	switch d.Role {
	case Viewer:
		a.Role = "viewer"
	case LabMaintainer:
		a.Role = "maintainer"
	case LabAuthorizationAdmin:
		a.Role = "administrator"
	default:
		return a, ErrDenied
	}
	for _, phone := range s.data.Devices {
		if mayRevokePhone(d, phone) {
			a.Phones = append(a.Phones, ProductPhone{phone.ID, phone.Alias, d.ID == phone.ID, true})
		}
	}
	// Audit references are deliberately shortened. Ambiguous prefixes
	// cannot be used for disclosure, even if the other device was revoked.
	ref := d.ID[:12]
	for id := range s.data.Devices {
		if id != d.ID && len(id) >= 12 && id[:12] == ref {
			return a, nil
		}
	}
	for i := len(s.data.Audit) - 1; i >= 0; i-- {
		e := s.data.Audit[i]
		if e.DeviceRef != ref || before != 0 && e.Revision >= before || e.At.Before(now.Add(-30*24*time.Hour)) || e.At.After(now) {
			continue
		}
		if len(a.Events) == 20 {
			a.NextBefore = a.Events[len(a.Events)-1].Revision
			break
		}
		a.Events = append(a.Events, ProductEvent{At: e.At.UTC(), Action: e.Action, Revision: e.Revision, Alias: d.Alias, OperationID: e.OperationID, Result: e.Result})
	}
	return a, nil
}

// Only engine-issued references and phases. Never persist wire contents.
func (s *Store) ProductOutcome(p Permit, id, result string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !idPattern.MatchString(id) || !idPattern.MatchString(result) {
		return ErrInvalid
	}
	return s.record("maintenance-outcome", p.id, id, result, func(n *stored, now time.Time) error {
		if !samePermit(s, p, n.Devices[p.id], now) || !s.armed || n.Frozen {
			return ErrDenied
		}
		return nil
	})
}

// Device receipts have their own operation IDs. They are never derived from
// an invitation, device key, challenge or human verification code.
func (s *Store) recordDevice(action, actor string, change func(*stored, time.Time) error) error {
	id, err := newID(24)
	if err != nil {
		return ErrUnsafe
	}
	return s.record(action, actor, id, "ok", change)
}

func (s *Store) CanRevokeProductPhone(p Permit, target string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now().UTC()
	d := s.data.Devices[p.id]
	other, ok := s.data.Devices[target]
	return ok && s.active(now) && samePermit(s, p, d, now) && mayRevokePhone(d, other)
}

// Only the verified, single-use signed command adapter calls this method.
// Scope, generations and cancellation are checked at the durable mutation.
func (s *Store) RevokeProductPhone(ctx context.Context, p Permit, target string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ctx.Err() != nil || !s.active(s.now()) || !digestPattern.MatchString(target) {
		return ErrDenied
	}
	var loss productLoss
	err := s.recordDevice("device-revoke", p.id, func(n *stored, now time.Time) error {
		d := n.Devices[p.id]
		other, ok := n.Devices[target]
		if !ok || !samePermit(s, p, d, now) || !mayRevokePhone(d, other) || other.Generation == ^uint64(0) || ctx.Err() != nil {
			return ErrDenied
		}
		if p.id != target && canSponsor(d) {
			loss = productLoss{p.id, n.Identity, d.Generation, n.Epoch, now}
		}
		other.Revoked = true
		other.Generation++
		n.Devices[target] = other
		for key, i := range n.Invites {
			if i.Device.ID == target || i.Sponsor != nil && i.Sponsor.Admin == target {
				delete(n.Invites, key)
			}
		}
		return nil
	})
	if err == nil && loss.admin != "" {
		if s.recentLosses == nil {
			s.recentLosses = make(map[string]productLoss)
		}
		s.recentLosses[target] = loss
	}
	return err
}
