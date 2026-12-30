//go:build linux

package strictfield

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"net/netip"
	"os"
	"sync"
	"time"

	"wayfinder/internal/httpserver"
	"wayfinder/internal/strictchecks"
)

// Only a random rendezvous is passed to the gateway. The private exchange,
// ingress epoch pointer and authenticated principal never leave this process.
// Endpoint and intake queries do not receive an expected ingress or ticket.
type lookup struct {
	Owner  [32]byte
	Run    strictchecks.Run
	Target string
}

func ownerID(b strictchecks.Binding) [32]byte   { raw, _ := json.Marshal(b); return sha256.Sum256(raw) }
func index(q httpserver.FieldRoundQuery) lookup { return lookup{ownerID(q.Owner), q.Run, q.Target} }

type stamp struct {
	Query   lookup
	Ticket  [32]byte
	Ingress [16]byte
	Seen    time.Time
}
type entry struct {
	x      strictchecks.FieldExchange
	ticket [32]byte
	until  time.Time
}
type rendezvous struct {
	mu      sync.Mutex
	pending map[lookup]entry
}
type TerminalDNS func(context.Context, string, string, time.Time) (time.Time, bool)
type gateway struct {
	peer *Peer
	link *rendezvous
	dns  TerminalDNS
}
type endpoint struct {
	peer *Peer
	link *rendezvous
}
type intake struct {
	peer *Peer
	link *rendezvous
}

func LiveSources(peers map[string]*Peer, dir string, dns TerminalDNS) (httpserver.FieldGatewaySource, httpserver.FieldEndpointSource, *FileReceiver, error) {
	for _, role := range []string{"gateway", "endpoint", "intake"} {
		if p := peers[role]; p == nil || p.role != role {
			return nil, nil, nil, errObserver
		}
	}
	info, e := os.Lstat(dir)
	if e != nil || !privateFile(info, os.ModeDir) {
		return nil, nil, nil, errObserver
	}
	root, e := os.OpenRoot(dir)
	if e != nil {
		return nil, nil, nil, errObserver
	}
	held, e := root.Stat(".")
	if e != nil || !os.SameFile(info, held) {
		root.Close()
		return nil, nil, nil, errObserver
	}
	r := &rendezvous{pending: make(map[lookup]entry)}
	file, e := NewFileReceiver(root, "terminal.json", &intake{peers["intake"], r}, time.Now, func(q httpserver.FieldRoundQuery) {
		r.mu.Lock()
		delete(r.pending, index(q))
		r.mu.Unlock()
	})
	if e != nil {
		root.Close()
		return nil, nil, nil, errObserver
	}
	return &gateway{peers["gateway"], r, dns}, &endpoint{peers["endpoint"], r}, file, nil
}

func (g *gateway) FieldIngress(ctx context.Context, b strictchecks.Binding) (httpserver.FieldIngressSnapshot, bool) {
	var zero httpserver.FieldIngressSnapshot
	var v struct {
		Owner   [32]byte
		Ingress [16]byte
		Until   time.Time
	}
	id := ownerID(b)
	req := struct {
		Owner                   [32]byte
		Device, Node            string
		Config, Instance, Lease uint64
	}{id, b.Device, b.ActiveNode, b.Config, b.Instance, b.LeaseGeneration}
	if b.LeaseGeneration == 0 || g.peer.Call(ctx, "ingress", req, &v) != nil || v.Owner != id || v.Ingress == ([16]byte{}) || !time.Now().Before(v.Until) {
		return zero, false
	}
	return httpserver.FieldIngressSnapshot{Owner: b, Ingress: v.Ingress, Until: v.Until}, true
}

func (g *gateway) ArmFieldRound(ctx context.Context, x strictchecks.FieldExchange) bool {
	s := x.Scope
	deadline, e := time.Parse(time.RFC3339Nano, s.Run.Deadline)
	if e != nil || s.IngressEpoch == nil || s.Exchange == ([32]byte{}) || !time.Now().Before(deadline) {
		return false
	}
	key := lookup{ownerID(s.Owner), s.Run, x.Target}
	var ticket [32]byte
	rand.Read(ticket[:])
	req := stamp{key, ticket, s.Ingress, x.Issued}
	var ack stamp
	if g.peer.Call(ctx, "arm", req, &ack) != nil || reqNormalized(ack) != reqNormalized(req) || ctx.Err() != nil {
		return false
	}
	g.link.mu.Lock()
	defer g.link.mu.Unlock()
	now := time.Now()
	for id, v := range g.link.pending {
		if !now.Before(v.until) {
			delete(g.link.pending, id)
		}
	}
	if _, exists := g.link.pending[key]; exists || len(g.link.pending) >= 32 || !now.Before(deadline) {
		return false
	}
	g.link.pending[key] = entry{x, ticket, deadline}
	return true
}
func reqNormalized(s stamp) stamp { s.Seen = s.Seen.UTC(); return s }

