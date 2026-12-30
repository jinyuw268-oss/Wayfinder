package clashapi

import "github.com/sagernet/sing-box/adapter"

const wayfinderProductProbeNonceHeader = "X-Wayfinder-Product-Probe-Nonce"

func wayfinderProductProbeNonce(values []string, proxy adapter.Outbound, concreteTag string) string {
	if proxy == nil || proxy.Tag() == "" || proxy.Tag() != concreteTag || len(values) != 1 || len(values[0]) != 32 {
		return ""
	}
	if _, group := proxy.(adapter.OutboundGroup); group {
		return ""
	}
	for _, c := range values[0] {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return ""
		}
	}
	return values[0]
}
