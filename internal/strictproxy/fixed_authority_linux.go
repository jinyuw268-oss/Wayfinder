//go:build linux

package strictproxy

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/netip"
	"strings"
	"sync"
	"time"
	"wayfinder/internal/model"
	"wayfinder/internal/strictprobe"
)

type linuxRoundAuthority struct {
	// Only the explicitly named primary owns this immutable dispatch table.
	// Pair and domain approval paths always check the primary profile directly.
	additional    map[string]*linuxRoundAuthority
	domainQueries *privateDomainQueries
	p             FixedLinuxProfile
	identity      func(*linuxInstance, fixedPurpose) (fixedSocketIdentity, bool)
	dial          func(*linuxInstance, context.Context, fixedPurpose, func() bool) (net.Conn, error)
	roundMu       sync.Mutex
	rounds        map[fixedRoundScope]*fixedRoundWitness
}
type linuxRuntimePin struct {
	instance *linuxInstance
	valid    func(context.Context) bool
}
type linuxRuntimePinKey struct{}
type fixedPurpose struct {
	purpose      strictprobe.Purpose
	tag, network string
	port         int
	peer         netip.AddrPort
}

// RoundEngine reauthorizes several times using the same guarded timeout
// context. The complete round key and its Done channel cannot be sourced from
// uploaded data. A fresh acquisition during the same round is not allowed to
// substitute another socket or lease generation, even for the same purpose.
type fixedRoundScope struct {
	key  strictprobe.RoundKey
	done <-chan struct{}
}
type fixedRoundWitness struct {
	instance            *linuxInstance
	generation          uint64
	until               time.Time
	udp                 fixedSocketIdentity
	dnsUDP              fixedSocketIdentity
	dnsSeen, dnsRetired bool
	retired             bool
}

func (a *linuxRoundAuthority) keepLease(ctx context.Context, k strictprobe.RoundKey, instance *linuxInstance, generation uint64, until time.Time) bool {
	if ctx == nil || ctx.Err() != nil || ctx.Done() == nil || generation == 0 || !until.After(time.Time{}) {
		return false
	}
	if _, ok := ctx.Deadline(); !ok {
		return false
	}
	scope := fixedRoundScope{k, ctx.Done()}
	// This check can be called inside the manager lock; do not wait on a
	// writer or perform procfs operations under either lock.
	if !a.roundMu.TryLock() {
		return false
	}
	defer a.roundMu.Unlock()
	if existing := a.rounds[scope]; existing != nil {
		if existing.instance != instance || existing.generation != generation || !existing.until.Equal(until) && !(instance != nil && generation != 0 && instance.atomicPlane != nil && !instance.atomicRetired && instance.atomicUntil.Equal(until) && until.After(existing.until)) {
			existing.retired = true
		}
		if !existing.retired {
			existing.until = until
		}
		return !existing.retired
	}
	// Cap memory even for canceled authorizations before the engine admits
	// a slot. Expired entries can be evicted before their callback is run.
	for key := range a.rounds {
		select {
		case <-key.done:
			delete(a.rounds, key)
		default:
		}
	}
	if len(a.rounds) >= 128 {
		return false
	}
	if a.rounds == nil {
		a.rounds = make(map[fixedRoundScope]*fixedRoundWitness)
	}
	entry := &fixedRoundWitness{instance: instance, generation: generation, until: until}
	a.rounds[scope] = entry
	context.AfterFunc(ctx, func() {
		a.roundMu.Lock()
		defer a.roundMu.Unlock()
		if a.rounds[scope] == entry {
			delete(a.rounds, scope)
		}
	})
	return ctx.Err() == nil
}

// Snapshot work happens before this call. Failed or changed proofs retire
// the old round instead of allowing a disappeared and restored listener.
func (a *linuxRoundAuthority) checkUDP(ctx context.Context, k strictprobe.RoundKey, x *linuxInstance, now fixedSocketIdentity, capture bool) bool {
	if ctx == nil || ctx.Err() != nil {
		return false
	}
	a.roundMu.Lock()
	defer a.roundMu.Unlock()
	rec := a.rounds[fixedRoundScope{k, ctx.Done()}]
	if rec == nil || rec.retired {
		return false
	}
	if rec.instance != x || !now.sameUDP(now) {
		rec.retired = true
		return false
	}
	if rec.udp.udp == "" && capture {
		rec.udp = now
	}
	if !rec.udp.sameUDP(now) {
		rec.retired = true
		return false
	}
	return ctx.Err() == nil
}

