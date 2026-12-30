package strictproxy

import (
	"context"
	"time"
	"wayfinder/internal/model"
	"wayfinder/internal/ports"
	"wayfinder/internal/strictprobe"
)

// These interfaces can only be installed by trusted in-process wiring. An
// implementation is not supplied by an HTTP action, a terminal, settings, or
// a diagnostic report. Stock platforms do not implement the owner capability.
type PairLocalOwnerProvider interface {
	ApprovedTargets(context.Context, model.StrictDevice) (PairProbeTargets, error)
	OpenClosedPair(context.Context, model.StrictDevice, PairRoute, PairProbeTargets) (PairLocalOwner, error)
}

// PairLocalOwner owns one already closed runtime. SelectClosed atomically
// replaces business and DoH together. CleanupClosed proves all old business
// connections removed; errors/unknown evidence must not return success.
// GrantUntil must cut off in the kernel even if the panel crashes. Stop must
// destroy the namespace or leave it permanently blocked. All operations apply
// only to this owner, not a broad host interface.
type PairLocalOwner interface {
	Revoke(context.Context) error
	Stop(context.Context)
	PrepareClosed(context.Context, PairTopology) error
	SelectClosed(context.Context, PairTopology) error
	CleanupClosed(context.Context) error
	GrantUntil(context.Context, time.Time) error
	// RenewUntil atomically compares the exact present kernel cutoff and
	// the runtime clock at commit. A closed/expired/mismatched gate must
	// stay closed (or retain only the old cutoff), never reopen by renewal.
	RenewUntil(ctx context.Context, old, until time.Time) error
	PinPairProbe(context.Context, PairProbeKey, PairProbeTargets) (PairLocalProbePin, error)
}

// The independent witness must be obtained from this same pinned live instance
// and exact target checks, not reconstructed from the measured DNS or exit.
type PairLocalProbePin struct {
	Probe strictprobe.BoundProbe
	Check func(context.Context, PairProbeKey) (PairLocalWitness, error)
}
type PairLocalWitness struct {
	Key                            PairProbeKey
	Sampled, Expires               time.Time
	DNS, HTTPS, Firewall, Identity bool
}
type localPairBackend struct {
	backend
	provider PairLocalOwnerProvider
	now      func() time.Time
}

func withLocalPairOwner(base backend, p PairLocalOwnerProvider, now func() time.Time) backend {
	if p == nil || now == nil {
		return base
	}
	return &localPairBackend{base, p, now}
}
func (b *localPairBackend) OpenPair(ctx context.Context, d model.StrictDevice, route PairRoute, nodes []ports.NodeDefinition) (PairRuntime, error) {
	initial, e := routePair(d.ID, d.Failover, 0)
	if e != nil || initial != route || d.Paused || !d.UpstreamConfirmed || ctx.Err() != nil {
		return nil, errPair
	}
	fixed, e := b.provider.ApprovedTargets(ctx, d)
	if e != nil || ctx.Err() != nil {
		return nil, errPair
	}
	// Clone exactly the two approved definitions. Never retain unrelated nodes
	// or export their credentials beyond the private namespace backend.
	selected := make([]ports.NodeDefinition, 0, 2)
	for _, n := range nodes {
		if n.Node.ID == route.Nodes[0].Node || n.Node.ID == route.Nodes[1].Node {
			n.Outbound = append([]byte(nil), n.Outbound...)
			selected = append(selected, n)
		}
	}
	if _, e := CompilePairTopology(d, selected, route.Business, fixed); e != nil {
		return nil, errPair
	}
	var graphs compiledPairGraphs
	for i, leg := range route.Nodes {
		graphs.graphs[i], e = CompilePairTopology(d, selected, leg.Node, fixed)
		if e != nil {
			return nil, errPair
		}
	}
	drv, e := b.provider.OpenClosedPair(context.WithValue(ctx, compiledPairGraphsKey{}, graphs), d, route, fixed)
	if e != nil || drv == nil || ctx.Err() != nil {
		if drv != nil {
			stopLocalPair(ctx, drv)
		}
		return nil, errPair
	}
	a := &localPairOwner{dev: d, defs: selected, targets: fixed, driver: drv, provider: b.provider, now: b.now}
	rt, e := composePairProbeRuntime(a, b.now)
	if e != nil {
		stopLocalPair(ctx, drv)
		return nil, e
	}
	return rt, nil
}
func stopLocalPair(ctx context.Context, b PairLocalOwner) {
	c, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	b.Stop(c)
}

type localPairOwner struct {
	dev                       model.StrictDevice
	defs                      []ports.NodeDefinition
	targets                   PairProbeTargets
	driver                    PairLocalOwner
	provider                  PairLocalOwnerProvider
	now                       func() time.Time
	prepared, closed, flushed bool
	selected                  string
	leasedUntil               time.Time
}

