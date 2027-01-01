package trustprep

import (
	"context"
	"crypto/ecdsa"
	"crypto/sha256"
	"slices"
	"time"
)

const (
	LabMaintainer         = "labMaintainer"
	LabAuthorizationAdmin = "labAuthorizationAdmin"
)

// MaintenanceScope never creates a generic admin or release action. Its
// controlled operations and target IDs are individually selected locally.
type MaintenanceScope struct {
	Action  string   `json:"action"`
	Targets []string `json:"targets"`
}

func permittedLabAction(action string) bool {
	switch action {
	case "proxy.select", "strict.changeExit", "strict.pause", "strict.resume", "strict.check", "subscription.refresh", "subscription.replaceSecret", "chain.update", "chain.test", "chain.edit", "exit.replaceSecret", "device.revoke", "device.invite":
		return true
	default:
		return false
	}
}

func cloneMaintenance(list []MaintenanceScope) []MaintenanceScope {
	if len(list) == 0 {
		return nil
	}
	out := slices.Clone(list)
	for i := range out {
		out[i].Targets = slices.Clone(out[i].Targets)
	}
	return out
}

func elevatedLabAction(action string) bool {
	return action == "chain.edit" || action == "chain.update" || action == "exit.replaceSecret" || action == "device.revoke" || action == "device.invite" || action == "subscription.replaceSecret"
}

func validDeviceRole(role string, read []string, writes []MaintenanceScope) bool {
	if role == Viewer {
		return len(writes) == 0
	}
	if (role != LabMaintainer && role != LabAuthorizationAdmin) || len(writes) == 0 || len(writes) > 13 {
		return false
	}
	elevated := false
	var previous string
	for _, g := range writes {
		if !permittedLabAction(g.Action) || g.Action <= previous || !scopeOK(g.Targets) {
			return false
		}
		if elevatedLabAction(g.Action) {
			if role != LabAuthorizationAdmin {
				return false
			}
			elevated = true
		}
		for _, target := range g.Targets {
			if !slices.Contains(read, target) {
				return false
			}
		}
		previous = g.Action
	}
	if slices.ContainsFunc(writes, func(g MaintenanceScope) bool { return g.Action == "device.invite" }) && !canSponsor(Device{Role: role, Maintenance: writes}) {
		return false
	}
	return role != LabAuthorizationAdmin || elevated
}

func (a *Admin) SetLabMaintenance(ctx context.Context, explicit bool, deviceID string, scope []MaintenanceScope) error {
	return a.setLabRole(ctx, explicit, deviceID, LabMaintainer, localGrantMaintainer, "lab-maintenance-scope", scope)
}

// SetLabAuthorizationAdmin is a distinct local, freshly reauthenticated
// decision. An ordinary maintainer cannot stage new credentials or rewrite
// an approved chain, even if it can see the affected object.
func (a *Admin) SetLabAuthorizationAdmin(ctx context.Context, explicit bool, deviceID string, scope []MaintenanceScope) error {
	if len(scope) == 0 {
		return ErrInvalid
	}
	return a.setLabRole(ctx, explicit, deviceID, LabAuthorizationAdmin, localGrantAuthorizationAdmin, "lab-authorization-scope", scope)
}

func (a *Admin) setLabRole(ctx context.Context, explicit bool, deviceID, role, proof, action string, scope []MaintenanceScope) error {
	if !explicit || !digestPattern.MatchString(deviceID) {
		return ErrDenied
	}
	grants := cloneMaintenance(scope)
	for i := range grants {
		slices.Sort(grants[i].Targets)
	}
	slices.SortFunc(grants, func(x, y MaintenanceScope) int {
		if x.Action < y.Action {
			return -1
		}
		if x.Action > y.Action {
			return 1
		}
		return 0
	})
	s := a.lockConfirmed(ctx, proof, len(grants) > 0)
	if s == nil {
		return ErrDenied
	}
	defer s.mu.Unlock()
	return s.change(action, deviceID, func(next *stored, now time.Time) error {
		d, ok := next.Devices[deviceID]
		if !ok || d.Revoked || len(grants) > 0 && (!s.armed || next.Frozen) || ctx.Err() != nil || d.Generation == ^uint64(0) {
			return ErrDenied
		}
		nextRole := Viewer
		if len(grants) > 0 {
			nextRole = role
		}
		if !validDeviceRole(nextRole, d.Scope, grants) {
			return ErrInvalid
		}
		d.Role = nextRole
		d.Maintenance = grants
		d.Generation++
		next.Devices[deviceID] = d
		return nil
	})
}

func (p Permit) DeviceID() string { return p.id }

func (s *Store) maintainLocked(p Permit) (Device, bool) {
	now := s.now().UTC()
	if !s.active(now) || !now.Before(p.until) || p.instance != s.instance || p.identity != s.data.Identity || p.epoch != s.data.Epoch {
		return Device{}, false
	}
	d, ok := s.data.Devices[p.id]
	return d, ok && !d.Revoked && p.generation == d.Generation && p.issuer == d.Issuer && p.subject == d.Subject &&
		(d.Role == LabMaintainer || d.Role == LabAuthorizationAdmin) && validDeviceRole(d.Role, d.Scope, d.Maintenance)
}

func (s *Store) LabMaintenanceLease(p Permit) (uint64, time.Time, bool) {
	if s == nil {
		return 0, time.Time{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	d, ok := s.maintainLocked(p)
	if !ok {
		return 0, time.Time{}, false
	}
	return d.Generation, p.until, true
}

func (s *Store) AllowsLabMaintenance(p Permit, kind, target string) bool {
	if s == nil || !permittedLabAction(kind) || !idPattern.MatchString(target) {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	d, ok := s.maintainLocked(p)
	if !ok {
		return false
	}
	return slices.ContainsFunc(d.Maintenance, func(x MaintenanceScope) bool { return x.Action == kind && slices.Contains(x.Targets, target) })
}

func (s *Store) VerifyLabMaintenanceSignature(p Permit, message, signature []byte) bool {
	if s == nil || len(signature) < 8 || len(signature) > 80 || len(message) < 16 || len(message) > 4096 {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	d, ok := s.maintainLocked(p)
	if !ok {
		return false
	}
	pub, _, err := parseKey(d.PublicKey)
	if err != nil {
		return false
	}
	digest := sha256.Sum256(message)
	return ecdsa.VerifyASN1(pub, digest[:], signature)
}

const localGrantMaintainer = "grant-maintenance-lab"
const localGrantAuthorizationAdmin = "grant-authorization-admin-lab"
const localWithdrawMaintenance = "withdraw-maintenance-lab"

// WithdrawLabMaintenance retires the old authorization generation even from
// a frozen or disarmed registry. It never thaws or arms the system and
// cannot register a new device or revive a revoked one.
func (a *Admin) WithdrawLabMaintenance(ctx context.Context, id string) error {
	if !digestPattern.MatchString(id) || !a.confirmed(ctx, localWithdrawMaintenance) {
		return ErrDenied
	}
	s := a.store
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.change("lab-maintenance-withdrawn", id, func(next *stored, _ time.Time) error {
		d, ok := next.Devices[id]
		if !ok || d.Revoked || d.Generation == ^uint64(0) || ctx.Err() != nil ||
			(d.Role != LabMaintainer && d.Role != LabAuthorizationAdmin) {
			return ErrDenied
		}
		d.Role = Viewer
		d.Maintenance = nil
		d.Generation++
		next.Devices[id] = d
		return nil
	})
}
