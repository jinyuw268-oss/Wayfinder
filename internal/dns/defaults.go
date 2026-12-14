package dns

import (
	"slices"

	"wayfinder/internal/model"
	"wayfinder/internal/settings"
)

// 默认 FakeIP 地址段。IPv4 用基准测试保留网段 198.18.0.0/15(RFC 2544),不承载真实流量,是 FakeIP 的惯用取值;
// IPv6 用 fc00::/18,落在本地唯一地址空间且与 OpenWrt 局域网常用的 fd00::/8 不重叠。
const (
	defaultFakeIPv4 = "198.18.0.0/15"
	defaultFakeIPv6 = "fc00::/18"
)

// applyDefaults 填入面向中国大陆旁路由的 DNS 出厂默认值,取值理由见 doc.go「默认值」一节。
// 节点组的默认值先于本函数执行(settings.AllSections 里 groups 在 dns 之前),所以能从 doc.Groups 取默认组。
func applyDefaults(doc *settings.Document) {
	doc.DNS = settings.DNS{
		DirectServers: []settings.DNSServer{
			{Address: "223.5.5.5"},
			{Address: "119.29.29.29"},
		},
		ProxyServers: []settings.DNSServer{
			{Address: "https://8.8.8.8/dns-query", Exit: firstProxyGroup(doc.Groups)},
		},
		NodeServers: []settings.DNSServer{},
		FakeIP: settings.FakeIP{
			Enabled:    true,
			Inet4Range: defaultFakeIPv4,
		},
		Hijack:       true,
		Strategy:     "prefer_ipv4",
		DirectAnswer: false,
	}
}

// firstProxyGroup 首个代理组:首个自动择优(urltest)组,没有则首个组;一个组都没有时为 nil。
// 它既是代理 DNS 出口的默认值,也是出口留空时生成配置所用的出口(见 proxyDetour)。
func firstProxyGroup(groups []model.Group) *model.ExitRef {
	if len(groups) == 0 {
		return nil
	}
	idx := slices.IndexFunc(groups, func(g model.Group) bool { return g.Type == model.GroupURLTest })
	if idx < 0 {
		idx = 0
	}
	return &model.ExitRef{Kind: model.RefGroup, ID: groups[idx].ID}
}
