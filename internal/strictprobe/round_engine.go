package strictprobe

import (
	"context"
	"errors"
	"net/netip"
	"sync"
	"time"
)

// RoundKey is issued by the trusted coordinator, not reconstructed from a
// terminal upload. Config and Instance are the device runtime's pinned epochs.
type RoundKey struct {
	Device, Round, Node, Direction, Target string
	Config, Instance                       uint64
}
type FixedTarget struct {
	ID       string
	Expected netip.Addr
}
type Sample struct {
	TCP, UDP       netip.Addr
	DNSA           netip.Addr `json:"-"`
	DNS, IPv6      string
	TCPDNS, UDPDNS DNSProtocolEvidence
}
type Observation struct {
	Key                RoundKey
	Sampled, Expires   time.Time
	Expected, TCP, UDP netip.Addr
	DNSA               netip.Addr `json:"-"`
	DNS, IPv6, Reason  string
	TCPDNS, UDPDNS     DNSProtocolEvidence
	Comparison         Comparison
}

// A BoundProbe operates only inside the already acquired instance and fixed
// target; no process-default networking or mutation of lease/firewall state.
// Implementations must check pin lifetime on each I/O and honor cancellation.
type BoundProbe interface {
	Sample(context.Context, RoundKey, FixedTarget) (Sample, error)
}

// Authorize must compare every field of the supplied key against trusted
// session, live binding and server-selected destination. False for paused,
// expired or revoked sessions. It must not itself perform network I/O.
type Authorize func(context.Context, RoundKey) (FixedTarget, BoundProbe, bool)

var ErrRoundUnavailable = errors.New("no current permission or fixed instance transport")
var ErrRoundBusy = errors.New("round used or observation capacity reached")

type slotKey struct{ device, round string }
type slot struct {
	expiry time.Time
	active bool
}
type RoundEngine struct {
	mu        sync.Mutex
	clock     func() time.Time
	ttl       time.Duration
	capacity  int
	authorize Authorize
	slots     map[slotKey]slot
}

func NewRoundEngine(clock func() time.Time, ttl time.Duration, capacity int, a Authorize) *RoundEngine {
	if clock == nil || ttl <= 0 || ttl > 5*time.Minute || capacity < 1 || capacity > 256 || a == nil {
		return &RoundEngine{}
	}
	return &RoundEngine{clock: clock, ttl: ttl, capacity: capacity, authorize: a, slots: make(map[slotKey]slot)}
}
func (k RoundKey) valid() bool {
	for _, s := range []string{k.Device, k.Round, k.Node, k.Target, k.Direction} {
		if s == "" || len(s) > 192 {
			return false
		}
	}
	return k.Config != 0 && k.Instance != 0
}
func (e *RoundEngine) Measure(parent context.Context, k RoundKey) (Observation, error) {
	if parent == nil || parent.Err() != nil || e == nil || e.authorize == nil || !k.valid() {
		return Observation{}, ErrRoundUnavailable
	}
	ctx, cancel := context.WithTimeout(parent, min(e.ttl, 10*time.Second))
	defer cancel()
	if !roundPermitted(ctx, k) {
		return Observation{}, ErrRoundUnavailable
	}
	t, p, ok := e.authorize(ctx, k)
	if !ok || p == nil || t.ID != k.Target || ctx.Err() != nil {
		return Observation{}, ErrRoundUnavailable
	}
	now := e.clock()
	if now.IsZero() {
		return Observation{}, ErrRoundUnavailable
	}
	id := slotKey{k.Device, k.Round}
	deadline := now.Add(e.ttl)
	e.mu.Lock()
	for key, rec := range e.slots {
		if !rec.active && !now.Before(rec.expiry) {
			delete(e.slots, key)
		}
	}
	_, dupe := e.slots[id]
	if dupe || len(e.slots) >= e.capacity {
		e.mu.Unlock()
		return Observation{}, ErrRoundBusy
	}
	e.slots[id] = slot{deadline, true}
	e.mu.Unlock()
	defer func() { e.mu.Lock(); e.slots[id] = slot{deadline, false}; e.mu.Unlock() }()
	target, probe, ok := e.authorize(ctx, k)
	if !ok || probe == nil || target != t || !roundPermitted(ctx, k) {
		return Observation{}, ErrRoundUnavailable
	}
	result, err := probe.Sample(ctx, k, t)
	if err != nil {
		return Observation{}, err
	}
	// Sample only inside this guarded, non-replayable measurement slot. A
	// report read/revalidation has no transport or scheduling capability.
	if q, ok := ctx.Value(domainMeasurementKey{}).(DomainRoundQuery); ok && q.Key == k && HasGuardedRound(ctx, k) {
		if source, ok := probe.(domainSampler); ok {
			source.SampleDomainPolicy(ctx, q)
		}
	}
	target, probe, ok = e.authorize(ctx, k)
	end := e.clock()
	if !ok || probe == nil || target != t || !roundPermitted(ctx, k) || end.Before(now) || !end.Before(deadline) {
		return Observation{}, ErrRoundUnavailable
	}
	c := CompareExitIPv4(t.Expected, result.TCP, result.UDP)
	return Observation{Key: k, Sampled: end, Expires: deadline, Expected: t.Expected, TCP: result.TCP, UDP: result.UDP, DNS: result.DNS, DNSA: result.DNSA, TCPDNS: result.TCPDNS, UDPDNS: result.UDPDNS, IPv6: result.IPv6, Reason: string(c), Comparison: c}, nil
}
