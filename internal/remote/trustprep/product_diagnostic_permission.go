package trustprep

import (
	"context"
	"slices"
	"time"
)

// ProductDiagnosticOperation is the local authorization decision identifier.
// It is not an existing read, maintenance, or generic administrator action.
const ProductDiagnosticOperation = "product-diagnostic-scope"

type productDiagnosticScope struct {
	epoch, generation uint64
	targets           []string
}

// SetProductDiagnosticScope is for a trusted local Admin adapter only. It
// replaces one maintainer's exact diagnostic target IDs; an empty set revokes
// the capability. Scope is process-local, initially empty and not rehydrated.
// The persisted generation invalidates prior sessions when the local choice
// changes; the audit does not store targets. This does not start a measurement.
func (a *Admin) SetProductDiagnosticScope(ctx context.Context, explicit bool, deviceID string, targets []string) error {
	if ctx == nil || !explicit || !digestPattern.MatchString(deviceID) {
		return ErrDenied
	}
	if len(targets) > 16 {
		return ErrInvalid
	}
	checked := slices.Clone(targets)
	slices.Sort(checked)
	if len(checked) > 0 && !scopeOK(checked) {
		return ErrInvalid
	}
	s := a.lockConfirmed(ctx, ProductDiagnosticOperation, len(checked) > 0)
	if s == nil {
		return ErrDenied
	}
	defer s.mu.Unlock()
	var committed productDiagnosticScope
	err := s.change(ProductDiagnosticOperation, deviceID, func(next *stored, _ time.Time) error {
		d, ok := next.Devices[deviceID]
		if !ok || d.Revoked || d.Generation == ^uint64(0) || ctx.Err() != nil ||
			(len(checked) > 0 && (!s.armed || next.Frozen || !isProductDiagnosticRole(d.Role))) {
			return ErrDenied
		}
		d.Generation++
		next.Devices[deviceID] = d
		committed = productDiagnosticScope{epoch: next.Epoch, generation: d.Generation, targets: checked}
		return nil
	})
	if err != nil {
		return err
	}
	if s.productDiagnosticScopes == nil {
		s.productDiagnosticScopes = make(map[string]productDiagnosticScope)
	}
	for id, prior := range s.productDiagnosticScopes {
		d, exists := s.data.Devices[id]
		if !exists || d.Revoked || !isProductDiagnosticRole(d.Role) || prior.epoch != s.data.Epoch ||
			prior.generation != d.Generation {
			delete(s.productDiagnosticScopes, id)
		}
	}
	if len(checked) > 0 {
		s.productDiagnosticScopes[deviceID] = committed
	}
	return nil
}

func isProductDiagnosticRole(role string) bool {
	return role == LabMaintainer || role == LabAuthorizationAdmin
}

func (s *Store) productDiagnosticAllowedLocked(id, issuer, subject string, generation uint64, target string) bool {
	d, ok := s.data.Devices[id]
	if !ok || d.Revoked || d.Generation != generation || d.Issuer != issuer || d.Subject != subject ||
		!isProductDiagnosticRole(d.Role) {
		return false
	}
	g, exists := s.productDiagnosticScopes[id]
	return exists && g.epoch == s.data.Epoch && g.generation == generation && slices.Contains(g.targets, target)
}

// CheckProductDiagnosticPermission is an eligibility/read-only authorization
// check for a trusted adapter which has independently verified Access and
// fresh device proof. It never authenticates a caller, grants a Permit,
// records verified presence, authorizes another target or opens I/O.
func (s *Store) CheckProductDiagnosticPermission(ctx context.Context, deviceID string, p Principal, generation uint64, target string) error {
	if s == nil || ctx == nil || ctx.Err() != nil || generation == 0 ||
		!digestPattern.MatchString(deviceID) || !idPattern.MatchString(target) {
		return ErrDenied
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now().UTC()
	if !s.active(now) || !validPrincipal(p, now) ||
		!s.productDiagnosticAllowedLocked(deviceID, p.Issuer, p.Subject, generation, target) || ctx.Err() != nil {
		return ErrDenied
	}
	return nil
}

// AllowsProductDiagnostic is the preferred live check using an opaque Permit
// from this Store. Recheck at the adapter's last authorization boundary;
// its transport must additionally bind request, approved target and instance.
func (s *Store) AllowsProductDiagnostic(ctx context.Context, p Permit, target string) bool {
	if s == nil || ctx == nil || ctx.Err() != nil || !idPattern.MatchString(target) || p.generation == 0 {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now().UTC()
	return s.productDiagnosticSessionLocked(p, now) &&
		s.productDiagnosticAllowedLocked(p.id, p.issuer, p.subject, p.generation, target) && ctx.Err() == nil
}

func (s *Store) productDiagnosticSessionLocked(p Permit, now time.Time) bool {
	return s.active(now) && now.Before(p.until) && p.instance == s.instance &&
		p.identity == s.data.Identity && p.epoch == s.data.Epoch
}
