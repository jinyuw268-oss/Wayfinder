package strictprobe

import "net/netip"

// A comparison is only a statement about supplied values, never a report
// verdict or a grant. The caller must separately validate device, scope,
// timestamps and instance generation for both measurements in the same run.
type Comparison string

const (
	Missing              Comparison = "missing_transport"
	UnsupportedAddress   Comparison = "unsupported_address"
	Disagree             Comparison = "address_mismatch"
	AgreeWithoutExpected Comparison = "agree_without_approved_expected"
	MatchExpected        Comparison = "both_match_approved_expected"
)

// A conservative filter for ordinary candidate public egress observations.
// Not a statement that a given address is actually routed. Exclude the
// special-purpose IANA ranges even if a narrow anycast exception exists.
var nonEgress = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.31.196.0/24"), netip.MustParsePrefix("192.52.193.0/24"),
	netip.MustParsePrefix("192.88.99.0/24"), netip.MustParsePrefix("192.175.48.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"), netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"), netip.MustParsePrefix("240.0.0.0/4"),
}

func eligible(a netip.Addr) bool {
	if !a.Is4() || !a.IsGlobalUnicast() || a.IsPrivate() {
		return false
	}
	for _, p := range nonEgress {
		if p.Contains(a) {
			return false
		}
	}
	return true
}

// CompareExitIPv4 compares addresses, not translated source ports. The zero
// Addr means no observation or no owner-provided expected egress. Matching
// observations never establish the expected address automatically; a timeout
// cannot cover up a mismatch already visible on the other transport.
func CompareExitIPv4(expected, tcp, udp netip.Addr) Comparison {
	for _, v := range []netip.Addr{expected, tcp, udp} {
		if v.IsValid() && !eligible(v) {
			return UnsupportedAddress
		}
	}
	if expected.IsValid() && ((tcp.IsValid() && tcp != expected) || (udp.IsValid() && udp != expected)) {
		return Disagree
	}
	if tcp.IsValid() && udp.IsValid() && tcp != udp {
		return Disagree
	}
	if !tcp.IsValid() || !udp.IsValid() {
		return Missing
	}
	if !expected.IsValid() {
		return AgreeWithoutExpected
	}
	return MatchExpected
}
