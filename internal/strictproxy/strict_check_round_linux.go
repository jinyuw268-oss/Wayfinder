//go:build linux

package strictproxy

import (
	"context"
	"time"

	"wayfinder/internal/model"
	"wayfinder/internal/ports"
	"wayfinder/internal/strictprobe"
)

// RoundSource is the local trusted coordinator, not a client request. Pin
// checks a live operator grant, round, approved direction/target and ingress.
// It may return only channels owned by this exact namespace AND outbound.
// Absence of a qualified UDP channel must reject the entire acquisition.
// Snapshot identity under the manager lock first. Pin outside that lock;
// production checks local kernel ownership, then revalidates the same instance.
type RoundSource interface {
	Pin(context.Context, strictprobe.RoundKey, string) (strictprobe.FixedTarget, strictprobe.BoundProbe, bool)
}

// NewNetworkRounds does not register any ingress or activate a device. A nil
// authority, absent instance-specific channels or missing guard leaves it off.
func (c *CheckRuntime) NewNetworkRounds(source RoundSource) *strictprobe.RoundEngine {
	return strictprobe.NewRoundEngine(time.Now, 2*time.Minute, 128, func(ctx context.Context, k strictprobe.RoundKey) (strictprobe.FixedTarget, strictprobe.BoundProbe, bool) {
		var t strictprobe.FixedTarget
		var probe strictprobe.BoundProbe
		if source == nil || c == nil || !idPattern.MatchString(k.Device) {
			return t, nil, false
		}
		srv, err := ports.Use[service](ctx)
		m, ok := srv.(*manager)
		if err != nil || !ok || m == nil {
			return t, nil, false
		}
		var pinned *linuxInstance
		var business *pairBusinessRead
		err = c.withManagerState(ctx, m, k.Device, func(d model.StrictDevice, rev, gen uint64, v *observed) error {
			if v.pair != nil {
				if k.Instance != gen || k.Config != rev || currentNode(d, v) != k.Node || k.Direction != "primary" || k.Target != d.Failover.Target {
					return errCheckBinding
				}
				business = businessRead(v, d, k, m.now())
				if business == nil {
					return errCheckBinding
				}
				return nil
			}
			active, ok := v.session.(*linuxInstance)
			if !ok || active == nil || active.ns == "" || k.Instance != gen || k.Config != rev || string(d.Exit.Kind)+":"+d.Exit.ID != k.Node || v.view.State != model.StrictReady || !v.view.ResidentGuard || !m.now().Before(v.lease) {
				return errCheckBinding
			}
			pinned = active
			return nil
		})
		if err != nil {
			return strictprobe.FixedTarget{}, nil, false
		}
		if business != nil {
			owner, ok := source.(*linuxRoundAuthority)
			if !ok || owner == nil || !strictprobe.HasGuardedRound(ctx, k) || owner.p.Device != k.Device || owner.p.Target.ID != k.Target || owner.p.Node != "node:"+business.binding.Device.Failover.Primary.Node ||
				owner.p.Peers.DNS != business.binding.Targets.DNS || owner.p.Peers.EnableDNSUDP != business.binding.Targets.EnableDNSUDP {
				return t, nil, false
			}
			return business.target, business, true
		}
		pin := linuxRuntimePin{instance: pinned, valid: func(probeCtx context.Context) bool { return c.currentFixedPin(probeCtx, m, k, pinned) }}
		var allowed bool
		t, probe, allowed = source.Pin(context.WithValue(ctx, linuxRuntimePinKey{}, pin), k, pinned.ns)
		if !allowed || t.ID != k.Target || probe == nil || !pin.valid(ctx) {
			return strictprobe.FixedTarget{}, nil, false
		}
		return t, probe, true
	})
}
