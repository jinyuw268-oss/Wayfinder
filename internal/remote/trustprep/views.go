package trustprep

import (
	"context"
	"slices"
	"strings"
	"time"
)

const maxDenied = 128

type Denial struct {
	At        time.Time
	Action    string
	DeviceRef string
	Reason    string
}

type DeviceView struct {
	Fingerprint           string
	Alias                 string
	Role                  string
	Scope                 []string
	State                 string
	Generation            uint64
	RegisteredAt          time.Time
	LatestVerifiedSession time.Time
}

// Denied is a bounded, local, in-memory diagnostic. Remote denial never
// triggers a disk write. Its contents cannot be used as permission records.
func (a *Admin) Denied(ctx context.Context) ([]Denial, error) {
	if !a.confirmed(ctx, "denials") {
		return nil, ErrDenied
	}
	s := a.store
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, ErrUnsafe
	}
	return slices.Clone(s.denials), nil
}

func (s *Store) recordDenied(op, id, reason string) {
	if s.closed {
		return
	}
	ref := ""
	if digestPattern.MatchString(id) {
		ref = id[:12]
	}
	if len(s.denials) >= maxDenied {
		s.denials = append(s.denials[:0], s.denials[1:]...)
	}
	s.denials = append(s.denials, Denial{s.now().UTC(), op, ref, reason})
}

// RecordWriteDenial covers authenticated requests refused before the write
// engine. Only the current permit supplies identity. No frame data is retained.
func (s *Store) RecordWriteDenial(p Permit) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now().UTC()
	if s.active(now) && samePermit(s, p, s.data.Devices[p.id], now) {
		s.recordDenied("request", p.id, "insufficient-scope")
	}
}

func (a *Admin) Devices(ctx context.Context) ([]DeviceView, error) {
	if !a.confirmed(ctx, "device-list") {
		return nil, ErrDenied
	}
	s := a.store
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.intact() {
		return nil, ErrUnsafe
	}
	out := make([]DeviceView, 0, len(s.data.Devices))
	for id, d := range s.data.Devices {
		state := "authorized"
		if d.Revoked {
			state = "revoked"
		} else if s.data.Frozen {
			state = "frozen"
		} else if !s.armed || brokenClock(s.now()) {
			state = "disarmed"
		}
		out = append(out, DeviceView{id, d.Alias, d.Role, slices.Clone(d.Scope), state, d.Generation, d.RegisteredAt, s.verifiedAt[id]})
	}
	slices.SortFunc(out, func(a, b DeviceView) int { return strings.Compare(a.Fingerprint, b.Fingerprint) })
	return out, nil
}
