//go:build linux

package strictproxy

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"time"

	"wayfinder/internal/model"
	"wayfinder/internal/strictprobe"
)

type mixedTransport struct {
	bin     string
	targets PairProbeTargets
	profile strictprobe.EndpointProfile
	review  *PairReview
}

type privatePairWitness struct{ peer privatePeer }

func (w privatePairWitness) ObserveOwnedPair(ctx context.Context, b PairProbeBinding) (PairBoundWitness, error) {
	var reply PairBoundWitness
	started := time.Now().UTC()
	if !b.validMixedBinding() || w.peer.Call(ctx, "witness", b, &reply) != nil || reply.Binding != b || reply.Witness.Sampled.Before(started) || reply.Witness.Sampled.After(time.Now()) {
		return PairBoundWitness{}, errPair
	}
	return reply, nil
}

// LiveLinuxPairSources binds fixed local endpoints to a real, separately
// operated review surface and witness. No approval is restored on restart.
func LiveLinuxPairSources(device, node string, expected netip.Addr, bin string, t PairProbeTargets, p strictprobe.EndpointProfile, review, witness privatePeer) (PairLinuxAuthority, *PairReview, error) {
	var d model.StrictDevice
	d.Failover.Target = t.ID
	if !idPattern.MatchString(device) || !strings.HasPrefix(node, "node:") || !validLabel(strings.TrimPrefix(node, "node:")) || !filepath.IsAbs(bin) ||
		review == nil || witness == nil || !validPairTargets(d, t) || t.HTTPS == t.DoH || p.ID != t.ID || p.STUNPeer != t.STUN || p.Roots == nil || p.ExpectedIPv6.IsValid() {
		return nil, nil, errPair
	}
	p.Roots = p.Roots.Clone()
	r := &PairReview{peer: review, device: device, node: node, expected: expected, targets: t}
	transport := &mixedTransport{bin, t, p, r}
	if _, e := strictprobe.NewFixedChannels(&mixedChannels{}, p); e != nil {
		return nil, nil, errPair
	}
	dns := p
	dns.TLSName = t.DoHServerName
	if _, e := strictprobe.NewFixedChannels(&mixedChannels{}, dns); e != nil {
		return nil, nil, errPair
	}
	authority, e := NewLocalPairAuthority(r, transport, privatePairWitness{witness}, time.Now)
	if e != nil {
		return nil, nil, e
	}
	return authority, r, nil
}

// Resolve only the supplied PID and named namespace. Require a unique socket
// in its own table and a matching descriptor in the child's process.
func (t *mixedTransport) identify(b PairProbeBinding, relay uint16) (fixedSocketIdentity, bool) {
	var empty fixedSocketIdentity
	proc := fmt.Sprintf("/proc/%d", b.KernelPID)
	process, e := os.Stat(proc)
	if e != nil {
		return empty, false
	}
	exe, e := os.Stat(proc + "/exe")
	want, e2 := os.Stat(t.bin)
	if e != nil || e2 != nil || !os.SameFile(exe, want) {
		return empty, false
	}
	ns, e := os.Stat(proc + "/ns/net")
	named, e2 := os.Stat(filepath.Join("/run/netns", b.Namespace))
	host, e3 := os.Stat("/proc/self/ns/net")
	if e != nil || e2 != nil || e3 != nil || os.SameFile(ns, host) || !os.SameFile(ns, named) {
		return empty, false
	}
	owned := func(network string, port uint16) (string, bool) {
		data, e := os.ReadFile(proc + "/net/" + network)
		if e != nil {
			return "", false
		}
		if network == "tcp" {
			// The control channel remains established while the child listens.
			// Ignore its accepted sockets, retaining every competing listener.
			var listeners bytes.Buffer
			for _, line := range bytes.Split(data, []byte{'\n'}) {
				fields := bytes.Fields(line)
				if len(fields) > 3 && bytes.Equal(fields[3], []byte("0A")) {
					listeners.Write(line)
					listeners.WriteByte('\n')
				}
			}
			data = listeners.Bytes()
		}
		return socketInode(data, fixedPurpose{network: network, port: int(port)})
	}
	tcp, ok := owned("tcp", b.Inbound.Port())
	if !ok {
		return empty, false
	}
	var udp string
	if relay != 0 {
		udp, ok = owned("udp", relay)
		if !ok {
			return empty, false
		}
	}
	need := map[string]bool{tcp: true}
	if relay != 0 {
		need[udp] = true
	}
	files, e := os.ReadDir(proc + "/fd")
	if e != nil {
		return empty, false
	}
	for _, f := range files {
		link, e := os.Readlink(proc + "/fd/" + f.Name())
		if e == nil {
			delete(need, link)
		}
	}
	after, e := os.Stat(proc)
	if len(need) != 0 || e != nil || !os.SameFile(process, after) {
		return empty, false
	}
	return fixedSocketIdentity{process: process, exe: exe, ns: ns, purpose: tcp, udp: udp}, true
}

