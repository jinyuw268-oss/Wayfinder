package strictproxy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"time"
	"wayfinder/internal/model"
	"wayfinder/internal/ports"
	"wayfinder/internal/strictchecks"
)

// PairOwnerBackend is an optional capability of the already trusted per-device
// backend. An ordinary strict instance (including checks from a UI) cannot satisfy
// it. OpenPair returns a CLOSED capability for a single namespace; it must not
// start/open business traffic, or consult/modify any other device's namespace.
type PairOwnerBackend interface {
	OpenPair(context.Context, model.StrictDevice, PairRoute, []ports.NodeDefinition) (PairRuntime, error)
}

func approvedInventory(plan PairSpec, nodes []ports.NodeDefinition) bool {
	for _, p := range []PairPath{plan.Primary, plan.Standby} {
		nmatch := 0
		for _, n := range nodes {
			if n.Node.ID != p.Node {
				continue
			}
			nmatch++
			h := sha256.Sum256(n.Outbound)
			if n.Endpoint || p.Server != n.Server || int(p.Port) != n.Port || p.Seal != hex.EncodeToString(h[:]) {
				return false
			}
			var raw struct {
				Type, Server, Detour string
				Port                 uint16 `json:"server_port"`
				TLS                  struct {
					Enabled, Insecure bool
					Reality           struct{ Enabled bool }
				}
			}
			if json.Unmarshal(n.Outbound, &raw) != nil || raw.Server != p.Server || raw.Port != p.Port || raw.Detour != "" || !raw.TLS.Enabled || raw.TLS.Insecure {
				return false
			}
			if p.Protocol == "vless-reality" && (raw.Type != "vless" || !raw.TLS.Reality.Enabled) || p.Protocol == "hysteria2" && raw.Type != "hysteria2" {
				return false
			}
		}
		if nmatch != 1 {
			return false
		}
	}
	return true
}
func (m *manager) stepPair(ctx context.Context, d model.StrictDevice, nodes []ports.NodeDefinition, v *observed, p *model.StrictDeviceStatus) {
	cfg := d.Failover
	route, err := routePair(d.ID, cfg, 0)
	if err != nil || d.Exit.Kind != model.RefNode || d.Exit.ID != cfg.Primary.Node || !approvedInventory(cfg, nodes) {
		if m.pairReview != nil {
			m.pairReview.retire(d.ID)
		}
		v.stop(ctx)
		pairUnavailable(p, "paired configuration, approved node instance or endpoint mismatch")
		return
	}
	if v.session != nil || v.productReceipt != "" || (v.pair != nil && v.pair.cfg != cfg) {
		v.stop(ctx)
	}
	factory, ok := m.backend.(PairOwnerBackend)
	if !ok {
		v.stop(ctx)
		pairUnavailable(p, "paired backend not installed; both paths blocked")
		return
	}
	// A manual return can also have stopped the old runtime between ticks.
	if v.pair != nil && v.pair.isRetired() {
		v.pair = nil
		v.lease = time.Time{}
	}
	if v.pair == nil {
		rt, e := factory.OpenPair(ctx, d, route, nodes)
		if e != nil || rt == nil {
			if rt != nil {
				rt.Stop(context.WithoutCancel(ctx))
			}
			pairUnavailable(p, "paired owner backend unavailable")
			return
		}
		v.pair, e = NewPairController(d.ID, cfg, rt, m.now)
		if e != nil {
			rt.Stop(context.WithoutCancel(ctx))
			pairUnavailable(p, "paired configuration rejected")
			return
		}
	}
	old := v.pair.Status()
	paintPairStatus(v, p, v.pair.Tick(ctx, true), m.now())
	if p.State != model.StrictReady {
		cause := strictchecks.ErrLeaseUnconfirmed
		if p.Failover.Reason == "health-denied" {
			cause = strictchecks.ErrLeaseRevoked
		}
		v.revokeFieldGrant(cause)
	} else if old.Blocked || v.fieldGeneration == 0 || old.Active != p.Failover.Active {
		m.recordFieldGrant(v)
	}
	// Publish this tick's blocked reason. Never retry a failed operation
	// in the same reconciliation or reuse a retired driver's probe pins.
	if v.pair.isRetired() {
		v.pair = nil
	}
}
func pairUnavailable(p *model.StrictDeviceStatus, reason string) {
	p.State = model.StrictBlocked
	p.Message = reason
	p.ExitIP = ""
	p.ExitName = ""
	p.LastCheck = nil
	p.Failover = &model.StrictPairStatus{Blocked: true, Reason: reason}
}
func paintPairStatus(v *observed, p *model.StrictDeviceStatus, s PairStatus, now time.Time) {
	p.State = model.StrictBlocked
	p.LastCheck = nil
	p.Message = s.Reason
	p.ExitName = s.Active
	p.ExitIP = ""
	v.lease = s.LeaseUntil
	p.Failover = &model.StrictPairStatus{Before: s.Before, After: s.After, Active: s.Active, Reason: s.Reason, Retest: s.Retest, Blocked: s.Blocked, BlockedMillis: s.BlockedFor.Milliseconds(), PriorConnectionsMayBreak: s.PriorConnectionsMayBreak}
	if v.view.Device.Failover != p.Device.Failover {
		v.pairEvents = nil
	}
	prev := v.view.Failover
	if prev == nil || len(v.pairEvents) == 0 || prev.Active != s.Active || prev.Reason != s.Reason || prev.Retest != s.Retest || prev.Blocked != s.Blocked {
		event := model.StrictPairEvent{At: now.UTC(), Before: s.Before, After: s.After, Reason: s.Reason, Retest: s.Retest, BlockedMillis: s.BlockedFor.Milliseconds(), Reconnect: s.PriorConnectionsMayBreak}
		v.pairEvents = append([]model.StrictPairEvent{event}, v.pairEvents[:min(15, len(v.pairEvents))]...)
	}
	p.Failover.Events = append([]model.StrictPairEvent(nil), v.pairEvents...)
	if !s.Blocked {
		p.State = model.StrictReady
		p.ExitIP = p.Device.Failover.Expected
		at := now.UTC()
		p.LastCheck = &at
	} else {
		v.lease = time.Time{}
	}
}
