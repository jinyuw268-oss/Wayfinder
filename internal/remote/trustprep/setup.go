package trustprep

import (
	"context"
	"time"
)

// UnusedAuthority is read-only. A retry after a failed provisioning may
// have reconciled the administrator generation, but cannot have issued any
// grant or performed a local administrative action.
func UnusedAuthority(dir string) bool {
	if _, err := privateDirectory(dir); err != nil {
		return false
	}
	d, err := loadState(dir)
	if err != nil || !d.Frozen || d.Resume || d.Epoch != 1 || len(d.Devices) != 0 || len(d.Invites) != 0 || d.Recovery != nil || d.Revision != uint64(len(d.Audit))+1 {
		return false
	}
	for _, e := range d.Audit {
		if e.Action != "local-auth-changed" {
			return false
		}
	}
	return true
}

// EnrollmentState is returned only to the authenticated local control path.
// An explicit freeze, even before the first device, requires explicit recovery.
type EnrollmentState struct {
	Epoch                  uint64
	Initial, Frozen, Armed bool
}

func (a *Admin) Enrollment(ctx context.Context) (EnrollmentState, error) {
	if !a.confirmed(ctx, "enrollment") {
		return EnrollmentState{}, ErrDenied
	}
	s := a.store
	s.mu.Lock()
	defer s.mu.Unlock()
	d := &s.data
	if !s.intact() || brokenClock(s.now()) || d.AuthGeneration == "" {
		return EnrollmentState{}, ErrUnsafe
	}
	return s.enrollmentState(), nil
}
func (s *Store) enrollmentState() EnrollmentState {
	d := &s.data
	fresh := d.Epoch == 1 && d.Frozen && d.Revision == uint64(len(d.Audit))+1 && len(d.Devices) == 0 && len(d.Audit) > 0
	for _, event := range d.Audit {
		if event.Action != "local-auth-changed" {
			fresh = false
			break
		}
	}
	return EnrollmentState{d.Epoch, fresh, d.Frozen, s.armed}
}

// Only a successful, locally authenticated setup confirmation opts in to
// resuming the service. Old permits and sessions never survive boot. Call
// only after recovery and binding both current administrator generations.
func (s *Store) ResumeEnrolledService() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.data.Resume {
		return nil
	}
	if !s.intact() || s.readAuth == nil || s.data.Frozen || brokenClock(s.now()) {
		return ErrDenied
	}
	for _, d := range s.data.Devices {
		if !d.Revoked {
			s.armed = true
			s.notify()
			break
		}
	}
	return nil
}

// A locator is never a positive identity proof. A revoked fingerprint can
// nevertheless be rejected immediately, including on a still-open channel.
func (s *Store) EnrollmentWatch(device string) (<-chan struct{}, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.signal, digestPattern.MatchString(device) && !s.closed && !s.poisoned && !s.data.Devices[device].Revoked
}

// EnrolledSelector checks the persisted per-phone approval for an exact
// target. A product request additionally requires a fresh device permit,
// current Access principal, proof of possession and a signed change plan.
func (s *Store) EnrolledSelector(id, target string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, ok := s.data.Devices[id]
	if !ok || !d.Enrolled || d.Revoked || d.Role == Viewer || !s.active(s.now().UTC()) {
		return false
	}
	for _, op := range d.Maintenance {
		if op.Action == "proxy.select" {
			for _, v := range op.Targets {
				if v == target {
					return true
				}
			}
		}
	}
	return false
}

// EnableEnrollment validates the exact state seen by the authenticated
// administrator under the same lock as the change. No stale request can
// undo a concurrent freeze, even if a second client has already thawed it.
func (a *Admin) EnableEnrollment(ctx context.Context, expected EnrollmentState, explicit bool, device string) (uint64, error) {
	s := a.lockConfirmed(ctx, "phone-enable", true)
	if s == nil {
		return 0, ErrDenied
	}
	defer s.mu.Unlock()
	if !s.intact() || s.data.AuthGeneration == "" || brokenClock(s.now()) || expected != s.enrollmentState() || !digestPattern.MatchString(device) || s.data.Devices[device].Revoked || ctx.Err() != nil {
		return 0, ErrDenied
	}
	if expected.Frozen {
		if (!expected.Initial && !explicit) || s.data.Epoch == ^uint64(0) {
			return 0, ErrDenied
		}
		if err := s.change("phone-enable", "", func(n *stored, _ time.Time) error {
			n.Epoch++
			n.Frozen = false
			if explicit {
				for _, d := range n.Devices {
					if !d.Revoked {
						n.Resume = true
						break
					}
				}
			}
			return nil
		}); err != nil {
			return 0, err
		}
	}
	if !s.armed {
		s.armed = true
		s.notify()
	}
	return s.data.Epoch, nil
}