// An unavailable or changed optional DNS listener invalidates only DNS
// evidence, never the independent STUN witness or stable TCP checks.
func (a *linuxRoundAuthority) checkDNSUDP(ctx context.Context, k strictprobe.RoundKey, x *linuxInstance, now fixedSocketIdentity, capture bool) bool {
	if ctx == nil || ctx.Err() != nil {
		return false
	}
	a.roundMu.Lock()
	defer a.roundMu.Unlock()
	rec := a.rounds[fixedRoundScope{k, ctx.Done()}]
	if rec == nil || rec.retired || rec.instance != x || rec.dnsRetired {
		return false
	}
	if !rec.udp.sameUDP(now) || now.purpose == "" || now.purpose == now.udp {
		rec.dnsRetired = true
		return false
	}
	if !rec.dnsSeen && capture {
		rec.dnsSeen = true
		rec.dnsUDP = now
	}
	if !rec.dnsSeen || !rec.dnsUDP.sameUDP(now) || rec.dnsUDP.purpose != now.purpose {
		rec.dnsRetired = true
		return false
	}
	return ctx.Err() == nil
}

func (p FixedLinuxProfile) purpose(kind strictprobe.Purpose) (fixedPurpose, bool) {
	for _, f := range p.purposes() {
		if f.purpose == kind {
			return f, true
		}
	}
	return fixedPurpose{}, false
}

func (p FixedLinuxProfile) purposes() []fixedPurpose {
	a := []fixedPurpose{{strictprobe.HTTPS4, "wf-fixed-https4", "tcp", 15085, p.Peers.HTTPS4}, {strictprobe.DNSOverTCP, "wf-fixed-dns", "tcp", 15086, p.Peers.DNS}, {strictprobe.FixedSTUN, "wf-fixed-udp", "udp", 15087, p.Peers.STUN}}
	if p.Peers.HTTPS6.IsValid() {
		a = append(a, fixedPurpose{strictprobe.HTTPS6, "wf-fixed-https6", "tcp", 15088, p.Peers.HTTPS6})
	}
	if p.Peers.EnableDNSUDP {
		a = append(a, fixedPurpose{strictprobe.DNSOverUDP, "wf-fixed-dns-udp", "udp", 15089, p.Peers.DNS})
	}
	return a
}
func NewLinuxRoundAuthority(p FixedLinuxProfile, additional ...FixedDevice) (LocalRoundAuthority, error) {
	if len(additional) >= maxDevices {
		return nil, errCheckBinding
	}
	primary, err := newFixedAuthority(p)
	if err != nil {
		return nil, err
	}
	if len(additional) == 0 {
		return primary, nil
	}
	if !fixedNodeName(p.Node) {
		return nil, errCheckBinding
	}
	primary.additional = make(map[string]*linuxRoundAuthority, len(additional))
	for _, grant := range additional {
		if grant.Device == p.Device || primary.additional[grant.Device] != nil || !fixedNodeName(grant.Node) {
			return nil, errCheckBinding
		}
		other := p
		other.Device, other.Node = grant.Device, grant.Node
		other.Target.Expected, other.Profile.ExpectedIPv6 = grant.ExpectedIPv4, grant.ExpectedIPv6
		other.UseAtomicLease, other.Peers.EnableDNSUDP = grant.UseAtomicLease, grant.EnableDNSUDP
		if ip := grant.ExpectedIPv6; !ip.IsValid() {
			other.Peers.HTTPS6 = netip.AddrPort{}
		} else if !ip.Is6() || ip.Is4In6() || !ip.IsGlobalUnicast() || ip.Zone() != "" {
			return nil, errCheckBinding
		}
		child, e := newFixedAuthority(other)
		if e != nil {
			return nil, e
		}
		primary.additional[grant.Device] = child
	}
	return primary, nil
}

func fixedNodeName(s string) bool {
	kind, id, ok := strings.Cut(s, ":")
	return ok && (kind == "node" || kind == "chain") && len(id) > 0 && len(id) <= 150 &&
		strings.TrimSpace(id) == id && !strings.ContainsAny(id, "\r\n\t\x00")
}