type mixedProbe struct {
	owner    *mixedTransport
	binding  PairProbeBinding
	grant    *PairAuthorityApproval
	identity fixedSocketIdentity
}

func (t *mixedTransport) PinPairMixedTransport(ctx context.Context, b PairProbeBinding) (PairMixedTransportPin, error) {
	var empty PairMixedTransportPin
	if t == nil || ctx == nil || ctx.Err() != nil || !b.validMixedBinding() || b.Targets != t.targets {
		return empty, errPair
	}
	a, e := t.review.CurrentPairApproval(ctx, b.Device.ID)
	if e != nil || a.device != b.Device {
		return empty, errPair
	}
	id, ok := t.identify(b, 0)
	if !ok {
		return empty, errPair
	}
	probe := &mixedProbe{t, b, a, id}
	return PairMixedTransportPin{Binding: b, Probe: probe, Live: func(c context.Context, x PairProbeBinding) bool { return b == x && probe.live(c, 0, "") }}, nil
}
func (p *mixedProbe) live(ctx context.Context, port uint16, inode string) bool {
	if ctx == nil || ctx.Err() != nil || (p.grant == nil && p.owner.review != nil) || p.grant != nil && (p.grant.life.Load() || !time.Now().Before(p.grant.expires)) {
		return false
	}
	id, ok := p.owner.identify(p.binding, port)
	old := p.identity
	return ok && id.purpose == old.purpose && id.udp == inode && os.SameFile(id.process, old.process) && os.SameFile(id.exe, old.exe) && os.SameFile(id.ns, old.ns)
}

type mixedChannels struct {
	probe      *mixedProbe
	key        strictprobe.RoundKey
	guard      func(context.Context) bool
	relay      uint16
	inode      string
	udp        net.Conn
	measureDNS bool
}

func (c *mixedChannels) current(ctx context.Context) bool {
	return c.guard(ctx) && c.probe.live(ctx, c.relay, c.inode)
}
func (c *mixedChannels) Ready(ctx context.Context, k strictprobe.RoundKey) bool {
	return k == c.key && c.udp != nil && c.relay != 0 && c.inode != "" && c.current(ctx)
}

type checkedMixedSocket struct {
	net.Conn
	valid  func() bool
	cancel func() bool
}

func (s *checkedMixedSocket) Close() error { s.cancel(); return s.Conn.Close() }
func (s *checkedMixedSocket) Read(buf []byte) (int, error) {
	if !s.valid() {
		return 0, errPair
	}
	n, e := s.Conn.Read(buf)
	if !s.valid() {
		return 0, errPair
	}
	return n, e
}
func (s *checkedMixedSocket) Write(buf []byte) (int, error) {
	if !s.valid() {
		return 0, errPair
	}
	n, e := s.Conn.Write(buf)
	if !s.valid() {
		return 0, errPair
	}
	return n, e
}
func (c *mixedChannels) dial(ctx context.Context, network string, port uint16) (net.Conn, error) {
	deadline, ok := ctx.Deadline()
	if !ok || !c.current(ctx) {
		return nil, errPair
	}
	b := c.probe.binding
	valid := func() bool { return c.current(ctx) }
	conn, e := dialOwnedLoopback(ctx, b.KernelPID, b.Namespace, fixedPurpose{network: network, port: int(port)}, valid)
	if e != nil {
		return nil, errPair
	}
	if conn.SetDeadline(deadline) != nil || !valid() {
		conn.Close()
		return nil, errPair
	}
	cancel := context.AfterFunc(ctx, func() { conn.Close() })
	return &checkedMixedSocket{conn, valid, cancel}, nil
}

