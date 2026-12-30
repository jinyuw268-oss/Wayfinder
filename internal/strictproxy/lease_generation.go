package strictproxy

import (
	"context"
	"time"
)

// A plain Lease only proves a new admission. The optional concrete Linux
// executor can instead acknowledge a still-live, same-cutoff replacement.
func refreshSingleLease(ctx context.Context, v *observed, until time.Time) (bool, error) {
	if source, ok := v.session.(interface {
		refreshSingle(context.Context, time.Time, time.Time) (bool, error)
	}); ok {
		return source.refreshSingle(ctx, v.lease, until)
	}
	return false, v.session.Lease(ctx, true)
}

// Called by one device worker after a successful *single-egress* Lease.
// The parent holds m.mu while workers run; siblings share only fieldMu here.
// Current lease backend replaces the rule even on refresh: it cannot prove
// unbroken admission. Conservatively rotate on every replacement, not only a
// sampled loss. A dashboard poll isn't an epoch source.
func (m *manager) recordFieldGrant(v *observed) {
	v.fieldGeneration = 0
	m.fieldMu.Lock()
	defer m.fieldMu.Unlock()
	if m.fieldSerial == ^uint64(0) {
		return
	}
	m.fieldSerial++
	v.fieldGeneration = m.fieldSerial
	v.revocation.current = false
}