func (a *linuxRoundAuthority) deviceProfile(device string) *linuxRoundAuthority {
	if a != nil && a.p.Device != device {
		a = a.additional[device]
	}
	if a == nil || a.p.Device != device {
		return nil
	}
	return a
}

func (a *linuxRoundAuthority) forDevice(device, node string) *linuxRoundAuthority {
	a = a.deviceProfile(device)
	if a == nil || a.p.Node != node {
		return nil
	}
	return a
}

func newFixedAuthority(p FixedLinuxProfile) (*linuxRoundAuthority, error) {
	if !idPattern.MatchString(p.Device) || p.Node == "" || p.Target.ID == "" || p.Target.ID != p.Profile.ID || p.Profile.STUNPeer != p.Peers.STUN || p.Profile.Roots == nil || p.Profile.ExpectedIPv6.IsValid() != p.Peers.HTTPS6.IsValid() || (p.Target.Expected != (netip.Addr{}) && strictprobe.CompareExitIPv4(p.Target.Expected, p.Target.Expected, p.Target.Expected) != strictprobe.MatchExpected) {
		return nil, errCheckBinding
	}
	dummy := &linuxFixedOwner{}
	ch, e := strictprobe.NewPinnedSockets(dummy, p.Peers)
	if e != nil {
		return nil, e
	}
	if _, e = strictprobe.NewFixedChannels(ch, p.Profile); e != nil {
		return nil, e
	}
	p.Profile.Roots = p.Profile.Roots.Clone()
	return &linuxRoundAuthority{p: p, identity: (*linuxInstance).fixedSocketIdentity, dial: (*linuxInstance).fixedDial}, nil
}
func (a *linuxRoundAuthority) ApprovedCheckTarget() (string, bool) {
	if a == nil {
		return "", false
	}
	return a.p.Target.ID, true
}
func (a *linuxRoundAuthority) Pin(ctx context.Context, k strictprobe.RoundKey, ns string) (strictprobe.FixedTarget, strictprobe.BoundProbe, bool) {
	a = a.forDevice(k.Device, k.Node)
	if a == nil {
		return strictprobe.FixedTarget{}, nil, false
	}
	return NewFixedRoundSource(a, a.p.Target.ID).Pin(ctx, k, ns)
}
func (a *linuxRoundAuthority) Acquire(ctx context.Context, k strictprobe.RoundKey, ns string) (FixedRoundBinding, bool) {
	pin, ok := ctx.Value(linuxRuntimePinKey{}).(linuxRuntimePin)
	if !ok || pin.instance == nil || pin.instance.fixed != a || pin.valid == nil || ns != pin.instance.ns || ns != "wfsp-"+a.p.Device || k.Device != a.p.Device || k.Node != a.p.Node || k.Direction != "primary" || k.Target != a.p.Target.ID || !strictprobe.HasGuardedRound(ctx, k) {
		return FixedRoundBinding{}, false
	}
	if !pin.valid(ctx) {
		return FixedRoundBinding{}, false
	}
	owner := &linuxFixedOwner{a: a, key: k, pin: pin}
	f, ok := a.p.purpose(strictprobe.FixedSTUN)
	if !ok {
		return FixedRoundBinding{}, false
	}
	if a.identity == nil {
		return FixedRoundBinding{}, false
	}
	id, valid := a.identity(pin.instance, f)
	if !valid {
		id = fixedSocketIdentity{}
	}
	if !a.checkUDP(ctx, k, pin.instance, id, true) {
		return FixedRoundBinding{}, false
	}
	owner.udp = id
	if dns, enabled := a.p.purpose(strictprobe.DNSOverUDP); enabled {
		dnsID, valid := a.identity(pin.instance, dns)
		if !valid {
			dnsID = fixedSocketIdentity{}
		}
		if a.checkDNSUDP(ctx, k, pin.instance, dnsID, true) {
			owner.dnsUDP = dnsID
		}
	}
	if !owner.Ready(ctx, k) {
		return FixedRoundBinding{}, false
	}
	return FixedRoundBinding{Key: k, Namespace: ns, Target: a.p.Target, Peers: a.p.Peers, Profile: a.p.Profile, Owner: owner}, true
}