func mixedAddress(a netip.AddrPort) []byte {
	ip := a.Addr().As4()
	return binary.BigEndian.AppendUint16([]byte{1, ip[0], ip[1], ip[2], ip[3]}, a.Port())
}
func (c *mixedChannels) socks(ctx context.Context, cmd byte, to netip.AddrPort) (net.Conn, netip.AddrPort, error) {
	t := c.probe.binding.Targets
	empty := netip.AddrPort{}
	zero := netip.AddrPortFrom(netip.IPv4Unspecified(), 0)
	businessDNS := c.measureDNS && c.probe.binding.Key.Direction == "business" && t.DNS.Port() == 53 && to == t.DNS
	if !((cmd == 1 && (to == t.HTTPS || to == t.DoH || businessDNS)) || (cmd == 3 && to == zero)) {
		return nil, empty, errPair
	}
	conn, e := c.dial(ctx, "tcp", c.probe.binding.Inbound.Port())
	if e != nil {
		return nil, empty, errPair
	}
	success := false
	defer func() {
		if !success {
			conn.Close()
		}
	}()
	if n, e := conn.Write([]byte{5, 1, 0}); e != nil || n != 3 {
		return nil, empty, errPair
	}
	var method [2]byte
	if _, e := io.ReadFull(conn, method[:]); e != nil || method != [2]byte{5, 0} {
		return nil, empty, errPair
	}
	req := append([]byte{5, cmd, 0}, mixedAddress(to)...)
	if n, e := conn.Write(req); e != nil || n != len(req) {
		return nil, empty, errPair
	}
	var reply [10]byte
	if _, e := io.ReadFull(conn, reply[:]); e != nil || !bytes.Equal(reply[:4], []byte{5, 0, 0, 1}) {
		return nil, empty, errPair
	}
	a := netip.AddrPortFrom(netip.AddrFrom4([4]byte(reply[4:8])), binary.BigEndian.Uint16(reply[8:]))
	if cmd == 3 && (a.Addr() != c.probe.binding.Inbound.Addr() || a.Port() == 0) {
		return nil, empty, errPair
	}
	success = true
	return conn, a, nil
}

func (p *mixedProbe) Sample(ctx context.Context, k strictprobe.RoundKey, t strictprobe.FixedTarget) (strictprobe.Sample, error) {
	if k != pairRoundKey(p.binding.Key) {
		return strictprobe.Sample{}, errPair
	}
	return p.sample(ctx, k, t, func(ctx context.Context) bool { return ctx.Err() == nil }, false)
}

// Acquire and pin the SOCKS5 UDP association before any outbound request.
// The UDP socket is local to this selection and is never substituted.
func (c *mixedChannels) associate(ctx context.Context) (func(), error) {
	ctrl, at, e := c.socks(ctx, 3, netip.AddrPortFrom(netip.IPv4Unspecified(), 0))
	if e != nil {
		return nil, errPair
	}
	id, ok := c.probe.owner.identify(c.probe.binding, at.Port())
	if !ok || id.udp == "" {
		ctrl.Close()
		return nil, errPair
	}
	c.relay, c.inode = at.Port(), id.udp
	c.udp, e = c.dial(ctx, "udp", c.relay)
	if e != nil {
		ctrl.Close()
		return nil, errPair
	}
	return func() { c.udp.Close(); ctrl.Close() }, nil
}

func (p *mixedProbe) sample(ctx context.Context, k strictprobe.RoundKey, t strictprobe.FixedTarget, guard func(context.Context) bool, business bool) (strictprobe.Sample, error) {
	var empty strictprobe.Sample
	if t.ID != p.binding.Targets.ID || t.Expected.String() != p.binding.Device.Failover.Expected || !guard(ctx) ||
		business && (p.binding.Key.Direction != "business" || !strictprobe.HasGuardedRound(ctx, k)) {
		return empty, errPair
	}
	targets := p.binding.Targets
	c := &mixedChannels{probe: p, key: k, guard: guard, measureDNS: business}
	release, e := c.associate(ctx)
	if e != nil {
		return empty, errPair
	}
	defer release()
	var probe *strictprobe.FixedChannelsProbe
	if business && targets.EnableDNSUDP {
		dns := &mixedChannels{probe: p, key: k, guard: guard, measureDNS: true}
		done, err := dns.associate(ctx)
		if err != nil {
			return empty, errPair
		}
		defer done()
		relay := &pairDNSRelay{mixedChannels: c, dns: dns}
		if !relay.FixedDNSUDPCurrent(ctx, k) {
			return empty, errPair
		}
		probe, e = strictprobe.NewRelayedDNSChannels(relay, p.owner.profile, targets.DNS)
	} else {
		probe, e = strictprobe.NewFixedChannels(c, p.owner.profile)
	}
	if e != nil {
		return empty, errPair
	}
	s, e := probe.Sample(ctx, k, t)
	if e != nil || !c.Ready(ctx, k) {
		return empty, errPair
	}
	if business {
		if !targets.DNS.IsValid() {
			s.TCPDNS, s.UDPDNS = strictprobe.DNSProtocolUnauthorized, strictprobe.DNSProtocolUnauthorized
		} else if !targets.EnableDNSUDP {
			s.UDPDNS = strictprobe.DNSProtocolDisabled
		}
	}
	return s, nil
}
func (c *mixedChannels) STUN(ctx context.Context, k strictprobe.RoundKey, req [20]byte) (netip.AddrPort, []byte, error) {
	var empty netip.AddrPort
	if !c.Ready(ctx, k) {
		return empty, nil, errPair
	}
	target := c.probe.binding.Targets.STUN
	prefix := append([]byte{0, 0, 0}, mixedAddress(target)...)
	packet := append(append([]byte{}, prefix...), req[:]...)
	if n, e := c.udp.Write(packet); e != nil || n != len(packet) {
		return empty, nil, errPair
	}
	var buf [1511]byte
	n, e := c.udp.Read(buf[:])
	if e != nil || n >= len(buf) || n <= len(prefix) || !bytes.Equal(buf[:len(prefix)], prefix) || !c.Ready(ctx, k) {
		return empty, nil, errPair
	}
	return target, buf[len(prefix):n], nil
}

