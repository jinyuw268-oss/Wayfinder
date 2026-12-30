package strictproxy

import (
	"context"
	"net/netip"
	"sync/atomic"
	"time"

	"wayfinder/internal/model"
	"wayfinder/internal/strictprobe"
)

// PairAuthorityApproval ties the exact approved device, dual-protocol inventory
// (including both seals and generations), expected exit and fixed destinations
// to a process-local lifetime. Replace a withdrawn approval with a freshly
// constructed object; a retired approval cannot be resumed.
type PairAuthorityApproval struct {
	device  model.StrictDevice
	targets PairProbeTargets
	expires time.Time
	life    *atomic.Bool
}

func NewPairAuthorityApproval(d model.StrictDevice, t PairProbeTargets, expires time.Time) (*PairAuthorityApproval, error) {
	if !validPairApproval(d, t) || expires.IsZero() {
		return nil, errPair
	}
	return &PairAuthorityApproval{device: d, targets: t, expires: expires, life: new(atomic.Bool)}, nil
}

func (a *PairAuthorityApproval) Retire() {
	if a != nil && a.life != nil {
		a.life.Store(true)
	}
}

// These sources are injected only at the trusted local composition boundary.
// They are not request data, report verdicts or decoded configuration types.
// The approval provider returns the current process object, not a copy.
type PairApprovalSource interface {
	CurrentPairApproval(context.Context, string) (*PairAuthorityApproval, error)
}

// PinPairMixedTransport must tie all I/O to the owned local mixed inbound for
// this binding. Its liveness callback is a local read, not a measurement. A
// namespace-default or single-exit raw socket is not a valid implementation.
type PairMixedTransportSource interface {
	PinPairMixedTransport(context.Context, PairProbeBinding) (PairMixedTransportPin, error)
}

type PairMixedTransportPin struct {
	Binding PairProbeBinding
	Probe   strictprobe.BoundProbe
	Live    func(context.Context, PairProbeBinding) bool
}

// The separately provisioned witness source observes the exact owned binding
// independently of Probe.Sample. DoHNode describes its witnessed DNS path;
// Exit is independently observed, rather than copied from the request/target.
type PairIndependentWitnessSource interface {
	ObserveOwnedPair(context.Context, PairProbeBinding) (PairBoundWitness, error)
}

type PairBoundWitness struct {
	Binding PairProbeBinding
	Exit    netip.Addr
	DoHNode string
	Witness PairLocalWitness
}

type fixedLocalPairAuthority struct {
	approval  PairApprovalSource
	transport PairMixedTransportSource
	witness   PairIndependentWitnessSource
	now       func() time.Time
}

// NewLocalPairAuthority wires only explicit sources; there is no implicit source,
// resolver, default route, or authority derived from ordinary measurement.
func NewLocalPairAuthority(a PairApprovalSource, t PairMixedTransportSource, w PairIndependentWitnessSource, now func() time.Time) (PairLinuxAuthority, error) {
	if a == nil || t == nil || w == nil || now == nil {
		return nil, errPair
	}
	return &fixedLocalPairAuthority{a, t, w, now}, nil
}

func (a *fixedLocalPairAuthority) currentApproval(ctx context.Context, d model.StrictDevice) (*PairAuthorityApproval, error) {
	if a == nil || ctx == nil || ctx.Err() != nil {
		return nil, errPair
	}
	r, e := a.approval.CurrentPairApproval(ctx, d.ID)
	n := a.now()
	if e != nil || ctx.Err() != nil || n.IsZero() || r == nil || r.life == nil || r.life.Load() || r.device != d || !n.Before(r.expires) {
		return nil, errPair
	}
	return r, nil
}

func (a *fixedLocalPairAuthority) ApprovedTargets(ctx context.Context, d model.StrictDevice) (PairProbeTargets, error) {
	r, e := a.currentApproval(ctx, d)
	if e != nil {
		return PairProbeTargets{}, e
	}
	return r.targets, nil
}

func pairRoundKey(k PairProbeKey) strictprobe.RoundKey {
	return strictprobe.RoundKey{
		Device: k.Device, Round: k.Round, Node: k.Node, Direction: k.Direction, Target: k.Target,
		Config: k.Config, Instance: k.Instance,
	}
}

type guardedPairProbe struct {
	probe   strictprobe.BoundProbe
	key     strictprobe.RoundKey
	target  strictprobe.FixedTarget
	current func(context.Context) bool
}

func (p guardedPairProbe) Sample(ctx context.Context, k strictprobe.RoundKey, t strictprobe.FixedTarget) (strictprobe.Sample, error) {
	if ctx == nil || ctx.Err() != nil || k != p.key || t != p.target || !p.current(ctx) {
		return strictprobe.Sample{}, errPair
	}
	s, e := p.probe.Sample(ctx, k, t)
	if e != nil {
		return strictprobe.Sample{}, e
	}
	if ctx.Err() != nil || !p.current(ctx) {
		return strictprobe.Sample{}, errPair
	}
	return s, nil
}

func (a *fixedLocalPairAuthority) PinPair(ctx context.Context, b PairProbeBinding) (PairLocalProbePin, error) {
	bad := PairLocalProbePin{}
	r, e := a.currentApproval(ctx, b.Device)
	if e != nil || r.targets != b.Targets || !b.validMixedBinding() {
		return bad, errPair
	}
	ip, ok := public4(b.Device.Failover.Expected)
	if !ok {
		return bad, errPair
	}
	p, e := a.transport.PinPairMixedTransport(ctx, b)
	if e != nil || p.Binding != b || p.Probe == nil || p.Live == nil {
		return bad, errPair
	}
	current := func(ctx context.Context) bool {
		actual, e := a.currentApproval(ctx, b.Device)
		if e != nil || actual != r || !p.Live(ctx, b) || ctx.Err() != nil {
			return false
		}
		// The separate transport source may have run while an approval changed.
		actual, e = a.currentApproval(ctx, b.Device)
		return e == nil && actual == r
	}
	if !current(ctx) {
		return bad, errPair
	}
	k := b.Key
	target := strictprobe.FixedTarget{ID: b.Targets.ID, Expected: ip}
	pin := PairLocalProbePin{Probe: guardedPairProbe{p.Probe, pairRoundKey(k), target, current}}
	pin.Check = func(ctx context.Context, key PairProbeKey) (PairLocalWitness, error) {
		empty := PairLocalWitness{}
		if key != k || !current(ctx) {
			return empty, errPair
		}
		w, err := a.witness.ObserveOwnedPair(ctx, b)
		f := w.Witness
		if err != nil || w.Binding != b || w.DoHNode != k.Node || w.Exit != ip || f.Key != k ||
			!f.DNS || !f.HTTPS || !f.Firewall || !f.Identity || !current(ctx) {
			return empty, errPair
		}
		n := a.now()
		if n.IsZero() || f.Sampled.IsZero() || f.Sampled.After(n) || !n.Before(f.Expires) || f.Expires.After(f.Sampled.Add(pairTTL)) {
			return empty, errPair
		}
		if r.expires.Before(f.Expires) {
			f.Expires = r.expires
		}
		if !n.Before(f.Expires) || r.life.Load() || ctx.Err() != nil {
			return empty, errPair
		}
		return f, nil
	}
	return pin, nil
}

var _ PairLinuxAuthority = (*fixedLocalPairAuthority)(nil)