// Accept only the graph emitted by buildConfig: no selectors, fallbacks, or
// outbounds that cannot carry datagrams. Bind every purpose to the literal
// address in this local profile and the immutable final hop, not route.final.
func (a *linuxRoundAuthority) compile(raw []byte) ([]byte, error) {
	var doc map[string]any
	if json.Unmarshal(raw, &doc) != nil {
		return nil, errCheckBinding
	}
	obs, ok := doc["outbounds"].([]any)
	if !ok || len(obs) == 0 {
		return nil, errCheckBinding
	}
	r, ok := doc["route"].(map[string]any)
	if !ok {
		return nil, errCheckBinding
	}
	final := fmt.Sprintf("wfs-hop-%d", len(obs))
	if r["final"] != final {
		return nil, errCheckBinding
	}
	for i, v := range obs {
		ob, ok := v.(map[string]any)
		if !ok || ob["tag"] != fmt.Sprintf("wfs-hop-%d", i+1) || (i == 0 && ob["detour"] != nil) || (i > 0 && ob["detour"] != fmt.Sprintf("wfs-hop-%d", i)) {
			return nil, errCheckBinding
		}
		switch ob["type"] {
		case "vless", "vmess", "trojan", "shadowsocks", "hysteria", "hysteria2", "tuic":
		default:
			return nil, errCheckBinding
		}
		if n := ob["network"]; n != nil {
			return nil, errCheckBinding
		}
	}
	in, ok := doc["inbounds"].([]any)
	if !ok {
		return nil, errCheckBinding
	}
	rules, ok := r["rules"].([]any)
	if !ok {
		return nil, errCheckBinding
	}
	if f, enabled := a.p.purpose(strictprobe.DNSOverUDP); enabled {
		for _, existing := range in {
			inbound, ok := existing.(map[string]any)
			if !ok || inbound["tag"] == f.tag || inbound["listen_port"] == float64(f.port) {
				return nil, errCheckBinding
			}
		}
	}
	var pinned []any
	for _, f := range a.p.purposes() {
		in = append(in, map[string]any{"type": "direct", "tag": f.tag, "listen": "127.0.0.1", "listen_port": f.port, "network": f.network, "override_address": f.peer.Addr().String(), "override_port": f.peer.Port()})
		pinned = append(pinned, map[string]any{"inbound": []string{f.tag}, "action": "route", "outbound": final})
	}
	doc["inbounds"] = in
	r["rules"] = append(pinned, rules...)
	return json.Marshal(doc)
}

type linuxFixedOwner struct {
	a      *linuxRoundAuthority
	key    strictprobe.RoundKey
	pin    linuxRuntimePin
	udp    fixedSocketIdentity
	dnsUDP fixedSocketIdentity
}

func (o *linuxFixedOwner) Ready(ctx context.Context, k strictprobe.RoundKey) bool {
	return o != nil && o.a != nil && ctx != nil && ctx.Err() == nil && k == o.key &&
		o.pin.instance != nil && o.pin.instance.fixed == o.a && o.pin.instance.Alive() &&
		o.pin.valid != nil && o.pin.valid(ctx) && strictprobe.HasGuardedRound(ctx, k)
}

// A current pin alone does not show that the same UDP listener remains bound.
// This local procfs read is outside the manager and evidence locks.
func (o *linuxFixedOwner) FixedUDPCurrent(ctx context.Context, k strictprobe.RoundKey) bool {
	if !o.Ready(ctx, k) {
		return false
	}
	f, ok := o.a.p.purpose(strictprobe.FixedSTUN)
	if !ok {
		return false
	}
	if o.a.identity == nil {
		return false
	}
	now, ok := o.a.identity(o.pin.instance, f)
	if !ok {
		now = fixedSocketIdentity{}
	}
	return o.a.checkUDP(ctx, k, o.pin.instance, now, false) && o.udp.sameUDP(now) && o.Ready(ctx, k)
}

func (o *linuxFixedOwner) FixedDNSUDPCurrent(ctx context.Context, k strictprobe.RoundKey) bool {
	if !o.Ready(ctx, k) || o.a.identity == nil || !o.FixedUDPCurrent(ctx, k) {
		return false
	}
	f, enabled := o.a.p.purpose(strictprobe.DNSOverUDP)
	if !enabled {
		return false
	}
	now, ok := o.a.identity(o.pin.instance, f)
	if !ok {
		now = fixedSocketIdentity{}
	}
	return o.a.checkDNSUDP(ctx, k, o.pin.instance, now, false) && o.dnsUDP.sameUDP(now) &&
		o.dnsUDP.purpose == now.purpose && o.Ready(ctx, k)
}

