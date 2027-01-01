package trustprep

import (
	"context"
	"time"
)

// SetLabSelfReplacement is a local, freshly reauthenticated, default-off
// authorization to replace this exact phone only. It does not mint a device,
// confer access beside the existing scope or re-enable a lost phone.
func (a *Admin) SetLabSelfReplacement(ctx context.Context, id string, allow bool) error {
	if !digestPattern.MatchString(id) {
		return ErrDenied
	}
	s := a.lockConfirmed(ctx, "replace-lab-self", allow)
	if s == nil {
		return ErrDenied
	}
	defer s.mu.Unlock()
	return s.change("replace-self-local-grant", id, func(d *stored, _ time.Time) error {
		v, ok := d.Devices[id]
		if !ok || allow && (d.Frozen || !s.armed) || v.Revoked || v.Generation == ^uint64(0) || ctx.Err() != nil {
			return ErrDenied
		}
		v.SelfReplace = allow
		v.Generation++
		d.Devices[id] = v
		return nil
	})
}

func (s *Store) AllowsLabSelfReplacement(p Permit) bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now().UTC()
	d, ok := s.data.Devices[p.id]
	return ok && s.active(now) && d.SelfReplace && samePermit(s, p, d, now)
}
