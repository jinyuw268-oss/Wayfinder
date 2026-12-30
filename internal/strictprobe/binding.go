// Package strictprobe decodes responses from a pre-authorised, per-device UDP
// probe. It opens no sockets and never modifies routing or grants forwarding.
package strictprobe

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"net/netip"
)

const magic uint32 = 0x2112a442
const maxReply = 1024

var errReply = errors.New("invalid or unsupported STUN binding reply")

// Binding binds a single response to its exact pre-approved peer and nonce.
// This restricted, unauthenticated STUN profile observes only a transport
// address, not the identity of a device. The caller owns packet provenance,
// time budget, socket, route isolation and report/run-generation checks.
type Binding struct {
	peer  netip.AddrPort
	nonce [12]byte
	valid bool
}

func NewBinding(peer netip.AddrPort) (Binding, error) {
	if !peer.IsValid() || peer.Port() == 0 || !peer.Addr().Is4() || peer.Addr().IsUnspecified() || peer.Addr().IsMulticast() {
		return Binding{}, errReply
	}
	b := Binding{peer: peer, valid: true}
	if _, err := rand.Read(b.nonce[:]); err != nil {
		return Binding{}, err
	}
	return b, nil
}

// Request is the RFC 8489 short Binding request; no identifiers are sent.
func (b Binding) Request() ([20]byte, error) {
	var q [20]byte
	if !b.valid {
		return q, errReply
	}
	binary.BigEndian.PutUint16(q[0:2], 1)
	binary.BigEndian.PutUint32(q[4:8], magic)
	copy(q[8:], b.nonce[:])
	return q, nil
}

// IPv4 returns the reflexive address, not the NAT port. No value on a wrong
// peer, stale nonce, malformed attribute, duplicate mapping, error, redirect,
// or unsupported form. Optional FINGERPRINT, when present, must verify and be
// last. Authenticated server profiles require a different implementation.
func (b Binding) IPv4(from netip.AddrPort, packet []byte) (netip.Addr, error) {
	var zero netip.Addr
	if !b.valid || b.peer != from || len(packet) < 20 || len(packet) > maxReply || (len(packet)-20)%4 != 0 || binary.BigEndian.Uint16(packet[:2]) != 0x0101 ||
		int(binary.BigEndian.Uint16(packet[2:4])) != len(packet)-20 || binary.BigEndian.Uint32(packet[4:8]) != magic || !bytes.Equal(packet[8:20], b.nonce[:]) {
		return zero, errReply
	}
	var result netip.Addr
	for off := 20; off < len(packet); {
		if len(packet)-off < 4 {
			return zero, errReply
		}
		kind := binary.BigEndian.Uint16(packet[off:])
		n := int(binary.BigEndian.Uint16(packet[off+2:]))
		i := off + 4
		next := i + (n+3)&^3
		if n > len(packet)-i || next > len(packet) {
			return zero, errReply
		}
		v := packet[i : i+n]
		switch kind {
		case 0x0020: // XOR-MAPPED-ADDRESS, IPv4 only.
			if result.IsValid() || n != 8 || v[1] != 1 || (binary.BigEndian.Uint16(v[2:4])^uint16(magic>>16)) == 0 {
				return zero, errReply
			}
			var ip [4]byte
			binary.BigEndian.PutUint32(ip[:], binary.BigEndian.Uint32(v[4:8])^magic)
			result = netip.AddrFrom4(ip)
		case 0x8028: // FINGERPRINT is an integrity check, not authentication.
			if n != 4 || next != len(packet) || binary.BigEndian.Uint32(v) != crc32.ChecksumIEEE(packet[:off])^0x5354554e {
				return zero, errReply
			}
		default:
			if kind < 0x8000 {
				return zero, errReply
			}
		}
		off = next
	}
	if !result.IsValid() {
		return zero, errReply
	}
	return result, nil
}
