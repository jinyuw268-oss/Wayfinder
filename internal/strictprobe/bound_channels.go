package strictprobe

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strings"

	"golang.org/x/net/dns/dnsmessage"
)

// Purpose is a capability selector, not an address. The trusted instance
// supplies sockets already connected to that purpose's locally approved
// fixed peer, pins the namespace/outbound and refuses stale/revoked requests.
// No purpose may silently retry, reselect a route, or use default networking.
type Purpose uint8

const (
	HTTPS4 Purpose = iota + 1
	DNSOverTCP
	HTTPS6
)

type InstanceChannels interface {
	// Ready is a no-I/O pin check: require authorized live device, exact namespace,
	// fixed outbound/target AND pre-bound UDP capability before any packet.
	Ready(context.Context, RoundKey) bool
	Open(context.Context, RoundKey, Purpose) (net.Conn, error)
	STUN(context.Context, RoundKey, [20]byte) (netip.AddrPort, []byte, error)
}
type EndpointProfile struct {
	ID, TLSName, Zone string
	STUNPeer          netip.AddrPort
	Roots             *x509.CertPool
	ExpectedIPv6      netip.Addr
}

// Neither opening a connection nor interpreting a timeout proves filtering.
// These errors are reserved for a positive observation by the pinned backend.
var ErrNoIPv6Route = errors.New("pinned namespace has no IPv6 route")
var ErrIPv6BlockObserved = errors.New("pinned gateway explicitly observed a block")

type FixedChannelsProbe struct {
	channel InstanceChannels
	profile EndpointProfile
}

func dnsNameOK(s string) bool {
	if len(s) == 0 || len(s) > 190 || !strings.Contains(s, ".") || net.ParseIP(s) != nil {
		return false
	}
	for _, l := range strings.Split(s, ".") {
		if len(l) == 0 || len(l) > 63 || l[0] == '-' || l[len(l)-1] == '-' {
			return false
		}
		for _, r := range l {
			if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-') {
				return false
			}
		}
	}
	return true
}
func NewFixedChannels(c InstanceChannels, p EndpointProfile) (*FixedChannelsProbe, error) {
	if c == nil || p.Roots == nil || p.ID == "" || !dnsNameOK(p.TLSName) || !dnsNameOK(p.Zone) || !p.STUNPeer.IsValid() || !p.STUNPeer.Addr().Is4() || p.STUNPeer.Port() == 0 {
		return nil, ErrRoundUnavailable
	}
	p.Roots = p.Roots.Clone()
	return &FixedChannelsProbe{c, p}, nil
}

// FixedUDPCurrent revalidates the exact bound probe, not a reacquired probe
// whose listening socket could have been replaced. It is a local liveness
// check; successful STUN parsing is not independent endpoint testimony.
func (p *FixedChannelsProbe) FixedUDPCurrent(ctx context.Context, k RoundKey) bool {
	if p == nil || p.channel == nil || k.Target != p.profile.ID ||
		!roundPermitted(ctx, k) || !p.channel.Ready(ctx, k) {
		return false
	}
	guard, ok := p.channel.(fixedUDPGuard)
	return !ok || guard.FixedUDPCurrent(ctx, k)
}

