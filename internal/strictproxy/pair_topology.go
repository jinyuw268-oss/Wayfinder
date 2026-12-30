package strictproxy

import (
	"encoding/json"
	"fmt"
	"net/netip"
	"strings"
	"wayfinder/internal/model"
	"wayfinder/internal/ports"
)

// PairProbeTargets are resolved by trusted local inventory (not from a check report).
// The fixed HTTPS and STUN sockets are the only destinations accepted on probe inbounds.
type PairProbeTargets struct {
	ID               string
	HTTPS, STUN, DoH netip.AddrPort
	DoHServerName    string
	DNS              netip.AddrPort
	EnableDNSUDP     bool
}
type PairTopology struct {
	KernelJSON        []byte
	NamespaceFirewall string
}

func fixedSocket(v netip.AddrPort) bool {
	_, ok := public4(v.Addr().String())
	return v.IsValid() && ok && v.Port() != 0
}

func validPairTargets(d model.StrictDevice, t PairProbeTargets) bool {
	if t.DNS != (netip.AddrPort{}) || t.EnableDNSUDP {
		if !fixedSocket(t.DNS) || t.DNS.Port() != 53 || t.DNS == t.HTTPS || t.DNS == t.DoH || t.DNS == t.STUN {
			return false
		}
	}
	return t.ID == d.Failover.Target && fixedSocket(t.HTTPS) && fixedSocket(t.STUN) &&
		fixedSocket(t.DoH) && validLabel(t.DoHServerName) && strings.Contains(t.DoHServerName, ".")
}

func validPairApproval(d model.StrictDevice, t PairProbeTargets) bool {
	_, err := routePair(d.ID, d.Failover, 0)
	return err == nil && idPattern.MatchString(d.ID) && !d.Paused && d.UpstreamConfirmed &&
		d.Exit.Kind == model.RefNode && d.Exit.ID == d.Failover.Primary.Node && validPairTargets(d, t)
}

// CompilePairTopology is a pure compiler. It never resolves names, starts a binary,
// applies firewall rules or probes an address. Inbound probes are exclusively local to
// the per-device namespace, and unmatched probes terminate before the business rule.
func CompilePairTopology(d model.StrictDevice, nodes []ports.NodeDefinition, active string, t PairProbeTargets) (PairTopology, error) {
	var out PairTopology
	leg := 0
	if active == d.Failover.Standby.Node {
		leg = 1
	} else if active != d.Failover.Primary.Node {
		return out, errPair
	}
	plan, e := routePair(d.ID, d.Failover, leg)
	if e != nil || !approvedInventory(d.Failover, nodes) || !validPairTargets(d, t) || d.Exit.Kind != model.RefNode || d.Exit.ID != d.Failover.Primary.Node {
		return out, errPair
	}
	// No additional transport, dial, detour or fallback overrides in these independently
	// sealed definitions. Unknown options fail closed rather than being silently dropped.
	var obs []map[string]any
	for i, p := range plan.Nodes {
		var ob map[string]any
		for _, n := range nodes {
			if n.Node.ID == p.Node {
				if e := json.Unmarshal(n.Outbound, &ob); e != nil {
					return out, e
				}
				break
			}
		}
		for k := range ob {
			switch k {
			case "type", "tag", "server", "server_port", "tls":
			case "uuid", "flow", "packet_encoding":
				if i != 0 {
					return out, errPair
				}
			case "password", "up_mbps", "down_mbps":
				if i != 1 {
					return out, errPair
				}
			default:
				return out, errPair
			}
		}
		if e := checkTrust(ob, true, d.KeyCheck); e != nil {
			return out, e
		}
		ob["tag"] = fmt.Sprintf("pair-out-%d", i)
		obs = append(obs, ob)
	}
	const business = "device-in"
	selected := fmt.Sprintf("pair-out-%d", leg)
	ins := []map[string]any{{"type": "tproxy", "tag": business, "listen": "0.0.0.0", "listen_port": transparentPort}}
	rules := []map[string]any{}
	for i := 0; i < 3; i++ {
		in := fmt.Sprintf("pair-probe-%d", i)
		out := fmt.Sprintf("pair-out-%d", i)
		// The blocked business-route retest shares the selected business and DoH
		// outbound. Like the path-specific probes it can contact only fixed sockets.
		if i == 2 {
			in = "pair-business-check"
			out = selected
		}
		inbound := pairMixedInbound(i, "preflight")
		if i == 2 {
			inbound = pairMixedInbound(leg, "business")
		}
		ins = append(ins, map[string]any{"type": "mixed", "tag": in, "listen": inbound.Addr().String(), "listen_port": inbound.Port()})
		for _, socket := range []struct {
			proto string
			addr  netip.AddrPort
		}{{"tcp", t.HTTPS}, {"udp", t.STUN}, {"tcp", t.DoH}} {
			rules = append(rules, map[string]any{"inbound": []string{in}, "network": socket.proto, "ip_cidr": []string{netip.PrefixFrom(socket.addr.Addr(), 32).String()}, "port": []uint16{socket.addr.Port()}, "action": "route", "outbound": out})
		}
		if i == 2 && t.DNS.IsValid() {
			// The approved business check reaches the same DNS handler and
			// selected DoH path as the device. Never route raw DNS out.
			networks := []string{"tcp"}
			if t.EnableDNSUDP {
				networks = append(networks, "udp")
			}
			rules = append(rules, map[string]any{"inbound": []string{in}, "network": networks,
				"ip_cidr": []string{netip.PrefixFrom(t.DNS.Addr(), 32).String()}, "port": []uint16{53}, "action": "hijack-dns"})
		}
		rules = append(rules, map[string]any{"inbound": []string{in}, "action": "reject"})
	}
	rules = append(rules, map[string]any{"inbound": []string{business}, "port": []int{53}, "action": "hijack-dns"}, map[string]any{"inbound": []string{business}, "action": "route", "outbound": selected}, map[string]any{"action": "reject"})
	out.KernelJSON, e = json.Marshal(map[string]any{"log": map[string]bool{"disabled": true}, "inbounds": ins, "outbounds": obs, "route": map[string]any{"rules": rules, "final": selected}, "dns": map[string]any{"strategy": "ipv4_only", "final": "pair-doh", "servers": []any{map[string]any{"type": "https", "tag": "pair-doh", "server": t.DoH.Addr().String(), "server_port": t.DoH.Port(), "path": "/dns-query", "detour": selected, "tls": map[string]any{"enabled": true, "server_name": t.DoHServerName}}}}})
	if e != nil {
		return PairTopology{}, e
	}
	out.NamespaceFirewall, e = pairInstanceRules(d, plan)
	return out, e
}
