//go:build linux

package strictproxy

import (
	"context"
	"math"
	"sync"
	"time"

	"wayfinder/internal/strictchecks"

	"wayfinder/internal/model"
	"wayfinder/internal/ports"
	"wayfinder/internal/settings"
)

// CheckRuntime is one process-local report namespace. A zero value is ready
// for use; construct one per coordinator and retain it for its entire life.
// No private configuration, persistent identifiers, or settings/route
// modification commands are exposed through this type.
type CheckRuntime struct {
	mu     sync.Mutex
	owner  *manager
	serial uint64
	seen   map[string]checkSession
	// issued keeps recent bindings, indexed by serial, so a later refusal can
	// be explained. It admits nothing.
	issued [256]issuedBinding
}
type checkSession struct {
	owned  *linuxInstance
	pair   *PairController
	grant  uint64
	serial uint64
}
type issuedBinding struct {
	device string
	checkSession
}

// WithBinding samples the actual active strict runtime (which may still be
// blocked) rather than interpreting the old UI's ready label as an external
// measurement. It says nothing about connectivity or device correlation.
// The callback is only for the check coordinator's bounded in-memory state;
// it must not wait for network I/O or call back into the manager or settings.
func (c *CheckRuntime) WithBinding(ctx context.Context, id string, use func(string, string, uint64, uint64) error) error {
	if c == nil || ctx == nil || ctx.Err() != nil || use == nil || !idPattern.MatchString(id) {
		return errCheckBinding
	}
	srv, e := ports.Use[service](ctx)
	if e != nil {
		return errCheckBinding
	}
	m, ok := srv.(*manager)
	if !ok || m == nil {
		return errCheckBinding
	}
	return c.withManager(ctx, m, id, use)
}

func (c *CheckRuntime) withManager(ctx context.Context, m *manager, id string, use func(string, string, uint64, uint64) error) error {
	return c.withManagerState(ctx, m, id, func(d model.StrictDevice, rev, serial uint64, v *observed) error {
		// A withdrawn lease leaves nothing to review or read until a new grant.
		if v.revocation.current {
			return v.revocation.cause
		}
		return use(id, currentNode(d, v), rev, serial)
	})
}

// ExplainBinding reports why a serial issued by this runtime no longer admits
// a check on the device or, with serial zero, why the device currently admits
// none. It returns nil for changes unrelated to the lease.
func (c *CheckRuntime) ExplainBinding(ctx context.Context, id string, serial uint64) error {
	if c == nil || ctx == nil || ctx.Err() != nil || !idPattern.MatchString(id) {
		return nil
	}
	srv, e := ports.Use[service](ctx)
	m, ok := srv.(*manager)
	if e != nil || !ok || m == nil || !m.pinCheckRead(ctx) {
		return nil
	}
	defer m.unpinCheckRead()
	v := m.entries[id]
	if v == nil {
		return nil
	}
	if serial == 0 {
		if v.revocation.current {
			return v.revocation.cause
		}
		return nil
	}
	if !c.mu.TryLock() {
		return nil
	}
	defer c.mu.Unlock()
	b := c.issued[serial%uint64(len(c.issued))]
	if c.owner != m || b.serial != serial || b.device != id || b.grant == 0 {
		return nil
	}
	if b.grant <= v.revocation.through {
		return v.revocation.cause
	}
	// Do not ascribe a node change or failover to a non-continuous renewal.
	if b.pair == nil && v.pair == nil && v.session == b.owned && v.fieldGeneration > b.grant {
		return strictchecks.ErrLeaseReplaced
	}
	return nil
}

// WithSnapshot uses the current, pinned runtime; it never reuses exit address
// or health-check output and does not stimulate health or forwarding work.
func (c *CheckRuntime) WithSnapshot(ctx context.Context, id string, use func(strictchecks.PassiveGatewaySnapshot) error) error {
	if c == nil || ctx == nil || ctx.Err() != nil || use == nil || !idPattern.MatchString(id) {
		return errCheckBinding
	}
	srv, e := ports.Use[service](ctx)
	m, ok := srv.(*manager)
	if e != nil || !ok || m == nil {
		return errCheckBinding
	}
	if handled, err := m.blockedSnapshot(ctx, id, use); handled {
		return err
	}
	return c.withManagerState(ctx, m, id, func(_ model.StrictDevice, _, _ uint64, v *observed) error {
		now := m.now().UTC()
		if now.IsZero() {
			return errCheckBinding
		}
		admission := "not_recorded"
		if v.view.State == model.StrictReady && v.view.ResidentGuard && now.Before(v.lease) {
			admission = "lease_recorded"
		}
		return use(strictchecks.PassiveGatewaySnapshot{Version: 1, SampledAt: now.Format(time.RFC3339Nano), GuardRecorded: v.view.ResidentGuard, Admission: admission, Network: "not_tested"})
	})
}