func (o *linuxFixedOwner) purposeCurrent(ctx context.Context, k strictprobe.RoundKey, f fixedPurpose) bool {
	if f.purpose == strictprobe.DNSOverUDP {
		return o.FixedDNSUDPCurrent(ctx, k)
	}
	if f.purpose == strictprobe.FixedSTUN {
		return o.FixedUDPCurrent(ctx, k)
	}
	if !o.Ready(ctx, k) {
		return false
	}
	if o.a.identity == nil {
		return false
	}
	now, ok := o.a.identity(o.pin.instance, f)
	if !ok {
		// A missing TCP listener alone should not invalidate UDP. Check the
		// separate UDP listener to distinguish an unavailable optional path.
		_ = o.FixedUDPCurrent(ctx, k)
		return false
	}
	return o.a.checkUDP(ctx, k, o.pin.instance, now, false) && o.udp.sameUDP(now) &&
		now.purpose != "" && o.Ready(ctx, k)
}

// Local endpoint is a dedicated immutable destination override. Report the
// logical remote endpoint, not the transport hop 127.0.0.1. Never consume an
// endpoint from the report/round. No namespace operation is allowed under
// the manager's pin lock.
func (o *linuxFixedOwner) OpenFixed(ctx context.Context, k strictprobe.RoundKey, p strictprobe.Purpose) (net.Conn, error) {
	if !o.Ready(ctx, k) {
		return nil, errCheckBinding
	}
	x := o.pin.instance
	for _, f := range o.a.p.purposes() {
		if f.purpose != p {
			continue
		}
		if !o.purposeCurrent(ctx, k, f) {
			return nil, errCheckBinding
		}
		valid := func() bool { return o.Ready(ctx, k) }
		if f.network == "udp" {
			valid = func() bool { return o.purposeCurrent(ctx, k, f) }
		}
		c, e := o.a.dial(x, ctx, f, valid)
		if e != nil {
			if c != nil {
				_ = c.Close()
			}
			return nil, e
		}
		if c == nil {
			return nil, errCheckBinding
		}
		if !o.purposeCurrent(ctx, k, f) {
			_ = c.Close()
			return nil, errCheckBinding
		}
		var addr net.Addr = net.TCPAddrFromAddrPort(f.peer)
		if f.network == "udp" {
			addr = net.UDPAddrFromAddrPort(f.peer)
		}
		return &fixedConn{Conn: c, addr: addr, valid: valid}, nil
	}
	return nil, errCheckBinding
}

type fixedConn struct {
	net.Conn
	addr  net.Addr
	valid func() bool
}

func (c *fixedConn) RemoteAddr() net.Addr { return c.addr }
func (c *fixedConn) Write(b []byte) (int, error) {
	if !c.valid() {
		c.Close()
		return 0, errCheckBinding
	}
	return c.Conn.Write(b)
}
func (c *fixedConn) Read(b []byte) (int, error) {
	if !c.valid() {
		c.Close()
		return 0, errCheckBinding
	}
	n, e := c.Conn.Read(b)
	if !c.valid() {
		c.Close()
		return 0, errCheckBinding
	}
	return n, e
}

func (c *CheckRuntime) currentFixedPin(ctx context.Context, m *manager, k strictprobe.RoundKey, want *linuxInstance) bool {
	return c.withManagerState(ctx, m, k.Device, func(d model.StrictDevice, rev, gen uint64, v *observed) error {
		if v.session != want || k.Instance != gen || k.Config != rev || string(d.Exit.Kind)+":"+d.Exit.ID != k.Node || v.view.State != model.StrictReady || !v.view.ResidentGuard || !m.now().Before(v.lease) {
			return errCheckBinding
		}
		// Require the manager-issued generation and exact lease deadline.
		if want.fixed != nil && !want.fixed.keepLease(ctx, k, want, v.fieldGeneration, v.lease) {
			return errCheckBinding
		}
		return nil
	}) == nil
}
