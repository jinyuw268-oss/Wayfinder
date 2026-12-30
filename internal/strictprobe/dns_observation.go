package strictprobe

import "strings"

// DNSAnswer is from the bounded gateway's own fixed DNS transport. It does
// not establish attribution, transport permissions, or resolver identity.
type DNSAnswer uint8

const (
	DNSUnverified DNSAnswer = iota
	DNSAnswerObserved
	DNSFakeIP
	DNSNoDirectAnswer
	DNSNameError
)

type DNSObservation struct {
	A    DNSAnswer
	AAAA DNSAnswer
}

// ParseDNSObservation decodes the fixed probe protocol, not a DNS reply or
// external report. Accept only exact, non-repeated keys and vocabulary;
// substring/prefix matches could hide conflicting or missing observations.
// The legacy leading "unverified" state has no positive meaning. DoH and
// the first-hop resolver have no trusted observation in this protocol.
func ParseDNSObservation(raw string) (DNSObservation, bool) {
	var out DNSObservation
	if raw == "" || raw == "unverified" {
		return out, true
	}
	if len(raw) > 160 {
		return out, false
	}
	seen := make(map[string]bool, 4)
	for _, part := range strings.Split(strings.TrimSuffix(raw, ";"), ";") {
		key, value, ok := strings.Cut(part, ":")
		if !ok || seen[key] {
			return DNSObservation{}, false
		}
		seen[key] = true
		switch key {
		case "A", "AAAA":
			observed, valid := parseDNSAnswer(value)
			if !valid || (key == "AAAA" && observed == DNSFakeIP) {
				return DNSObservation{}, false
			}
			if key == "A" {
				out.A = observed
			} else {
				out.AAAA = observed
			}
		case "DoH", "first_hop":
			if value != "unverified" {
				return DNSObservation{}, false
			}
		default:
			return DNSObservation{}, false
		}
	}
	return out, true
}

func parseDNSAnswer(raw string) (DNSAnswer, bool) {
	switch raw {
	case "answer_observed":
		return DNSAnswerObserved, true
	case "fake_ip_range":
		return DNSFakeIP, true
	case "no_direct_answer":
		return DNSNoDirectAnswer, true
	case "nxdomain":
		return DNSNameError, true
	case "unknown":
		return DNSUnverified, true
	default:
		return DNSUnverified, false
	}
}
