package strictprobe

import (
	"context"
	"io"
	"net"
	"net/netip"
)

// LocalSocketOwner is implemented by the trusted per-device namespace owner,
// not by report import or web handlers. Ready must ensure the acquired UDP
// capability exists before TCP/DNS is attempted; no host fallback. OpenFixed
// returns one dedicated, already-connected socket for the exact purpose and
// keeps its namespace/egress guard valid for its lifetime (close on revoke).
// It must not accept an address, URL or executable from the round caller.
type LocalSocketOwner interface {
	Ready(context.Context, RoundKey) bool
	OpenFixed(context.Context, RoundKey, Purpose) (net.Conn, error)
}

// fixedUDPGuard is an optional stronger local capability retained by the
// protected Linux instance owner. It does not attest to an external path.
type fixedUDPGuard interface {
	FixedUDPCurrent(context.Context, RoundKey) bool
}

const FixedSTUN Purpose = 4

type FixedPeers struct {
	HTTPS4, DNS, STUN, HTTPS6 netip.AddrPort
	// EnableDNSUDP opts in to the same approved DNS peer on its independently
	// prebound UDP/53 capability. It cannot select a second address.
	EnableDNSUDP bool
}
type PinnedSockets struct {
	owner LocalSocketOwner
	peers FixedPeers
}

func NewPinnedSockets(owner LocalSocketOwner, peers FixedPeers) (*PinnedSockets, error) {
	valid := func(p netip.AddrPort) bool {
		return p.IsValid() && p.Port() != 0 && !p.Addr().IsMulticast() && !p.Addr().IsUnspecified() && p.Addr().Zone() == "" && !p.Addr().Is4In6()
	}
	if owner == nil || !valid(peers.HTTPS4) || !peers.HTTPS4.Addr().Is4() || !valid(peers.DNS) || !valid(peers.STUN) || !peers.STUN.Addr().Is4() || peers.EnableDNSUDP && peers.DNS.Port() != 53 || peers.HTTPS6.IsValid() && (!valid(peers.HTTPS6) || !peers.HTTPS6.Addr().Is6()) {
		return nil, ErrRoundUnavailable
	}
	return &PinnedSockets{owner, peers}, nil
}
func (s *PinnedSockets) Ready(ctx context.Context, k RoundKey) bool {
	return s != nil && s.owner != nil && ctx != nil && ctx.Err() == nil && s.owner.Ready(ctx, k)
}
func (s *PinnedSockets) FixedUDPCurrent(ctx context.Context, k RoundKey) bool {
	if !roundPermitted(ctx, k) || !s.Ready(ctx, k) {
		return false
	}
	guard, ok := s.owner.(fixedUDPGuard)
	return !ok || guard.FixedUDPCurrent(ctx, k)
}

func (s *PinnedSockets) socket(ctx context.Context, k RoundKey, p Purpose, proto string, peer netip.AddrPort) (net.Conn, error) {
	if !roundPermitted(ctx, k) || !s.Ready(ctx, k) || !peer.IsValid() {
		return nil, ErrRoundUnavailable
	}
	d, ok := ctx.Deadline()
	if !ok {
		return nil, ErrRoundUnavailable
	}
	c, e := s.owner.OpenFixed(ctx, k, p)
	if e != nil {
		return nil, e
	}
	if c == nil {
		return nil, ErrRoundUnavailable
	}
	a := c.RemoteAddr()
	if a == nil || a.Network() != proto {
		c.Close()
		return nil, ErrRoundUnavailable
	}
	got, e := netip.ParseAddrPort(a.String())
	if e != nil || got != peer || c.SetDeadline(d) != nil || !s.Ready(ctx, k) {
		c.Close()
		return nil, ErrRoundUnavailable
	}
	return roundConn{Conn: c, ctx: ctx, key: k}, nil
}
func (s *PinnedSockets) Open(ctx context.Context, k RoundKey, p Purpose) (net.Conn, error) {
	if s == nil {
		return nil, ErrRoundUnavailable
	}
	var peer netip.AddrPort
	switch p {
	case HTTPS4:
		peer = s.peers.HTTPS4
	case DNSOverTCP:
		peer = s.peers.DNS
	case HTTPS6:
		peer = s.peers.HTTPS6
	default:
		return nil, ErrRoundUnavailable
	}
	return s.socket(ctx, k, p, "tcp", peer)
}

// Connected UDP: a datagram is written exactly once to the pre-bound peer.
// A read timeout, wrong peer, malformed or truncated frame never triggers retry.
func (s *PinnedSockets) STUN(ctx context.Context, k RoundKey, req [20]byte) (netip.AddrPort, []byte, error) {
	if s == nil || !s.FixedUDPCurrent(ctx, k) {
		return netip.AddrPort{}, nil, ErrRoundUnavailable
	}
	c, e := s.socket(ctx, k, FixedSTUN, "udp", s.peers.STUN)
	if e != nil {
		return netip.AddrPort{}, nil, e
	}
	defer c.Close()
	stop := context.AfterFunc(ctx, func() { c.Close() })
	defer stop()
	if !s.FixedUDPCurrent(ctx, k) {
		return netip.AddrPort{}, nil, ErrRoundUnavailable
	}
	if n, e := c.Write(req[:]); e != nil || n != len(req) {
		if e == nil {
			e = io.ErrShortWrite
		}
		return netip.AddrPort{}, nil, e
	}
	// Cancellation or a changed owner between send and receive is not a
	// harmless packet loss. In all failures this socket is closed, never retried.
	if !s.FixedUDPCurrent(ctx, k) {
		return netip.AddrPort{}, nil, ErrRoundUnavailable
	}
	var buf [maxReply + 1]byte
	n, e := c.Read(buf[:])
	if e != nil || n < 0 || n > maxReply || !s.FixedUDPCurrent(ctx, k) {
		return netip.AddrPort{}, nil, ErrRoundUnavailable
	}
	return s.peers.STUN, buf[:n], nil
}