func (c *mixedChannels) Open(ctx context.Context, k strictprobe.RoundKey, purpose strictprobe.Purpose) (net.Conn, error) {
	if !c.Ready(ctx, k) {
		return nil, errPair
	}
	t := c.probe.binding.Targets
	switch purpose {
	case strictprobe.HTTPS4:
		conn, _, e := c.socks(ctx, 1, t.HTTPS)
		return conn, e
	case strictprobe.DNSOverTCP:
		if c.measureDNS {
			if !t.DNS.IsValid() || t.DNS.Port() != 53 || c.probe.binding.Key.Direction != "business" || !strictprobe.HasGuardedRound(ctx, k) {
				return nil, errPair
			}
			conn, _, e := c.socks(ctx, 1, t.DNS)
			return conn, e
		}
		// The fixed-channel parser expects DNS framing. Convert exactly one
		// question to DoH on the selected outbound. This does not measure port 53.
		conn, _, e := c.socks(ctx, 1, t.DoH)
		if e != nil {
			return nil, e
		}
		a, b := net.Pipe()
		deadline, _ := ctx.Deadline()
		if b.SetDeadline(deadline) != nil {
			a.Close()
			b.Close()
			conn.Close()
			return nil, errPair
		}
		go c.doh(ctx, b, conn)
		return a, nil
	}
	return nil, errPair
}
func (c *mixedChannels) doh(ctx context.Context, frame, raw net.Conn) {
	defer frame.Close()
	defer raw.Close()
	stop := context.AfterFunc(ctx, func() { frame.Close() })
	defer stop()
	var size [2]byte
	if _, e := io.ReadFull(frame, size[:]); e != nil {
		return
	}
	n := binary.BigEndian.Uint16(size[:])
	if n < 12 || n > 512 {
		return
	}
	body := make([]byte, n)
	if _, e := io.ReadFull(frame, body); e != nil || !c.Ready(ctx, c.key) {
		return
	}
	host := c.probe.binding.Targets.DoHServerName
	secure := tls.Client(raw, &tls.Config{ServerName: host, RootCAs: c.probe.owner.profile.Roots, MinVersion: tls.VersionTLS13, NextProtos: []string{"http/1.1"}})
	if secure.HandshakeContext(ctx) != nil {
		return
	}
	if _, e := fmt.Fprintf(secure, "POST /dns-query HTTP/1.1\r\nHost: %s\r\nContent-Type: application/dns-message\r\nAccept: application/dns-message\r\nContent-Length: %d\r\nConnection: close\r\n\r\n", host, len(body)); e != nil {
		return
	}
	if n, e := secure.Write(body); e != nil || n != len(body) {
		return
	}
	reply, e := http.ReadResponse(bufio.NewReader(io.LimitReader(secure, 12288)), nil)
	if e != nil {
		return
	}
	defer reply.Body.Close()
	if reply.StatusCode != 200 || reply.Header.Get("Content-Type") != "application/dns-message" {
		return
	}
	msg, e := io.ReadAll(io.LimitReader(reply.Body, 4097))
	if e != nil || len(msg) < 12 || len(msg) > 4096 || !c.Ready(ctx, c.key) {
		return
	}
	binary.BigEndian.PutUint16(size[:], uint16(len(msg)))
	_, _ = frame.Write(append(size[:], msg...))
}
func (b *localPairBackend) domainRecoveryStopped(ctx context.Context, d model.StrictDevice) bool {
	underlying, ok := b.backend.(*linuxBackend)
	return ok && underlying.domainRecoveryStopped(ctx, d)
}
