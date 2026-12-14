package tproxy

import (
	"wayfinder/internal/model"
	"wayfinder/internal/settings"
)

// 出厂默认值,取值理由见 doc.go「默认值」一节。
const (
	defaultInterfaceName = "wayfinder0"
	defaultInet4Address  = "172.31.254.1/30"
	defaultInet6Address  = "fdfe:dcba:9876::1/126"
	defaultMTU           = 9000
	defaultStack         = "system"
	defaultUDPTimeoutSec = 300
)

func defaultTProxy() settings.TProxy {
	return settings.TProxy{
		Mode:       model.TProxyAutoRedirect,
		PortFilter: settings.PortFilter{Mode: settings.PortsAll},
		BlockQUIC:  true,
		IPv6:       false,
		Tun: settings.TunParams{
			InterfaceName: defaultInterfaceName,
			MTU:           defaultMTU,
			Stack:         defaultStack,
			Inet4Address:  defaultInet4Address,
			Inet6Address:  defaultInet6Address,
			UDPTimeoutSec: defaultUDPTimeoutSec,
			StrictRoute:   false,
		},
	}
}

func init() {
	settings.RegisterDefaults(settings.SectionTProxy, func(doc *settings.Document) {
		doc.TProxy = defaultTProxy()
	})
}
