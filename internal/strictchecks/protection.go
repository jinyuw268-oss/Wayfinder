package strictchecks

import (
	"context"
	"encoding/json"
	"time"

	"wayfinder/internal/ports"
	"wayfinder/internal/strictprobe"
)

type ProtectionSource interface {
	ReadProtection(context.Context, strictprobe.DomainRoundQuery) (ProtectionReadings, bool)
}
type ProtectionReadings struct {
	At                        time.Time
	Firewall, Boot, Confirmed *bool
	LeaseMillis               int64
	Mode, Protocol            string
	Port                      uint16
	DrillAt                   time.Time
	Fallback, Backup, Dual    *bool
	OutageMillis              *int64
}

func appendProtectionRows(ctx context.Context, q strictprobe.DomainRoundQuery, rows []Observation, clock func() time.Time) []Observation {
	source, e := ports.Use[ProtectionSource](ctx)
	if e != nil || source == nil {
		return rows
	}
	v, ok := source.ReadProtection(ctx, q)
	if !ok || v.At.Before(q.StartedAt) || v.At.After(clock()) || !v.At.Before(q.Deadline) {
		return rows
	}
	add := func(name string, src Source, value any) {
		id := "gateway.protection." + name
		rule, known := knownCheck(id)
		if !known || src != rule.source {
			return
		}
		o := Observation{ID: id, Source: src, Status: Unknown, ObservedAt: stamp(v.At), Reason: "uncorrelated"}
		if raw, e := json.Marshal(value); e == nil && string(raw) != "null" && validAtom(rule, raw, Field) {
			o.Observed = raw
			o.Status = Observed
			o.Reason = "value_read"
			if src == GatewayMeasured {
				o.Reason = "probe_observed"
			}
		}
		rows = append(rows, o)
	}
	add("firewall_active", Configuration, v.Firewall)
	add("boot_block", Configuration, v.Boot)
	add("router_manually_confirmed", Configuration, v.Confirmed)
	add("lease_remaining_ms", Configuration, v.LeaseMillis)
	add("mode", Configuration, v.Mode)
	if v.Port != 0 {
		add("active_port", Configuration, v.Port)
		add("active_protocol", Configuration, v.Protocol)
	}
	if !v.DrillAt.IsZero() && !v.DrillAt.After(v.At) && v.At.Sub(v.DrillAt) <= 24*time.Hour {
		add("drill_age_ms", Configuration, v.At.Sub(v.DrillAt).Milliseconds())
		add("router_fallback_blocked", GatewayMeasured, v.Fallback)
		add("outage_ms", GatewayMeasured, v.OutageMillis)
		if v.Mode != "single" {
			add("backup_verified", GatewayMeasured, v.Backup)
			add("dual_path_blocked", GatewayMeasured, v.Dual)
		}
	} else {
		add("router_fallback_blocked", GatewayMeasured, nil)
		add("outage_ms", GatewayMeasured, nil)
		if v.Mode != "single" {
			add("backup_verified", GatewayMeasured, nil)
			add("dual_path_blocked", GatewayMeasured, nil)
		}
	}
	return rows
}
