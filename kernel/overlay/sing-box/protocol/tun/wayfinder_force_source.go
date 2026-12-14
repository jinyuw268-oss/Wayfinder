package tun

import (
	"net"
	"net/netip"

	"github.com/sagernet/sing-box/option"
	E "github.com/sagernet/sing/common/exceptions"
)

// wayfinderForceOptions 读取 tun 的 force_mac_address 与 force_source_address。
// 没写时两个结果都是空的,调用方不把字段交给 tun。网卡地址必须是 6 字节;来源前缀按网络地址对齐。
func wayfinderForceOptions(options option.TunInboundOptions) ([]net.HardwareAddr, []netip.Prefix, error) {
	var macs []net.HardwareAddr
	for i, macString := range options.ForceMACAddress {
		mac, err := net.ParseMAC(macString)
		if err != nil || len(mac) != 6 {
			if err == nil {
				err = E.New("want a 6-byte address")
			}
			return nil, nil, E.Cause(err, "parse force_mac_address[", i, "]")
		}
		macs = append(macs, mac)
	}
	var sources []netip.Prefix
	for _, prefix := range options.ForceSourceAddress {
		if !prefix.IsValid() {
			return nil, nil, E.New("force_source_address is empty")
		}
		sources = append(sources, prefix.Masked())
	}
	return macs, sources, nil
}
