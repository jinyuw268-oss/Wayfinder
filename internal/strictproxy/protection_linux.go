package strictproxy

import (
	"context"
	"slices"
	"time"

	"wayfinder/internal/model"
	"wayfinder/internal/ports"
	"wayfinder/internal/settings"
	"wayfinder/internal/strictchecks"
	"wayfinder/internal/strictprobe"
)

// ProtectionDrillQuery identifies one device and its exact recorded policy.
type ProtectionDrillQuery = struct{ Device, Seal string }

// The rehearsal authority reads already recorded outcomes. It never receives
// a request to disrupt traffic, change policy or refresh an admission.
type drillReply struct {
	Device, Seal           string
	At                     time.Time
	Fallback, Backup, Dual *bool
	OutageMillis           *int64
}

// Read existing local rules only. The private guard file must match the
// device's current settings, and a failed nft read cannot confirm a drop.
func (m *manager) localRules(ctx context.Context, d model.StrictDevice) (firewall, boot *bool) {
	want := identityOf(d)
	if items, err := readGuard(m.path); err == nil {
		found := slices.ContainsFunc(items, func(i identity) bool {
			return i.sameDevice(want) && i.Config == want.Config && i.MaintenanceHold == ""
		})
		boot = &found
	}
	if m.backend.GuardPresent(ctx, []identity{want}) {
		active := true
		firewall = &active
	}
	return firewall, boot
}

// blockedSnapshot is independent of the active check gate. Pausing stops the
// child, so pin the local rule owner instead. Never wait on nft under a pin.
func (m *manager) blockedSnapshot(ctx context.Context, id string, use func(strictchecks.PassiveGatewaySnapshot) error) (bool, error) {
	type owner struct {
		device               model.StrictDevice
		entry                *observed
		revision, generation uint64
		state                model.StrictDeviceState
		guard                bool
	}
	var before owner
	var local strictchecks.LocalProtection
	capture := func(first bool) error {
		if !m.pinCheckRead(ctx) {
			return errCheckBinding
		}
		defer m.unpinCheckRead()
		v := m.entries[id]
		if v == nil {
			return errCheckBinding
		}
		now := m.now().UTC()
		state := v.view.State
		if state == model.StrictReady {
			if first && now.Before(v.lease) {
				return nil
			}
			// An expired ready record must still belong to the live child.
			child, _ := v.session.(*linuxInstance)
			if now.Before(v.lease) || child == nil || !child.Alive() || child.device != v.view.Device {
				return errCheckBinding
			}
			state = model.StrictBlocked
		}
		if now.IsZero() || state != model.StrictPaused && state != model.StrictBlocked {
			return errCheckBinding
		}
		return settings.WithStrictCheckDevice(ctx, m.store, id, func(rev uint64, d model.StrictDevice) error {
			if d != v.view.Device || d.Paused != (state == model.StrictPaused) {
				return errCheckBinding
			}
			if cfg, err := normalize(d.StrictDeviceInput); err != nil || cfg != d.StrictDeviceInput {
				return errCheckBinding
			}
			cur := owner{d, v, rev, v.fieldGeneration, state, v.view.ResidentGuard}
			if first {
				before = cur
				return nil
			}
			if cur != before {
				return errCheckBinding
			}
			return use(strictchecks.PassiveGatewaySnapshot{
				Version: 1, SampledAt: now.Format(time.RFC3339Nano), GuardRecorded: cur.guard,
				Admission: "not_recorded", Network: "not_tested", LocalProtection: &local,
			})
		})
	}
	if err := capture(true); err != nil {
		return true, err
	}
	if before.entry == nil {
		return false, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	local.State, local.Confirmed = string(before.state), before.device.UpstreamConfirmed
	local.Firewall, local.Boot = m.localRules(ctx, before.device)
	return true, capture(false)
}

func (m *manager) ReadProtection(ctx context.Context, q strictprobe.DomainRoundQuery) (strictchecks.ProtectionReadings, bool) {
	var v strictchecks.ProtectionReadings
	var d model.StrictDevice
	var x *linuxInstance
	var generation uint64
	k := q.Key
	capture := func(first bool) bool {
		if !m.pinCheckRead(ctx) {
			return false
		}
		defer m.unpinCheckRead()
		return settings.WithStrictCheckDevice(ctx, m.store, k.Device, func(rev uint64, live model.StrictDevice) error {
			s := m.entries[k.Device]
			now := m.now().UTC()
			if rev != k.Config || s == nil || live.Paused || live != s.view.Device || currentNode(live, s) != k.Node || s.view.State != model.StrictReady || !s.view.ResidentGuard || !now.Before(s.lease) || s.fieldGeneration == 0 || q.LeaseGeneration != 0 && s.fieldGeneration != q.LeaseGeneration {
				return errCheckBinding
			}
			active, _ := s.session.(*linuxInstance)
			v.Mode = "single"
			if s.pair != nil {
				active = businessInstance(s, live, now)
				path := live.Failover.Primary
				v.Mode, v.Protocol = "primary", "reality"
				if s.view.Failover != nil && s.view.Failover.Active == live.Failover.Standby.Node {
					path = live.Failover.Standby
					v.Mode, v.Protocol = "backup", "hysteria2"
				}
				v.Port = path.Port
			}
			if active == nil || !active.Alive() {
				return errCheckBinding
			}
			if first {
				d, x, generation = live, active, s.fieldGeneration
			} else if d != live || x != active || generation != s.fieldGeneration {
				return errCheckBinding
			}
			v.At = now
			v.LeaseMillis = s.lease.Sub(now).Milliseconds()
			v.Confirmed = &d.UpstreamConfirmed
			return nil
		}) == nil
	}
	if !capture(true) {
		return v, false
	}
	v.Firewall, v.Boot = m.localRules(ctx, d)
	if peer, e := ports.Use[ProtectionDrills](ctx); e == nil && peer != nil {
		ask := ProtectionDrillQuery{d.ID, identityOf(d).Config}
		var r drillReply
		if peer.Call(ctx, "latest", ask, &r) == nil && r.Device == ask.Device && r.Seal == ask.Seal && !r.At.IsZero() && !r.At.After(m.now()) && m.now().Sub(r.At) <= 24*time.Hour {
			v.DrillAt, v.Fallback, v.Backup, v.Dual, v.OutageMillis = r.At, r.Fallback, r.Backup, r.Dual, r.OutageMillis
		}
	}
	if !capture(false) {
		return strictchecks.ProtectionReadings{}, false
	}
	return v, true
}
