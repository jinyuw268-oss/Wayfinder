package strictprobe

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/netip"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

// DNSProtocolEvidence describes only a single fixed protocol observation.
// It does not independently attest DoH, upstream identity, path, or cache state.
type DNSProtocolEvidence uint8

const (
	DNSProtocolUnset DNSProtocolEvidence = iota // older trusted probes only
	DNSProtocolPassed
	DNSProtocolMismatch
	DNSProtocolUncorrelated
	DNSProtocolTimeout
	DNSProtocolUnsupported
	DNSProtocolDisabled
	DNSProtocolUnauthorized
)

// DNSOverUDP is a separate capability. Nothing implements it by using STUN,
// TCP, the system resolver, or another destination.
const DNSOverUDP Purpose = 5

// A protected local owner must keep this check bound to the exact admitted
// round, instance, lease and dedicated DNS-UDP socket before and after I/O.
// Existing owners do not acquire this capability merely by supporting STUN.
type fixedDNSUDPGuard interface {
	FixedDNSUDPCurrent(context.Context, RoundKey) bool
}

var errDNSUDPUnsupported = errors.New("no independent prebound UDP DNS capability")

type dnsUDPChannel interface {
	dnsUDPAvailable() bool
	exchangeDNSUDP(context.Context, RoundKey, []byte) ([]byte, error)
}

// FixedDNSRelay owns a second pinned association for UDP/53. The caller
// supplies no destination. The relay returns the peer decoded from the
// response envelope for comparison with the locally approved socket.
type FixedDNSRelay interface {
	InstanceChannels
	FixedDNSUDPCurrent(context.Context, RoundKey) bool
	ExchangeFixedDNSUDP(context.Context, RoundKey, []byte) (netip.AddrPort, []byte, error)
}

type relayedDNSChannels struct {
	FixedDNSRelay
	peer netip.AddrPort
}

func NewRelayedDNSChannels(c FixedDNSRelay, p EndpointProfile, peer netip.AddrPort) (*FixedChannelsProbe, error) {
	if c == nil || !peer.Addr().Is4() || peer.Addr().IsUnspecified() || peer.Addr().IsMulticast() || peer.Port() != 53 {
		return nil, ErrRoundUnavailable
	}
	return NewFixedChannels(&relayedDNSChannels{c, peer}, p)
}

func (r *relayedDNSChannels) Ready(ctx context.Context, k RoundKey) bool {
	return HasGuardedRound(ctx, k) && r.FixedDNSRelay.Ready(ctx, k) && r.FixedDNSUDPCurrent(ctx, k)
}

func (r *relayedDNSChannels) dnsUDPAvailable() bool { return true }

func (r *relayedDNSChannels) exchangeDNSUDP(ctx context.Context, k RoundKey, query []byte) ([]byte, error) {
	if !r.Ready(ctx, k) || len(query) < 12 || len(query) > maxDNSReply {
		return nil, ErrRoundUnavailable
	}
	call, cancel := context.WithTimeout(ctx, 750*time.Millisecond)
	defer cancel()
	peer, raw, err := r.ExchangeFixedDNSUDP(call, k, query)
	if !r.Ready(ctx, k) {
		return nil, ErrRoundUnavailable
	}
	if err != nil {
		return nil, err
	}
	if call.Err() != nil || peer != r.peer || len(raw) < 12 || len(raw) > maxDNSReply {
		return nil, ErrRoundUnavailable
	}
	return raw, nil
}

type dnsAttempt struct {
	answer  string
	state   DNSProtocolEvidence
	address netip.Addr
}

func unknownDNS(e error) dnsAttempt {
	var n net.Error
	if errors.Is(e, context.DeadlineExceeded) || (errors.As(e, &n) && n.Timeout()) {
		return dnsAttempt{answer: "unknown", state: DNSProtocolTimeout}
	}
	if errors.Is(e, errDNSUDPUnsupported) {
		return dnsAttempt{answer: "unknown", state: DNSProtocolUnsupported}
	}
	return dnsAttempt{answer: "unknown", state: DNSProtocolUncorrelated}
}

func tcpDNSEvidence(a, aaaa dnsAttempt) DNSProtocolEvidence {
	// An observed fake address is a negative result even if another query
	// answered. A direct answer in either address family proves the protocol.
	switch {
	case a.answer == "fake_ip_range":
		return DNSProtocolMismatch
	case a.state == DNSProtocolPassed || aaaa.state == DNSProtocolPassed:
		return DNSProtocolPassed
	case a.state == DNSProtocolMismatch || aaaa.state == DNSProtocolMismatch:
		return DNSProtocolMismatch
	case a.state == DNSProtocolTimeout || aaaa.state == DNSProtocolTimeout:
		return DNSProtocolTimeout
	default:
		return DNSProtocolUncorrelated
	}
}

func dnsQuestion(q string, typ dnsmessage.Type) (dnsmessage.Message, []byte, error) {
	var id [2]byte
	if _, err := rand.Read(id[:]); err != nil {
		return dnsmessage.Message{}, nil, err
	}
	name, err := dnsmessage.NewName(q)
	if err != nil {
		return dnsmessage.Message{}, nil, err
	}
	question := dnsmessage.Question{Name: name, Type: typ, Class: dnsmessage.ClassINET}
	ask := dnsmessage.Message{Header: dnsmessage.Header{ID: binary.BigEndian.Uint16(id[:]), RecursionDesired: true}, Questions: []dnsmessage.Question{question}}
	data, err := ask.Pack()
	return ask, data, err
}

const maxDNSReply = 4096

