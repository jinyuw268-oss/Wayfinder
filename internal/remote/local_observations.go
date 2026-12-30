package remote

import (
	"sync"
	"time"
)

// IsolatedReadObservations stores timestamps only. They describe local
// server events, not a client receipt, network path or external acceptance.
// A process restart deliberately forgets them.
type IsolatedReadObservations struct {
	mu                 sync.Mutex
	clockSane          func() bool
	verifiedAccess     time.Time
	innerHandshake     time.Time
	writtenScopedReply time.Time
}

func (s *Server) EnableIsolatedLocalReadObservations(explicit bool, samples *IsolatedReadObservations) error {
	if s == nil || !explicit || samples == nil || s.read == nil || s.readChecks != nil {
		return errAssertion
	}
	a, ok := s.Auth.(*Access)
	if !ok {
		return errAssertion
	}
	samples.mu.Lock()
	defer samples.mu.Unlock()
	if samples.clockSane != nil {
		return errAssertion
	}
	samples.clockSane = func() bool {
		_, sane := a.checkedNow()
		return sane
	}
	s.readChecks = samples
	return nil
}

func (o *IsolatedReadObservations) note(at time.Time, scoped bool) {
	if o == nil || at.IsZero() {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	slot := &o.verifiedAccess
	if scoped {
		slot = &o.writtenScopedReply
	}
	if slot.IsZero() || !at.Before(*slot) {
		*slot = at
	}
}

func (o *IsolatedReadObservations) noteHandshake(at time.Time) {
	if o == nil || at.IsZero() {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if at.After(o.innerHandshake) {
		o.innerHandshake = at
	}
}

// Layers reports independent milestones. Even a completed TLS handshake
// does not establish device authorization or a receipt on the phone.
func (o *IsolatedReadObservations) Layers() (access, handshake, scopedRead time.Time, sane bool) {
	if o == nil {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.clockSane == nil || !o.clockSane() {
		return
	}
	return o.verifiedAccess, o.innerHandshake, o.writtenScopedReply, true
}

// Last returns the exact scope-local observations and no request metadata.
func (o *IsolatedReadObservations) Last() (access, scopedRead time.Time) {
	access, _, scopedRead, _ = o.Layers()
	return
}
