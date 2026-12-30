package strictchecks

import "strings"

// Only trusted gateway projections can add four counters and two fixed
// observations per policy ordinal. Terminal, manual and ordinary gateway
// evidence keep their existing independent limit.
const domainRowLimit = 4 + 2*maxDomainRules
const gatewayRowLimit = MaxObservations + domainRowLimit

func withinReportBudget(rows []Observation, p profile) bool {
	return withinReservedBudget(rows, p, 0)
}
func withinReservedBudget(rows []Observation, p profile, reserved int) bool {
	if p != profileGateway {
		return len(rows) <= MaxObservations
	}
	if len(rows) > gatewayRowLimit {
		return false
	}
	domain := 0
	for _, o := range rows {
		if domainTelemetry(o.ID) {
			domain++
		}
	}
	return domain <= domainRowLimit && len(rows)-domain+reserved <= MaxObservations
}

// remainingDomainCapacity preserves three pre-existing protected correlation
// facts even when only some are already present in the base observations.
func remainingDomainCapacity(base []Observation) int {
	var dnsPath, firstHop, cache bool
	for _, o := range base {
		switch o.ID {
		case "gateway.dns.doh_via_expected_path":
			dnsPath = true
		case "gateway.dns.first_hop_approved":
			firstHop = true
		case "gateway.dns.cache_interference":
			cache = true
		}
	}
	spare := MaxObservations - len(base)
	for _, present := range []bool{dnsPath, firstHop, cache} {
		if !present {
			spare--
		}
	}
	return max(0, spare)
}

// Domain-policy evidence has its own observable result. Preserve the existing
// network path verdict separately and do not treat a policy result as one.
func domainTelemetry(id string) bool {
	return strings.HasPrefix(id, "gateway.telemetry.")
}
