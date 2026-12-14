package diagnose

import (
	"bytes"
	"encoding/binary"
	"errors"
	"net"
	"net/netip"
)

// 最小 DHCP 报文(RFC 2131 / 2132)编解码,与平台无关,供 Linux 模拟终端与测试里的 DHCP 服务器共用。

const (
	dhcpOpRequest     = 1
	dhcpOpReply       = 2
	dhcpHTypeEth      = 1
	dhcpHLenEth       = 6
	dhcpFlagBroadcast = 0x8000
)

// DHCP 消息类型(选项 53)。
const (
	dhcpDiscover = 1
	dhcpOffer    = 2
	dhcpRequest  = 3
	dhcpAck      = 5
	dhcpNak      = 6
	dhcpRelease  = 7
)

// DHCP 选项码。
const (
	optSubnetMask  = 1
	optRouter      = 3
	optDNS         = 6
	optRequestedIP = 50
	optLeaseTime   = 51
	optMessageType = 53
	optServerID    = 54
	optParamList   = 55
	optClientID    = 61
	optEnd         = 255
)

var dhcpMagic = []byte{99, 130, 83, 99}

// dhcpMessage 一条 DHCP 报文里我们关心的字段。
type dhcpMessage struct {
	op      byte
	xid     uint32
	flags   uint16
	ciaddr  netip.Addr
	yiaddr  netip.Addr
	siaddr  netip.Addr
	mac     net.HardwareAddr
	msgType byte
	options map[byte][]byte
}

// encode 把报文编成线上字节。
func (m dhcpMessage) encode() []byte {
	buf := make([]byte, 240)
	buf[0] = m.op
	buf[1] = dhcpHTypeEth
	buf[2] = dhcpHLenEth
	binary.BigEndian.PutUint32(buf[4:], m.xid)
	binary.BigEndian.PutUint16(buf[10:], m.flags)
	putAddr(buf[12:16], m.ciaddr)
	putAddr(buf[16:20], m.yiaddr)
	putAddr(buf[20:24], m.siaddr)
	copy(buf[28:34], macBytes(m.mac))
	copy(buf[236:240], dhcpMagic)

	opts := []byte{optMessageType, 1, m.msgType}
	// 其余选项按选项码从小到大输出,报文稳定。
	for code := byte(1); code < optEnd; code++ {
		if code == optMessageType {
			continue
		}
		if v, ok := m.options[code]; ok {
			opts = append(opts, code, byte(len(v)))
			opts = append(opts, v...)
		}
	}
	opts = append(opts, optEnd)
	return append(buf, opts...)
}

// decodeDHCP 读取一条报文;magic cookie 不对时报错。
func decodeDHCP(data []byte) (dhcpMessage, error) {
	if len(data) < 240 || !bytes.Equal(data[236:240], dhcpMagic) {
		return dhcpMessage{}, errors.New("diagnose: not a DHCP message")
	}
	m := dhcpMessage{
		op:      data[0],
		xid:     binary.BigEndian.Uint32(data[4:]),
		flags:   binary.BigEndian.Uint16(data[10:]),
		ciaddr:  addrFrom(data[12:16]),
		yiaddr:  addrFrom(data[16:20]),
		siaddr:  addrFrom(data[20:24]),
		mac:     net.HardwareAddr(append([]byte(nil), data[28:34]...)),
		options: map[byte][]byte{},
	}
	for i := 240; i < len(data); {
		code := data[i]
		if code == optEnd {
			break
		}
		if code == 0 {
			i++
			continue
		}
		if i+2 > len(data) {
			break
		}
		l := int(data[i+1])
		if i+2+l > len(data) {
			break
		}
		val := append([]byte(nil), data[i+2:i+2+l]...)
		if code == optMessageType && l == 1 {
			m.msgType = val[0]
		} else {
			m.options[code] = val
		}
		i += 2 + l
	}
	return m, nil
}

// optAddr 读取一个 4 字节 IPv4 选项。
func (m dhcpMessage) optAddr(code byte) (netip.Addr, bool) {
	v, ok := m.options[code]
	if !ok || len(v) < 4 {
		return netip.Addr{}, false
	}
	return addrFrom(v[:4]), true
}

// clientLease DHCP 入网拿到的参数;router / dns 为零值表示服务器没有下发。
type clientLease struct {
	ip       netip.Addr
	mask     int
	router   netip.Addr
	dns      netip.Addr
	serverID netip.Addr
}

// dhcpParamList 请求的参数:子网掩码、网关、DNS、租约时长。
var dhcpParamList = []byte{optSubnetMask, optRouter, optDNS, optLeaseTime}

// leaseFrom 从 OFFER / ACK 报文读出租约;没有子网掩码时按 /24。
func leaseFrom(msg dhcpMessage) clientLease {
	l := clientLease{ip: msg.yiaddr, mask: 24}
	if m, ok := msg.optAddr(optSubnetMask); ok {
		l.mask = maskBits(m)
	}
	l.router, _ = msg.optAddr(optRouter)
	l.dns, _ = msg.optAddr(optDNS)
	l.serverID, _ = msg.optAddr(optServerID)
	return l
}

// as4 返回 IPv4 的 4 字节(非 IPv4 返回全零)。
func as4(a netip.Addr) []byte {
	if !a.Is4() {
		return []byte{0, 0, 0, 0}
	}
	b := a.As4()
	return b[:]
}

func putAddr(dst []byte, a netip.Addr) {
	if a.Is4() {
		b := a.As4()
		copy(dst, b[:])
	}
}

func addrFrom(b []byte) netip.Addr {
	if len(b) < 4 {
		return netip.Addr{}
	}
	return netip.AddrFrom4([4]byte{b[0], b[1], b[2], b[3]})
}

func macBytes(mac net.HardwareAddr) []byte {
	if len(mac) >= 6 {
		return mac[:6]
	}
	out := make([]byte, 6)
	copy(out, mac)
	return out
}

// maskBits 子网掩码的前缀长度(只数开头连续的 1)。
func maskBits(a netip.Addr) int {
	if !a.Is4() {
		return 0
	}
	ones := 0
	for _, x := range a.As4() {
		for i := 7; i >= 0; i-- {
			if x&(1<<uint(i)) == 0 {
				return ones
			}
			ones++
		}
	}
	return ones
}