// Concurrent reads must not invalidate each other's authority just because
// two metadata pins overlap. Queue only behind other short read pins; a busy
// manager, settings writer or canceled request still fails closed. No network
// operation or settings read has started while a caller waits for this slot.
func (m *manager) pinCheckRead(ctx context.Context) bool {
	if ctx == nil || ctx.Err() != nil {
		return false
	}
	if m.checkReads != nil {
		select {
		case m.checkReads <- struct{}{}:
		default:
			timer := time.NewTimer(100 * time.Millisecond)
			defer timer.Stop()
			select {
			case <-ctx.Done():
				return false
			case <-timer.C:
				return false
			case m.checkReads <- struct{}{}:
			}
		}
	}
	if ctx.Err() == nil && m.mu.TryLock() {
		return true
	}
	if m.checkReads != nil {
		<-m.checkReads
	}
	return false
}

func (m *manager) unpinCheckRead() {
	m.mu.Unlock()
	if m.checkReads != nil {
		<-m.checkReads
	}
}

func (c *CheckRuntime) withManagerState(ctx context.Context, m *manager, id string, use func(model.StrictDevice, uint64, uint64, *observed) error) error {
	if !m.pinCheckRead(ctx) {
		return errCheckBinding
	}
	defer m.unpinCheckRead()
	return settings.WithStrictCheckDevice(ctx, m.store, id, func(rev uint64, d model.StrictDevice) error {
		v := m.entries[id]
		if v == nil || d.Paused || d != v.view.Device || (d.Exit.Kind != model.RefNode && d.Exit.Kind != model.RefChain) || d.Exit.ID == "" || len(d.Exit.ID) > 150 {
			return errCheckBinding
		}
		active, _ := v.session.(*linuxInstance)
		// A single exit can acquire a new grant without replacing the child.
		// A continuous renewal keeps this generation even as the cutoff moves.
		grant := v.fieldGeneration
		if v.pair != nil {
			active = businessInstance(v, d, m.now())
		} else if d.Failover != (PairSpec{}) {
			return errCheckBinding
		}
		if active == nil || active.device != d || !active.Alive() {
			return errCheckBinding
		}
		if !c.mu.TryLock() {
			return errCheckBinding
		}
		defer c.mu.Unlock()
		if c.owner != m {
			c.owner = m
			c.seen = map[string]checkSession{}
			c.issued = [256]issuedBinding{}
		}
		// Only configured live entries are retained. Strong concrete instance
		// identity, not a process ID, editable tag, raw address, or active check,
		// catches rebuilt instances even if their settings and alias match.
		for key, prev := range c.seen {
			now := m.entries[key]
			if now == nil || now.pair != prev.pair || now.fieldGeneration != prev.grant || (prev.pair == nil && now.session != prev.owned) {
				delete(c.seen, key)
			}
		}
		prev := c.seen[id]
		if prev.owned != active || prev.pair != v.pair || prev.grant != grant {
			if len(c.seen) >= 16 || c.serial == math.MaxUint64 {
				return errCheckBinding
			}
			c.serial++
			prev = checkSession{owned: active, pair: v.pair, grant: grant, serial: c.serial}
			c.seen[id] = prev
			c.issued[c.serial%uint64(len(c.issued))] = issuedBinding{id, prev}
		}
		if ctx.Err() != nil || !active.Alive() {
			return errCheckBinding
		}
		err := use(d, rev, prev.serial, v)
		if err != nil {
			return err
		}
		if !active.Alive() || ctx.Err() != nil || (v.pair != nil && businessInstance(v, d, m.now()) != active) {
			return errCheckBinding
		}
		return nil
	})
}
