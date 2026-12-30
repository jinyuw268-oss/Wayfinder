package remote

import (
	"context"
	"sync"
	"time"

	"wayfinder/internal/remote/productdiagnosticgate"
)

const fixedDiagnosticRetention = 15 * time.Minute
const fixedDiagnosticLedgerCapacity = 4096

type fixedDiagnosticAttemptKey struct {
	router, principal, device, request string
	generation                         uint64
}
type fixedDiagnosticAttempt struct {
	// Binding is retained, not served to later connections. A request ID cannot
	// be reinterpreted for another target, actual node or configuration.
	node     string
	binding  productdiagnosticgate.ApprovedNode
	until    time.Time
	inFlight bool
}

// The trusted mount owns one volatile registry. No permit or result is saved.
// Retention is measured from first reservation, and an in-flight attempt is
// never evicted. A restart loses the registry and requires fresh admission.
type fixedDiagnosticLedger struct {
	mu   sync.Mutex
	now  func() time.Time
	last time.Time
	ttl  time.Duration
	max  int
	seen map[fixedDiagnosticAttemptKey]*fixedDiagnosticAttempt
}

func newFixedDiagnosticLedger() *fixedDiagnosticLedger {
	return &fixedDiagnosticLedger{now: time.Now, ttl: fixedDiagnosticRetention, max: fixedDiagnosticLedgerCapacity,
		seen: make(map[fixedDiagnosticAttemptKey]*fixedDiagnosticAttempt)}
}

// reserve atomically records an admitted request before measurement. The
// completion callback only marks it finished; no error or disconnect frees
// the key before expiry. Another connection gets no hint of any prior result.
func (d *fixedDiagnosticLedger) reserve(ctx context.Context, r productdiagnosticgate.Request, node string, approved productdiagnosticgate.ApprovedNode) (func(), bool) {
	if d == nil || ctx == nil || ctx.Err() != nil || approved.Scope != r.Scope || !ident.MatchString(node) ||
		!ident.MatchString(r.RequestID) {
		return nil, false
	}
	s := r.Scope
	k := fixedDiagnosticAttemptKey{s.Router, s.PrincipalDigest, s.DeviceDigest, r.RequestID, s.Generation}
	d.mu.Lock()
	defer d.mu.Unlock()
	now := d.now()
	if now.IsZero() || now.Before(d.last) || d.ttl <= 0 || d.max < 1 || ctx.Err() != nil {
		return nil, false
	}
	d.last = now
	for key, v := range d.seen {
		if !v.inFlight && !now.Before(v.until) {
			delete(d.seen, key)
		}
	}
	if _, ok := d.seen[k]; ok || len(d.seen) >= d.max {
		return nil, false
	}
	v := &fixedDiagnosticAttempt{node, approved, now.Add(d.ttl), true}
	d.seen[k] = v
	return func() {
		d.mu.Lock()
		defer d.mu.Unlock()
		if d.seen[k] == v {
			v.inFlight = false
		}
	}, true
}
