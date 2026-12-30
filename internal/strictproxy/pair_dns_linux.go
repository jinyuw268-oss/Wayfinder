//go:build linux

package strictproxy

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/netip"

	"wayfinder/internal/strictprobe"
)

// The DNS association belongs to the same selected child as the ordinary
// business probe. It must never share the STUN relay or its local socket.
type pairDNSRelay struct {
	*mixedChannels
	dns *mixedChannels
}

func (p *pairDNSRelay) FixedDNSUDPCurrent(ctx context.Context, k strictprobe.RoundKey) bool {
	if p == nil || p.mixedChannels == nil || p.dns == nil || p.probe == nil || p.probe.owner == nil || p.dns.probe != p.probe ||
		k != p.key || p.udp == nil || p.relay == 0 || p.inode == "" || !p.measureDNS || !p.dns.measureDNS ||
		p.dns.relay == p.relay || p.dns.inode == p.inode ||
		!strictprobe.HasGuardedRound(ctx, k) {
		return false
	}
	// relayedDNSChannels.Ready checks the STUN association before and after
	// the exchange. For each DNS read and write verify the actual DNS socket,
	// including its listener, process, namespace and current lease.
	b := p.probe.binding
	return b.Key.Direction == "business" && b.Targets.EnableDNSUDP && b.Targets.DNS.Port() == 53 &&
		b.Targets == p.probe.owner.targets && p.dns.Ready(ctx, k) && ctx.Err() == nil
}

func (p *pairDNSRelay) ExchangeFixedDNSUDP(ctx context.Context, k strictprobe.RoundKey, query []byte) (netip.AddrPort, []byte, error) {
	valid := func() bool { return p.FixedDNSUDPCurrent(ctx, k) }
	if p == nil || p.mixedChannels == nil || p.probe == nil || p.dns == nil {
		return netip.AddrPort{}, nil, errPair
	}
	return exchangePairDNSPacket(ctx, p.dns.udp, p.probe.binding.Targets.DNS, query, valid)
}

// Send one question over the prebound local SOCKS5 relay. Reject unexpected
// sources, fragmented responses, short writes and truncated datagrams.
func exchangePairDNSPacket(ctx context.Context, conn net.Conn, target netip.AddrPort, query []byte, valid func() bool) (netip.AddrPort, []byte, error) {
	var empty netip.AddrPort
	const maxBody = 4096
	deadline, ok := ctx.Deadline()
	if !ok || conn == nil || !target.Addr().Is4() || target.Port() != 53 || len(query) < 12 || len(query) > maxBody ||
		ctx.Err() != nil || conn.SetDeadline(deadline) != nil || !valid() {
		return empty, nil, errPair
	}
	prefix := append([]byte{0, 0, 0}, mixedAddress(target)...)
	packet := append(bytes.Clone(prefix), query...)
	if n, e := conn.Write(packet); e != nil || n != len(packet) {
		if e == nil {
			e = io.ErrShortWrite
		}
		return empty, nil, e
	}
	if !valid() {
		return empty, nil, errPair
	}
	var buf [10 + maxBody + 1]byte
	n, e := conn.Read(buf[:])
	if e != nil {
		return empty, nil, e
	}
	if !valid() || n < len(prefix)+12 || n >= len(buf) || !bytes.Equal(buf[:len(prefix)], prefix) {
		return empty, nil, errPair
	}
	return target, buf[len(prefix):n], nil
}
