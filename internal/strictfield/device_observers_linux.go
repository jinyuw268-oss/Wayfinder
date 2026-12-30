//go:build linux

package strictfield

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/netip"
	"strings"
)

// A multi-device startup asks each pinned local observer which scope it
// serves. The scope contains no key, report or reusable admission proof.
type observerScope struct {
	Device, Target, Zone, IP, MAC, ClientSHA256 string
	Intake                                      netip.AddrPort
}

func withObserverScope(role string, c ObserverConfig, fn ObserverOperation) ObserverOperation {
	return func(ctx context.Context, op string, raw json.RawMessage) (any, error) {
		if op != "scope" {
			return fn(ctx, op, raw)
		}
		var q struct{ Device, Target string }
		if !onlyJSON(raw, &q) || q.Device != c.Device || q.Target != c.Target {
			return nil, errObserver
		}
		s := observerScope{Device: c.Device, Target: c.Target}
		switch role {
		case "gateway":
			s.IP, s.MAC, s.Zone = c.IP, c.MAC, c.Zone
		case "intake":
			s.IP, s.Intake, s.ClientSHA256 = c.IP, c.Intake, c.ClientSHA256
		case "endpoint":
		default:
			return nil, errObserver
		}
		return s, nil
	}
}

type observerIdentity struct {
	device, mac, client string
	gateway, source     netip.Addr
	intake              netip.AddrPort
}

// ObserverIdentities is local to a single startup. Reject reusing an observer
// process, a protected machine, an intake address or a Windows client identity.
type ObserverIdentities struct {
	pids map[int32]bool
	seen []observerIdentity
}

func (r *ObserverIdentities) Add(ctx context.Context, peers map[string]*Peer, device, target, zone string, field bool) error {
	if r.pids == nil {
		r.pids = make(map[int32]bool)
	}
	for role, p := range peers {
		if p == nil || p.role != role {
			return errObserver
		}
		p.mu.Lock()
		pid := p.pid
		p.mu.Unlock()
		if pid <= 1 || r.pids[pid] {
			return errObserver
		}
		r.pids[pid] = true
	}
	if !field {
		return nil
	}
	scope := make(map[string]observerScope)
	for _, role := range []string{"gateway", "endpoint", "intake"} {
		var s observerScope
		q := struct{ Device, Target string }{device, target}
		if peers[role].Call(ctx, "scope", q, &s) != nil || s.Device != device || s.Target != target {
			return errObserver
		}
		scope[role] = s
	}
	return r.reserve(device, zone, scope["gateway"], scope["intake"])
}

func (r *ObserverIdentities) reserve(device, zone string, g, i observerScope) error {
	mac, e := net.ParseMAC(g.MAC)
	gateway, e1 := netip.ParseAddr(g.IP)
	source, e2 := netip.ParseAddr(i.IP)
	digest, e3 := hex.DecodeString(i.ClientSHA256)
	if g.Zone != zone || e != nil || len(mac) != 6 || mac[0]&1 != 0 || mac.String() == "00:00:00:00:00:00" ||
		e1 != nil || !gateway.Is4() || !gateway.IsGlobalUnicast() || e2 != nil || !source.Is4() || !source.IsGlobalUnicast() ||
		e3 != nil || len(digest) != 32 || i.ClientSHA256 != strings.ToLower(i.ClientSHA256) ||
		!i.Intake.IsValid() || !i.Intake.Addr().Is4() || !i.Intake.Addr().IsGlobalUnicast() || i.Intake.Port() == 0 {
		return errObserver
	}
	id := observerIdentity{device, mac.String(), i.ClientSHA256, gateway, source, i.Intake}
	for _, prev := range r.seen {
		if prev.device == id.device || prev.mac == id.mac || prev.gateway == id.gateway ||
			prev.source == id.source || prev.intake == id.intake || prev.client == id.client {
			return errObserver
		}
	}
	r.seen = append(r.seen, id)
	return nil
}
