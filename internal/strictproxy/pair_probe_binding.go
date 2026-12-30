package strictproxy

import (
	"context"
	"time"

	"wayfinder/internal/strictprobe"
)

// These actions must belong to the same trusted namespace owner as the
// pinned probe. Neither a UI report nor a terminal file can supply them.
type pairNamespaceActions interface {
	Revoke(context.Context) error
	Stop(context.Context)
	Prepare(context.Context, PairRoute) error
	Select(context.Context, PairRoute) error
	Flush(context.Context) error
	Grant(context.Context, time.Time) error
}

type pairOwnerPin struct {
	target strictprobe.FixedTarget
	probe  strictprobe.BoundProbe
	// check revalidates the same pin and obtains independent evidence for
	// DNS, TLS, firewall and the concrete namespace, not a report verdict.
	check func(context.Context, PairProbeKey) (pairOwnerWitness, error)
}

type pairOwnerWitness struct {
	key                      PairProbeKey
	sampled, expires         time.Time
	dns, https, firewall, id bool
}

// A pin and all of its actions are supplied by the same per-device owner.
// Selection of a fixed destination never uses identifiers from a UI request.
type pairProbeOwner interface {
	pairNamespaceActions
	pinPairProbe(context.Context, PairProbeKey) (pairOwnerPin, error)
}

type pairProbeScope struct {
	runtime *pairProbeRuntime
	key     PairProbeKey
	pin     pairOwnerPin
	started time.Time
	before  pairOwnerWitness
}

type pairProbeScopeKey struct{}

type pairProbeRuntime struct {
	pairNamespaceActions
	owner  pairProbeOwner
	rounds *strictprobe.RoundEngine
	now    func() time.Time
}

var _ PairRuntime = (*pairProbeRuntime)(nil)

// composePairProbeRuntime binds N to F for a qualified local owner. Stock
// installations do not have this capability and do not mount it. In
// particular, the ordinary CheckRuntime requires an existing ready lease
// and must never be repurposed as a blocked/standby preflight.
func composePairProbeRuntime(owner pairProbeOwner, now func() time.Time) (PairRuntime, error) {
	if owner == nil || now == nil {
		return nil, errPair
	}
	r := &pairProbeRuntime{pairNamespaceActions: owner, owner: owner, now: now}
	r.rounds = strictprobe.NewRoundEngine(now, pairTTL, 128, r.authorize)
	return r, nil
}

func (w pairOwnerWitness) valid(k PairProbeKey, since, n time.Time) bool {
	return w.key == k && !since.IsZero() && !n.IsZero() &&
		!w.sampled.IsZero() && !w.sampled.Before(since) && !n.Before(w.sampled) &&
		w.expires.After(n) && !w.expires.After(w.sampled.Add(pairTTL)) &&
		w.dns && w.https && w.firewall && w.id
}

// RoundEngine may authorize repeatedly, including before it rejects a replay.
// Only inspect this call's pin, local lifetime and clock here. Never ask the
// independent observer to perform TLS, DoH or firewall checks in Authorize.
func (r *pairProbeRuntime) authorize(ctx context.Context, key strictprobe.RoundKey) (strictprobe.FixedTarget, strictprobe.BoundProbe, bool) {
	s, ok := ctx.Value(pairProbeScopeKey{}).(*pairProbeScope)
	if !ok || s == nil || s.runtime != r || key != pairRoundKey(s.key) ||
		s.pin.target.ID != key.Target || ctx.Err() != nil {
		return strictprobe.FixedTarget{}, nil, false
	}
	if p, ok := s.pin.probe.(guardedPairProbe); ok && !p.current(ctx) {
		return strictprobe.FixedTarget{}, nil, false
	}
	n := r.now()
	if n.Before(s.started) || !s.before.sampled.IsZero() && !s.before.valid(s.key, s.started, n) {
		return strictprobe.FixedTarget{}, nil, false
	}
	return s.pin.target, s, true
}

// A new scope belongs to one synchronous Measure. Acquire the first witness
// only inside its non-replayable slot, before any transport sample. The
// underlying bound probe still enforces its own approval and per-I/O guards.
func (s *pairProbeScope) Sample(ctx context.Context, k strictprobe.RoundKey, t strictprobe.FixedTarget) (strictprobe.Sample, error) {
	if k != pairRoundKey(s.key) || t != s.pin.target || ctx.Err() != nil || !s.before.sampled.IsZero() {
		return strictprobe.Sample{}, errPair
	}
	w, err := s.pin.check(ctx, s.key)
	if err != nil || ctx.Err() != nil || !w.valid(s.key, s.started, s.runtime.now()) {
		return strictprobe.Sample{}, errPair
	}
	s.before = w
	return s.pin.probe.Sample(ctx, k, t)
}

func (r *pairProbeRuntime) Observe(ctx context.Context, k PairProbeKey) (PairEvidence, error) {
	var empty PairEvidence
	if r == nil || ctx == nil || ctx.Err() != nil || k.Config == 0 || k.Instance == 0 ||
		!validLabel(k.Device) || !validLabel(k.Round) || !validLabel(k.Node) || !validLabel(k.Target) ||
		(k.Direction != "preflight" && k.Direction != "business" && k.Direction != "recovery") {
		return empty, errPair
	}
	start := r.now()
	pin, err := r.owner.pinPairProbe(ctx, k)
	if start.IsZero() || err != nil || ctx.Err() != nil || pin.probe == nil || pin.check == nil || pin.target.ID != k.Target ||
		strictprobe.CompareExitIPv4(pin.target.Expected, pin.target.Expected, pin.target.Expected) != strictprobe.MatchExpected {
		return empty, errPair
	}
	key := pairRoundKey(k)
	s := &pairProbeScope{runtime: r, key: k, pin: pin, started: start}
	o, err := r.rounds.Measure(context.WithValue(ctx, pairProbeScopeKey{}, s), key)
	if err != nil || ctx.Err() != nil || o.Key != key || !s.before.valid(k, start, o.Sampled) ||
		o.Comparison != strictprobe.MatchExpected || o.IPv6 == "unexpected_address" {
		return empty, errPair
	}
	// Compare the independently witnessed path and this same pinned DNS result.
	// Missing or ambiguous data is not agreement. A Fake-IP address is an
	// explicit contradiction, even when the other witness says DNS is okay.
	dns, valid := strictprobe.ParseDNSObservation(o.DNS)
	if !valid || dns.A != strictprobe.DNSAnswerObserved {
		return empty, errPair
	}
	// A second independent observation must postdate the actual sample.
	// Neither witness nor the sample can extend the lifetime of another.
	w, err := pin.check(ctx, k)
	n := r.now()
	if err != nil || ctx.Err() != nil || !s.before.valid(k, start, n) ||
		!w.valid(k, o.Sampled, n) || !n.Before(o.Expires) {
		return empty, errPair
	}
	until := o.Expires
	if s.before.expires.Before(until) {
		until = s.before.expires
	}
	if w.expires.Before(until) {
		until = w.expires
	}
	return PairEvidence{
		Key: k, Sampled: o.Sampled, Expires: until,
		Expected: o.Expected, TCP: o.TCP, UDP: o.UDP,
		DNSOK: w.dns, HTTPSOK: w.https, FirewallOK: w.firewall, IdentityOK: w.id,
	}, nil
}