func (a *localPairOwner) Stop(ctx context.Context) {
	a.prepared = false
	a.closed = false
	a.flushed = false
	a.selected = ""
	a.leasedUntil = time.Time{}
	a.driver.Stop(ctx)
}
func (a *localPairOwner) Revoke(ctx context.Context) error {
	a.closed = false
	a.flushed = false
	a.leasedUntil = time.Time{}
	e := a.driver.Revoke(ctx)
	a.closed = e == nil && ctx.Err() == nil
	return e
}
func (a *localPairOwner) topology(r PairRoute) (PairTopology, error) {
	for i := range 2 {
		exact, e := routePair(a.dev.ID, a.dev.Failover, i)
		if e == nil && r == exact {
			return CompilePairTopology(a.dev, a.defs, r.Business, a.targets)
		}
	}
	return PairTopology{}, errPair
}
func (a *localPairOwner) Prepare(ctx context.Context, r PairRoute) error {
	if !a.closed || ctx.Err() != nil {
		return errPair
	}
	compiled, e := a.topology(r)
	if e != nil {
		return e
	}
	a.prepared = false
	a.selected = ""
	e = a.driver.PrepareClosed(ctx, compiled)
	a.prepared = e == nil && ctx.Err() == nil
	return e
}
func (a *localPairOwner) Flush(ctx context.Context) error {
	if !a.closed || !a.prepared || ctx.Err() != nil {
		return errPair
	}
	e := a.driver.CleanupClosed(ctx)
	a.flushed = e == nil && ctx.Err() == nil
	return e
}
func (a *localPairOwner) Select(ctx context.Context, r PairRoute) error {
	if !a.closed || !a.prepared || !a.flushed || ctx.Err() != nil {
		return errPair
	}
	a.flushed = false
	compiled, e := a.topology(r)
	if e != nil {
		return e
	}
	a.selected = ""
	e = a.driver.SelectClosed(ctx, compiled)
	if e == nil && ctx.Err() == nil {
		a.selected = r.Business
	}
	return e
}
func (a *localPairOwner) Grant(ctx context.Context, until time.Time) error {
	if !a.closed || !a.leasedUntil.IsZero() || !a.prepared || a.selected == "" || ctx.Err() != nil || !a.approved(ctx) {
		return errPair
	}
	n := a.now()
	if !until.After(n) || until.After(n.Add(pairTTL)) || ctx.Err() != nil {
		return errPair
	}
	// This method exclusively opens a closed instance after the controller's
	// complete activation sequence. Never call it to update an active gate.
	a.closed = false
	if e := a.driver.GrantUntil(ctx, until); e != nil {
		return e
	}
	if ctx.Err() != nil || !a.now().Before(until) {
		return errPair
	}
	a.leasedUntil = until
	return nil
}
func (a *localPairOwner) Renew(ctx context.Context, old, until time.Time) error {
	if a.closed || !a.prepared || a.selected == "" || !old.Equal(a.leasedUntil) || ctx.Err() != nil || !a.approved(ctx) {
		return errPair
	}
	n := a.now()
	if !n.Before(old) || !until.After(n) || until.After(n.Add(pairTTL)) || ctx.Err() != nil {
		return errPair
	}
	if e := a.driver.RenewUntil(ctx, old, until); e != nil {
		return e
	}
	n = a.now()
	if ctx.Err() != nil || !n.Before(old) || !n.Before(until) {
		return errPair
	}
	a.leasedUntil = until
	return nil
}
func (a *localPairOwner) approved(ctx context.Context) bool {
	current, e := a.provider.ApprovedTargets(ctx, a.dev)
	return e == nil && ctx.Err() == nil && current == a.targets
}
func (a *localPairOwner) pinPairProbe(ctx context.Context, k PairProbeKey) (pairOwnerPin, error) {
	d := a.dev
	if !a.prepared || k.Device != d.ID || k.Config != d.Failover.Config || k.Target != a.targets.ID || ctx.Err() != nil {
		return pairOwnerPin{}, errPair
	}
	path := d.Failover.Primary
	if k.Node == d.Failover.Standby.Node {
		path = d.Failover.Standby
	}
	if k.Node != path.Node || k.Instance != path.Instance {
		return pairOwnerPin{}, errPair
	}
	switch k.Direction {
	case "preflight":
		if !a.closed {
			return pairOwnerPin{}, errPair
		}
	case "business":
		if k.Node != a.selected {
			return pairOwnerPin{}, errPair
		}
	case "recovery":
		if k.Node != d.Failover.Primary.Node || a.selected != d.Failover.Standby.Node {
			return pairOwnerPin{}, errPair
		}
	default:
		return pairOwnerPin{}, errPair
	}
	if !a.approved(ctx) {
		return pairOwnerPin{}, errPair
	}
	p, e := a.driver.PinPairProbe(ctx, k, a.targets)
	if e != nil || p.Probe == nil || p.Check == nil || ctx.Err() != nil {
		return pairOwnerPin{}, errPair
	}
	ip, _ := public4(d.Failover.Expected)
	return pairOwnerPin{target: strictprobe.FixedTarget{ID: a.targets.ID, Expected: ip}, probe: p.Probe, check: func(ctx context.Context, key PairProbeKey) (pairOwnerWitness, error) {
		if !a.approved(ctx) {
			return pairOwnerWitness{}, errPair
		}
		w, e := p.Check(ctx, key)
		return pairOwnerWitness{key: w.Key, sampled: w.Sampled, expires: w.Expires, dns: w.DNS, https: w.HTTPS, firewall: w.Firewall, id: w.Identity}, e
	}}, nil
}
