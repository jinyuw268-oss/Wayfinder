// Package wfconntrack 清理 tun 留在连接跟踪表里的记录(本仓库的内核扩展)。
//
// auto_redirect 让一条连接的首包进 tun 之后,连接跟踪记下 tun 的输入标记,这条连接后面的包都按这个标记进 tun,
// 不再看入口名单;UDP 保活的连接永不过期。所以名单换了、内核重启了、面板里关掉了,这类连接仍会回到 tun。
// tun 入站在装 auto_redirect 规则之前删掉带输入标记的记录,内核管理接口关闭连接时先删掉它原方向的记录。
package wfconntrack

import "net/netip"

// 连接跟踪里的传输层协议号。
const (
	ProtocolTCP uint8 = 6
	ProtocolUDP uint8 = 17
)

// Flow 是一条连接原方向的五元组:Source 是发起方,Destination 是发起方当初连接的地址
// (FakeIP 找回域名之前的占位地址、路由改写目标之前的地址)。
type Flow struct {
	Protocol    uint8
	Source      netip.AddrPort
	Destination netip.AddrPort
}

// matches 判断一条连接跟踪记录的原方向是否就是这条连接(IPv4 映射到 IPv6 的地址按 IPv4 比较)。
func (f Flow) matches(protocol uint8, source, destination netip.AddrPort) bool {
	return protocol == f.Protocol &&
		unmapAddrPort(source) == unmapAddrPort(f.Source) &&
		unmapAddrPort(destination) == unmapAddrPort(f.Destination)
}

func unmapAddrPort(addrPort netip.AddrPort) netip.AddrPort {
	return netip.AddrPortFrom(addrPort.Addr().Unmap(), addrPort.Port())
}
