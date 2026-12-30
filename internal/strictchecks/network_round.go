package strictchecks

import (
	"context"
	"encoding/json"
	"net/netip"
	"time"

	"wayfinder/internal/strictprobe"
)

// MeasureNetwork is an explicit, local field worker entry.
// Direction and target are trusted selection identifiers,
// never connection strings. Complete re-pins the principal/instance/epoch.
// Measurements alone deliberately cannot set TerminalCorrelated or pass.
func (c *Coordinator) MeasureNetwork(ctx context.Context, device, id string, w *Worker, engine *strictprobe.RoundEngine, direction, target string) error {
	var key strictprobe.RoundKey
	var domainQuery strictprobe.DomainRoundQuery
	var scoped context.Context
	err := c.withRun(ctx, device, id, func(r *record, _ time.Time) error {
		if engine == nil || w == nil || w.record != r || r.state != Pending || r.run.Environment != Field || r.ctx.Err() != nil {
			return ErrDenied
		}
		key = strictprobe.RoundKey{Device: device, Round: id, Node: r.owner.ActiveNode, Config: r.owner.Config, Instance: r.owner.Instance, Direction: direction, Target: target}
		domainQuery = strictprobe.DomainRoundQuery{Key: key, LeaseGeneration: r.owner.LeaseGeneration, StartedAt: r.start, Deadline: r.deadline}
		scoped = r.ctx
		return nil
	})
	if err != nil {
		return err
	}
	measure, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(scoped, cancel)
	defer stop()
	if scoped.Err() != nil {
		return ErrDenied
	}
	o, err := engine.MeasureGuardedDomain(measure, domainQuery, func(checked context.Context, requested strictprobe.RoundKey) bool {
		if requested != key || checked.Err() != nil || scoped.Err() != nil {
			return false
		}
		return c.withRun(checked, device, id, func(r *record, now time.Time) error {
			if w.record != r || r.state != Pending || r.run.Environment != Field || r.ctx.Err() != nil || !now.Before(r.deadline) {
				return ErrDenied
			}
			return nil
		}) == nil
	})
	if err != nil {
		return err
	}
	if o.Key != key || !c.now().Before(o.Expires) || measure.Err() != nil || scoped.Err() != nil {
		return ErrDenied
	}
	at := stamp(o.Sampled)
	rows := make([]Observation, 0, 14)
	addEncoded := func(id string, src Source, raw json.RawMessage, present bool) {
		x := Observation{ID: id, Source: src, ObservedAt: at, Status: Unknown, Reason: "uncorrelated"}
		if present {
			x.Observed = raw
			x.Status = Observed
			x.Reason = "probe_observed"
			if src == Configuration {
				x.Reason = "value_read"
			}
		}
		rows = append(rows, x)
	}
	add := func(id string, src Source, v any) {
		var raw json.RawMessage
		if v != nil {
			raw, _ = json.Marshal(v)
		}
		addEncoded(id, src, raw, v != nil)
	}
	if o.Expected.IsValid() {
		add("gateway.egress.expected_ipv4", Configuration, o.Expected.String())
	}
	for _, x := range []struct {
		name string
		v    netip.Addr
	}{{"https", o.TCP}, {"udp", o.UDP}} {
		if x.v.IsValid() {
			add("gateway.egress."+x.name+"_ipv4", GatewayMeasured, x.v.String())
			if o.Expected.IsValid() && o.Expected != x.v {
				item := &rows[len(rows)-1]
				item.Status = Failed
				item.Reason = "mismatch"
				item.Expected, _ = json.Marshal(o.Expected.String())
			}
		} else {
			add("gateway.egress."+x.name+"_ipv4", GatewayMeasured, nil)
		}
	}
	dns, validDNS := strictprobe.ParseDNSObservation(o.DNS)
	if validDNS && dns.A == strictprobe.DNSAnswerObserved && o.TCPDNS == strictprobe.DNSProtocolPassed && o.DNSA.Is4() {
		const name = "gateway.dns.a_ipv4"
		value := o.DNSA.String()
		raw, _ := json.Marshal(value)
		if rule, ok := knownCheck(name); ok && rule.source == GatewayMeasured && validAtom(rule, raw, Field) {
			addEncoded(name, GatewayMeasured, raw, true)
		}
	}
	switch {
	case validDNS && dns.A == strictprobe.DNSFakeIP:
		add("gateway.dns.fakeip", GatewayMeasured, true)
	case validDNS && dns.A == strictprobe.DNSAnswerObserved:
		add("gateway.dns.fakeip", GatewayMeasured, false)
	default:
		add("gateway.dns.fakeip", GatewayMeasured, nil)
	}
	if validDNS && dns.AAAA == strictprobe.DNSAnswerObserved {
		add("gateway.dns.aaaa_observed", GatewayMeasured, true)
	}
	if o.TCPDNS == strictprobe.DNSProtocolUnset && validDNS && (dns.A == strictprobe.DNSFakeIP || dns.A == strictprobe.DNSAnswerObserved || dns.AAAA == strictprobe.DNSAnswerObserved) {
		// Existing trusted BoundProbe implementations predate protocol
		// evidence. Their legacy DNS text describes TCP only.
		add("gateway.dns.tcp53", GatewayMeasured, true)
	} else {
		rows = append(rows, dnsProtocolRow("gateway.dns.tcp53", at, o.TCPDNS))
	}
	rows = append(rows, dnsProtocolRow("gateway.dns.udp53", at, o.UDPDNS))
	// A DNS answer does not by itself prove DoH or the approved first hop.
	add("gateway.dns.doh_via_expected_path", GatewayMeasured, nil)
	add("gateway.dns.first_hop_approved", GatewayMeasured, nil)
	switch o.IPv6 {
	case "expected_address", "unexpected_address":
		add("gateway.egress.ipv6_reachable", GatewayMeasured, true)
		add("gateway.egress.ipv6_unexpected", GatewayMeasured, o.IPv6 == "unexpected_address")
		if o.IPv6 == "unexpected_address" {
			row := &rows[len(rows)-1]
			row.Status = Failed
			row.Reason = "mismatch"
			row.Expected = json.RawMessage("false")
		}
	case "no_route":
		add("gateway.egress.ipv6_no_route", GatewayMeasured, true)
	case "block_observed":
		add("gateway.egress.ipv6_block_observed", GatewayMeasured, true)
	case "not_tested":
		rows = append(rows, Observation{ID: "gateway.egress.ipv6_reachable", Source: GatewayMeasured, ObservedAt: at, Status: NotTested, Reason: "not_run"})
	default:
		add("gateway.egress.ipv6_reachable", GatewayMeasured, nil)
	}
	rows = appendProtectionRows(measure, domainQuery, rows, c.now)
	rows, domain := c.collectDomainRows(measure, domainQuery, w, engine, rows)
	return c.completeRound(ctx, device, id, w, rows, domain)
}

// Each protocol has its own measured fact. Missing, uncorrelated and
// timed-out observations carry no value and cannot confirm the other row.
func dnsProtocolRow(id, at string, evidence strictprobe.DNSProtocolEvidence) Observation {
	row := Observation{ID: id, Source: GatewayMeasured, ObservedAt: at, Status: Unknown, Reason: "uncorrelated"}
	switch evidence {
	case strictprobe.DNSProtocolPassed:
		row.Status, row.Reason, row.Observed = Passed, "check_confirmed", json.RawMessage("true")
	case strictprobe.DNSProtocolMismatch:
		row.Status, row.Reason, row.Observed, row.Expected = Failed, "mismatch", json.RawMessage("false"), json.RawMessage("true")
	case strictprobe.DNSProtocolTimeout:
		row.Status, row.Reason = Unverified, "timeout"
	case strictprobe.DNSProtocolUnsupported:
		row.Reason = "unsupported"
	case strictprobe.DNSProtocolDisabled:
		row.Status, row.Reason = NotTested, "not_run"
	case strictprobe.DNSProtocolUnauthorized:
		row.Reason = "access_denied"
	}
	return row
}
