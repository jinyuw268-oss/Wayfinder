package remote

import "time"

const unsafeAccessClockStep = 2 * time.Second

// checkedNow fences this process when wall time visibly diverges from
// elapsed monotonic time. Small corrections cannot move the validation
// time backward. Once fenced, adjustment alone does not reactivate it.
func (a *Access) checkedNow() (time.Time, bool) {
	a.clockMu.Lock()
	defer a.clockMu.Unlock()
	now := a.now()
	if a.clockFenced {
		return time.Time{}, false
	}
	if year := now.UTC().Year(); year < 2024 || year > 2100 {
		a.clockFenced = true
		return time.Time{}, false
	}
	if a.clockBase.IsZero() {
		a.clockBase, a.clockLast = now, now
		return now, true
	}
	wall := now.UTC()
	drift := wall.Sub(a.clockBase.UTC()) - now.Sub(a.clockBase)
	if drift > unsafeAccessClockStep || drift < -unsafeAccessClockStep ||
		wall.Before(a.clockLast.UTC().Add(-unsafeAccessClockStep)) {
		a.clockFenced = true
		return time.Time{}, false
	}
	if wall.Before(a.clockLast.UTC()) {
		return a.clockLast, true
	}
	a.clockLast = now
	return now, true
}

func (s *Server) accessBefore(deadline time.Time) bool {
	if a, ok := s.Auth.(*Access); ok {
		at, sane := a.checkedNow()
		return sane && at.Before(deadline) && s.now().Before(deadline)
	}
	return s.now().Before(deadline)
}