func (r *rendezvous) current(q httpserver.FieldRoundQuery, s stamp) (strictchecks.ReceiptScope, bool) {
	var zero strictchecks.ReceiptScope
	if s.Query != index(q) || s.Seen.IsZero() {
		return zero, false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	v, ok := r.pending[s.Query]
	now := time.Now()
	if !ok || v.ticket != s.Ticket || s.Ingress != v.x.Scope.Ingress || v.x.Scope.Owner != q.Owner || v.x.Scope.Run != q.Run || v.x.Target != q.Target || !now.Before(v.until) || s.Seen.Before(v.x.Issued) || s.Seen.After(now) {
		return zero, false
	}
	return v.x.Scope, true
}
func (g *gateway) FieldGateway(ctx context.Context, q httpserver.FieldRoundQuery) (httpserver.FieldGatewayReceipt, bool) {
	var zero httpserver.FieldGatewayReceipt
	var v struct {
		Stamp                stamp
		Sampled              time.Time
		DoH, FirstHop, Cache strictchecks.PathFact
		IPv6                 strictchecks.IPv6Expectation
		IPv6Drop             strictchecks.PathFact
		Name                 string
	}
	if g.peer.Call(ctx, "path", index(q), &v) != nil || v.Sampled.Before(v.Stamp.Seen) || v.Sampled.After(time.Now()) || v.DoH > strictchecks.PathNo || v.FirstHop > strictchecks.PathNo || v.Cache > strictchecks.PathNo || v.IPv6 > strictchecks.IPv6PolicyApproved || v.IPv6Drop > strictchecks.PathNo {
		return zero, false
	}
	scope, ok := g.link.current(q, v.Stamp)
	if !ok {
		return zero, false
	}
	if g.dns == nil || v.Name == "" {
		return zero, false
	}
	seen, ok := g.dns(ctx, q.Owner.Device, v.Name, v.Stamp.Seen)
	if !ok || seen.Before(v.Stamp.Seen) || seen.After(time.Now()) {
		return zero, false
	}
	v.Sampled = seen.UTC()
	v.DoH, v.Cache = strictchecks.PathYes, strictchecks.PathNo
	path := strictchecks.PathWitness{Scope: scope, Sampled: v.Sampled, DoHViaExpected: v.DoH, FirstHopApproved: v.FirstHop, CacheInterference: v.Cache, IPv6Policy: v.IPv6, IPv6Drop: v.IPv6Drop}
	return httpserver.FieldGatewayReceipt{Target: v.Stamp.Query.Target, Scope: scope, Seen: v.Stamp.Seen, Path: path}, true
}
func (e *endpoint) FieldEndpoint(ctx context.Context, q httpserver.FieldRoundQuery) (httpserver.FieldEndpointReceipt, bool) {
	var zero httpserver.FieldEndpointReceipt
	var v struct {
		HTTPS, STUN, DNS    stamp
		HTTPSExit, STUNExit netip.Addr
		DomainLabel         string
	}
	if e.peer.Call(ctx, "endpoint", index(q), &v) != nil || !v.HTTPSExit.Is4() || !v.STUNExit.Is4() || v.HTTPSExit != v.STUNExit || !v.HTTPSExit.IsGlobalUnicast() || v.HTTPSExit.IsPrivate() || len(v.DomainLabel) < 16 || len(v.DomainLabel) > 63 {
		return zero, false
	}
	var scope strictchecks.ReceiptScope
	var last time.Time
	for _, s := range []stamp{v.HTTPS, v.STUN, v.DNS} {
		held, ok := e.link.current(q, s)
		if !ok || (scope.IngressEpoch != nil && scope != held) {
			return zero, false
		}
		scope = held
		if s.Seen.After(last) {
			last = s.Seen
		}
	}
	return httpserver.FieldEndpointReceipt{Target: q.Target, Scope: scope, Seen: last}, true
}
func (f *intake) FieldFileBinding(ctx context.Context, q httpserver.FieldRoundQuery) (FileBinding, bool) {
	var zero FileBinding
	var v struct {
		Stamp  stamp
		Digest [32]byte
	}
	if f.peer.Call(ctx, "binding", index(q), &v) != nil || v.Digest == ([32]byte{}) {
		return zero, false
	}
	scope, ok := f.link.current(q, v.Stamp)
	if !ok {
		return zero, false
	}
	return FileBinding{Target: q.Target, Scope: scope, Bound: v.Stamp.Seen, Digest: v.Digest}, true
}
