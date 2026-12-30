//go:build linux

package strictproxy

import (
	"context"
	"time"

	"wayfinder/internal/model"
	"wayfinder/internal/strictprobe"
)

func currentNode(d model.StrictDevice, v *observed) string {
	if v.pair != nil && v.view.Failover != nil {
		return "pair:" + v.view.Failover.Active
	}
	return string(d.Exit.Kind) + ":" + d.Exit.ID
}

// The caller holds the manager's read pin. Acquire no new lease, driver,
// inventory, standby, or kernel here. Keep no mutable driver past this call.
func businessDriver(v *observed, d model.StrictDevice, now time.Time) (*linuxPairDriver, *linuxInstance) {
	if v == nil || v.session != nil || v.pair == nil || v.pair.cfg != d.Failover || v.fieldGeneration == 0 || v.view.State != model.StrictReady || v.view.Failover == nil || v.view.Failover.Blocked || !v.view.ResidentGuard || !now.Before(v.lease) {
		return nil, nil
	}
	rt, ok := v.pair.rt.(*pairProbeRuntime)
	if !ok || rt == nil {
		return nil, nil
	}
	o, ok := rt.owner.(*localPairOwner)
	if !ok || o == nil || o.closed || !o.prepared || o.selected != v.view.Failover.Active || o.dev != d || !now.Before(o.leasedUntil) {
		return nil, nil
	}
	driver, ok := o.driver.(*linuxPairDriver)
	if !ok || driver == nil || driver.d != d || driver.retired || driver.closed || !driver.prepared || driver.selected < 0 || driver.selected > 1 || driver.approval == nil || driver.approval.life.Load() || !now.Before(driver.approval.expires) {
		return nil, nil
	}
	plane, ok := driver.plane.(*nativePairPlane)
	if !ok || plane == nil || plane.x == nil || plane.device == nil || plane.x.proc == nil || plane.x.proc.Process == nil || !plane.x.Alive() {
		return nil, nil
	}
	path := [2]PairPath{d.Failover.Primary, d.Failover.Standby}[driver.selected]
	if path.Node != o.selected || plane.x.ns != "wfpp-"+d.ID {
		return nil, nil
	}
	return driver, plane.x
}
func businessInstance(v *observed, d model.StrictDevice, now time.Time) *linuxInstance {
	_, x := businessDriver(v, d, now)
	return x
}

type pairBusinessRead struct {
	binding         PairProbeBinding
	authority       *fixedLocalPairAuthority
	target          strictprobe.FixedTarget
	wire            strictprobe.RoundKey
	leaseGeneration uint64
}

func businessRead(v *observed, d model.StrictDevice, k strictprobe.RoundKey, now time.Time) *pairBusinessRead {
	driver, x := businessDriver(v, d, now)
	if driver == nil {
		return nil
	}
	authority, ok := driver.p.authority.(*fixedLocalPairAuthority)
	ip, valid := public4(d.Failover.Expected)
	if !ok || !valid {
		return nil
	}
	path := [2]PairPath{d.Failover.Primary, d.Failover.Standby}[driver.selected]
	key := PairProbeKey{Device: d.ID, Node: path.Node, Round: k.Round, Config: d.Failover.Config, Instance: path.Instance, Direction: "business", Target: k.Target}
	b := PairProbeBinding{Device: d, Key: key, Targets: driver.t, Namespace: x.ns, KernelPID: x.proc.Process.Pid, Inbound: pairMixedInbound(driver.selected, "business")}
	if !b.validMixedBinding() {
		return nil
	}
	return &pairBusinessRead{binding: b, authority: authority, target: strictprobe.FixedTarget{ID: k.Target, Expected: ip}, wire: k, leaseGeneration: v.fieldGeneration}
}

// Domain policy is installed only on single exits. The round engine pins the
// selected business child and guard again before and after this read.
func (p *pairBusinessRead) ReadDomainEvidence(ctx context.Context, q strictprobe.DomainRoundQuery) (strictprobe.DomainRoundEvidence, error) {
	if p == nil || p.wire != q.Key || q.LeaseGeneration == 0 || p.leaseGeneration != q.LeaseGeneration ||
		!strictprobe.HasGuardedRound(ctx, q.Key) || !p.binding.validMixedBinding() || p.binding.Key.Direction != "business" ||
		q.Key.Device != p.binding.Device.ID || q.Key.Node != "pair:"+p.binding.Key.Node || q.Key.Target != p.binding.Key.Target ||
		q.Key.Round != p.binding.Key.Round {
		return strictprobe.DomainRoundEvidence{}, strictprobe.ErrRoundUnavailable
	}
	b := strictprobe.DomainEvidenceBinding{Key: q.Key, LeaseGeneration: q.LeaseGeneration, StartedAt: q.StartedAt, Deadline: q.Deadline}
	return strictprobe.DomainRoundEvidence{Configuration: &strictprobe.DomainConfiguration{Binding: b, Inapplicable: true}}, nil
}

func (p *pairBusinessRead) Sample(ctx context.Context, k strictprobe.RoundKey, t strictprobe.FixedTarget) (strictprobe.Sample, error) {
	var empty strictprobe.Sample
	if p == nil || p.wire != k || t != p.target || !strictprobe.HasGuardedRound(ctx, k) {
		return empty, errPair
	}
	b := p.binding
	start := time.Now()
	pin, e := p.authority.PinPair(ctx, b)
	if e != nil || pin.Check == nil {
		return empty, errPair
	}
	guard, ok := pin.Probe.(guardedPairProbe)
	if !ok || guard.target != t || guard.key != pairRoundKey(b.Key) {
		return empty, errPair
	}
	probe, ok := guard.probe.(*mixedProbe)
	if !ok || probe.binding != b {
		return empty, errPair
	}
	current := func(c context.Context) bool { return strictprobe.HasGuardedRound(c, k) && guard.current(c) }
	if !current(ctx) {
		return empty, errPair
	}
	s, e := probe.sample(ctx, k, t, current, true)
	if e != nil || !current(ctx) {
		return empty, errPair
	}
	w, e := pin.Check(ctx, b.Key)
	if e != nil || w.Sampled.Before(start) || !time.Now().Before(w.Expires) || !current(ctx) {
		return empty, errPair
	}
	return s, nil
}