func (p *FixedChannelsProbe) Sample(ctx context.Context, k RoundKey, t FixedTarget) (Sample, error) {
	if p == nil || p.channel == nil || ctx == nil || ctx.Err() != nil || t.ID != p.profile.ID || k.Target != t.ID {
		return Sample{}, ErrRoundUnavailable
	}
	if _, ok := ctx.Deadline(); !ok || !roundPermitted(ctx, k) || !p.channel.Ready(ctx, k) {
		return Sample{}, ErrRoundUnavailable
	}
	var s Sample
	s.DNS = "unverified"
	s.IPv6 = "not_tested"
	nonce := [12]byte{}
	if _, err := rand.Read(nonce[:]); err != nil {
		return Sample{}, err
	}
	q := hex.EncodeToString(nonce[:]) + "." + p.profile.Zone + "."
	// Distinct new label per round. No fallback to system resolver.
	a := p.dns(ctx, k, q, dnsmessage.TypeA)
	aaaa := p.dns(ctx, k, q, dnsmessage.TypeAAAA)
	s.DNS = "A:" + a.answer + ";AAAA:" + aaaa.answer + ";DoH:unverified;first_hop:unverified"
	s.TCPDNS = tcpDNSEvidence(a, aaaa)
	s.DNSA = a.address
	tcp, _ := p.echo(ctx, k, HTTPS4)
	s.TCP = tcp
	if ctx.Err() != nil {
		return Sample{}, ctx.Err()
	}
	bind, err := NewBinding(p.profile.STUNPeer)
	if err != nil {
		return Sample{}, err
	}
	req, err := bind.Request()
	if err != nil {
		return Sample{}, err
	}
	if !roundPermitted(ctx, k) || !p.channel.Ready(ctx, k) {
		return Sample{}, ErrRoundUnavailable
	}
	from, reply, err := p.channel.STUN(ctx, k, req)
	if err == nil {
		s.UDP, _ = bind.IPv4(from, reply)
	}
	if ctx.Err() != nil {
		return Sample{}, ctx.Err()
	}
	if p.profile.ExpectedIPv6.Is6() {
		addr, err := p.echo(ctx, k, HTTPS6)
		switch {
		case errors.Is(err, ErrNoIPv6Route):
			s.IPv6 = "no_route"
		case errors.Is(err, ErrIPv6BlockObserved):
			s.IPv6 = "block_observed"
		case err != nil:
			s.IPv6 = "unknown"
		case addr == p.profile.ExpectedIPv6:
			s.IPv6 = "expected_address"
		default:
			s.IPv6 = "unexpected_address"
		}
	}
	if ctx.Err() != nil {
		return Sample{}, ctx.Err()
	}
	if !p.FixedUDPCurrent(ctx, k) {
		return Sample{}, ErrRoundUnavailable
	}
	s.UDPDNS = p.udpDNS(ctx, k, q)
	if s.UDPDNS != DNSProtocolUnsupported && !p.FixedUDPCurrent(ctx, k) {
		return Sample{}, ErrRoundUnavailable
	}
	return s, nil
}
func (p *FixedChannelsProbe) socket(ctx context.Context, k RoundKey, purpose Purpose) (net.Conn, func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if !roundPermitted(ctx, k) || !p.channel.Ready(ctx, k) {
		return nil, nil, ErrRoundUnavailable
	}
	d, ok := ctx.Deadline()
	if !ok {
		return nil, nil, ErrRoundUnavailable
	}
	c, err := p.channel.Open(ctx, k, purpose)
	if err != nil {
		return nil, nil, err
	}
	if c == nil {
		return nil, nil, ErrRoundUnavailable
	}
	if c.SetDeadline(d) != nil {
		c.Close()
		return nil, nil, ErrRoundUnavailable
	}
	stop := context.AfterFunc(ctx, func() { c.Close() })
	return roundConn{Conn: c, ctx: ctx, key: k}, func() { stop(); c.Close() }, nil
}

// One HTTPS/1.1 request on a pre-bound TCP stream. No redirect, proxy,
// retry, DNS resolution, credentials or connection pool. Cap header + body.
func (p *FixedChannelsProbe) echo(ctx context.Context, k RoundKey, use Purpose) (netip.Addr, error) {
	var zero netip.Addr
	raw, done, err := p.socket(ctx, k, use)
	if err != nil {
		return zero, err
	}
	defer done()
	c := tls.Client(raw, &tls.Config{ServerName: p.profile.TLSName, RootCAs: p.profile.Roots, MinVersion: tls.VersionTLS13, NextProtos: []string{"http/1.1"}})
	if err = c.HandshakeContext(ctx); err != nil {
		return zero, err
	}
	if _, err = fmt.Fprintf(c, "GET /wayfinder/v1/exit-ip HTTP/1.1\r\nHost: %s\r\nAccept: text/plain\r\nConnection: close\r\n\r\n", p.profile.TLSName); err != nil {
		return zero, err
	}
	r, err := http.ReadResponse(bufio.NewReader(io.LimitReader(c, 8192)), nil)
	if err != nil {
		return zero, err
	}
	defer r.Body.Close()
	if r.StatusCode != http.StatusOK {
		return zero, errors.New("controlled echo refused")
	}
	b, err := io.ReadAll(io.LimitReader(r.Body, 65))
	if err != nil || len(b) > 64 {
		return zero, ErrRoundUnavailable
	}
	addr, err := netip.ParseAddr(strings.TrimSpace(string(b)))
	if err != nil || addr.Zone() != "" || addr.Is4In6() || addr.IsUnspecified() || addr.IsMulticast() || addr.IsLinkLocalUnicast() || use == HTTPS4 && !eligible(addr) || use == HTTPS6 && (!addr.Is6() || !addr.IsGlobalUnicast() || addr.IsPrivate()) {
		return zero, ErrRoundUnavailable
	}
	return addr, nil
}