func dnsReply(ask dnsmessage.Message, data []byte) dnsAttempt {
	if len(data) < 12 || len(data) > maxDNSReply {
		return unknownDNS(nil)
	}
	var r dnsmessage.Message
	question := ask.Questions[0]
	if r.Unpack(data) != nil || !r.Response || r.OpCode != 0 || r.Truncated || r.ID != ask.ID || len(r.Questions) != 1 || r.Questions[0] != question {
		return unknownDNS(nil)
	}
	if r.RCode == dnsmessage.RCodeNameError {
		return dnsAttempt{answer: "nxdomain", state: DNSProtocolMismatch}
	}
	if r.RCode != dnsmessage.RCodeSuccess {
		return unknownDNS(nil)
	}
	hit := false
	var directA netip.Addr
	multipleA := false
	for _, v := range r.Answers {
		if v.Header.Name != question.Name || v.Header.Type != question.Type || v.Header.Class != question.Class {
			continue
		}
		switch body := v.Body.(type) {
		case *dnsmessage.AResource:
			hit = true
			addr := netip.AddrFrom4(body.A)
			if netip.MustParsePrefix("198.18.0.0/15").Contains(addr) {
				return dnsAttempt{answer: "fake_ip_range", state: DNSProtocolMismatch}
			}
			if !directA.IsValid() {
				directA = addr
			} else if directA != addr {
				multipleA = true
			}
		case *dnsmessage.AAAAResource:
			hit = true
		}
	}
	if hit {
		if question.Type != dnsmessage.TypeA || multipleA {
			directA = netip.Addr{}
		}
		return dnsAttempt{answer: "answer_observed", state: DNSProtocolPassed, address: directA}
	}
	return dnsAttempt{answer: "no_direct_answer", state: DNSProtocolMismatch}
}

func (p *FixedChannelsProbe) dns(ctx context.Context, k RoundKey, q string, typ dnsmessage.Type) dnsAttempt {
	c, done, err := p.socket(ctx, k, DNSOverTCP)
	if err != nil {
		return unknownDNS(err)
	}
	defer done()
	ask, data, err := dnsQuestion(q, typ)
	if err != nil {
		return unknownDNS(err)
	}
	framed := binary.BigEndian.AppendUint16(nil, uint16(len(data)))
	framed = append(framed, data...)
	if n, e := c.Write(framed); e != nil || n != len(framed) {
		return unknownDNS(e)
	}
	var h [2]byte
	if _, e := io.ReadFull(c, h[:]); e != nil {
		return unknownDNS(e)
	}
	size := binary.BigEndian.Uint16(h[:])
	if size < 12 || size > maxDNSReply {
		return unknownDNS(nil)
	}
	data = make([]byte, int(size))
	if _, e := io.ReadFull(c, data); e != nil {
		return unknownDNS(e)
	}
	return dnsReply(ask, data)
}

func (p *FixedChannelsProbe) udpDNS(ctx context.Context, k RoundKey, q string) DNSProtocolEvidence {
	wire, ok := p.channel.(dnsUDPChannel)
	if !ok || !wire.dnsUDPAvailable() {
		return DNSProtocolUnsupported
	}
	ask, data, err := dnsQuestion(q, dnsmessage.TypeA)
	if err != nil {
		return DNSProtocolUncorrelated
	}
	response, err := wire.exchangeDNSUDP(ctx, k, data)
	if err != nil {
		return unknownDNS(err).state
	}
	return dnsReply(ask, response).state
}

func (s *PinnedSockets) dnsUDPAvailable() bool {
	if s == nil || !s.peers.EnableDNSUDP {
		return false
	}
	_, ok := s.owner.(fixedDNSUDPGuard)
	return ok
}

func (s *PinnedSockets) exchangeDNSUDP(ctx context.Context, k RoundKey, query []byte) ([]byte, error) {
	if s == nil || !s.peers.EnableDNSUDP {
		return nil, errDNSUDPUnsupported
	}
	guard, exists := s.owner.(fixedDNSUDPGuard)
	if !exists {
		return nil, errDNSUDPUnsupported
	}
	valid := func() bool {
		return roundPermitted(ctx, k) && s.Ready(ctx, k) && guard.FixedDNSUDPCurrent(ctx, k)
	}
	if !valid() || len(query) < 12 || len(query) > maxDNSReply {
		return nil, ErrRoundUnavailable
	}
	c, err := s.socket(ctx, k, DNSOverUDP, "udp", s.peers.DNS)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	stop := context.AfterFunc(ctx, func() { _ = c.Close() })
	defer stop()
	// Bound the optional check without changing the shared round context or
	// authorization identity. The prebound provider is required to honor it.
	deadline, _ := ctx.Deadline()
	if limit := time.Now().Add(750 * time.Millisecond); limit.Before(deadline) {
		deadline = limit
	}
	if c.SetDeadline(deadline) != nil || !valid() {
		return nil, ErrRoundUnavailable
	}
	if n, e := c.Write(query); e != nil || n != len(query) {
		if e == nil {
			e = io.ErrShortWrite
		}
		return nil, e
	}
	if !valid() {
		return nil, ErrRoundUnavailable
	}
	// One reply at most; reject oversize/truncated input and never retry.
	var buf [maxDNSReply + 1]byte
	n, err := c.Read(buf[:])
	peer := c.RemoteAddr()
	if !valid() || peer == nil || peer.Network() != "udp" {
		return nil, ErrRoundUnavailable
	}
	got, peerErr := netip.ParseAddrPort(peer.String())
	if peerErr != nil || got != s.peers.DNS {
		return nil, ErrRoundUnavailable
	}
	if err != nil {
		return nil, err
	}
	if n < 12 || n > maxDNSReply {
		return nil, ErrRoundUnavailable
	}
	return buf[:n], nil
}
