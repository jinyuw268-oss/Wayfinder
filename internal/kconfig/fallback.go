package kconfig

import (
	"context"
	"net"
	"net/netip"
	"strconv"
	"strings"

	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing/common/json/badoption"

	"wayfinder/internal/model"
	"wayfinder/internal/settings"
)

// fallbackDNSServer 兜底配置的默认上游:设置里没有可用的直连 DNS 时用它。
const fallbackDNSServer = "223.5.5.5"

// Fallback 直连兜底配置,部署失败时使用,保证不断网:不接管任何流量(没有 tun),DNS 入站照常应答,
// 面板仍能连内核管理接口。不经过任何分段,自成一份:
//
//   - log 同正常配置;级别不认识时按 warn,兜底配置不因此失败;出站只有直连与拒绝;
//   - 入站:dns-in(direct,127.0.0.1:DNSInboundPort)、local-in(mixed,127.0.0.1:LocalInboundPort),与正常配置一样
//     只听回环:dnsmasq 经回环转发查询;兜底时没有 tun 也没有劫持,不必在局域网上开一个能递归查询的 DNS 端口;
//   - DNS:上游取 DirectServers,按 settings.DNSServer 的地址写法换算成 udp / tcp / tls / https / quic / h3 服务器;
//     local 与 dhcp:// 跳过(路由器上的系统 DNS 是 dnsmasq,它把查询转给内核,会绕回自己),写错的地址也跳过;
//     一台可用的都没有时用 223.5.5.5。第一台为 dns-direct、其余为 dns-direct__alt1…,dns.final 为 dns-direct;
//     地址是域名的服务器经第一台以 IP 写出的服务器查询自己的地址,没有这样的服务器时追加一台 223.5.5.5;
//     查询策略沿用设置(取值合法时);
//   - route:{inbound: dns-in, action: hijack-dns},final 为直连,default_domain_resolver 为 dns-direct;
//   - experimental:clash_api 与正常配置相同;不开 cache_file(不动正常配置的缓存文件)。
//
// 管理接口地址或入站端口不合法、端口重复时返回 bad_request。
func (g *Generator) Fallback(ctx context.Context, doc *settings.Document) ([]byte, error) {
	if doc == nil {
		return nil, model.NewError(model.CodeInternal, "设置快照为空")
	}
	k := doc.Kernel
	api, err := clashAPI(k)
	if err != nil {
		return nil, err
	}
	dnsPort, localPort, err := fallbackPorts(k)
	if err != nil {
		return nil, err
	}
	level, err := logLevel(k.LogLevel)
	if err != nil {
		level = defaultLogLevel
	}
	cfg := New()
	cfg.Options.Log = &option.LogOptions{Level: level}
	cfg.Options.Outbounds = baseOutbounds()
	loopback := netip.AddrFrom4([4]byte{127, 0, 0, 1})
	cfg.Options.Inbounds = []option.Inbound{
		{Type: C.TypeDirect, Tag: TagInboundDNS, Options: &option.DirectInboundOptions{
			ListenOptions: listenOn(loopback, dnsPort),
		}},
		{Type: C.TypeMixed, Tag: TagInboundLocal, Options: &option.HTTPMixedInboundOptions{
			ListenOptions: listenOn(loopback, localPort),
		}},
	}
	cfg.Options.DNS = fallbackDNS(doc.DNS)
	cfg.Options.Route = &option.RouteOptions{
		Rules: []option.Rule{{
			Type: C.RuleTypeDefault,
			DefaultOptions: option.DefaultRule{
				RawDefaultRule: option.RawDefaultRule{Inbound: badoption.Listable[string]{TagInboundDNS}},
				RuleAction:     option.RuleAction{Action: C.RuleActionTypeHijackDNS},
			},
		}},
		Final:                 TagDirect,
		DefaultDomainResolver: &option.DomainResolveOptions{Server: TagDNSDirect},
	}
	cfg.Options.Experimental = &option.ExperimentalOptions{ClashAPI: api}
	return finish(ctx, cfg, false, nil)
}

// fallbackPorts 兜底配置的 DNS 入站与回环入站端口:须在 1–65535 内,且与管理接口端口互不相同
// (与内核设置的保存校验一致;dns-in 与 local-in 都听 127.0.0.1,同号端口必然冲突)。
func fallbackPorts(k settings.Kernel) (dnsPort, localPort uint16, err error) {
	if k.DNSInboundPort < 1 || k.DNSInboundPort > 65535 {
		return 0, 0, model.Errorf(model.CodeBadRequest, "内核 DNS 入站端口不合法：%d", k.DNSInboundPort)
	}
	if k.LocalInboundPort < 1 || k.LocalInboundPort > 65535 {
		return 0, 0, model.Errorf(model.CodeBadRequest, "内核回环入站端口不合法：%d", k.LocalInboundPort)
	}
	apiPort, _ := listenPort(k.ClashAPIListen)
	if k.DNSInboundPort == k.LocalInboundPort || k.DNSInboundPort == apiPort || k.LocalInboundPort == apiPort {
		return 0, 0, model.Errorf(model.CodeBadRequest, "内核 DNS 入站端口 %d、回环入站端口 %d、管理接口端口 %d 不能相同",
			k.DNSInboundPort, k.LocalInboundPort, apiPort)
	}
	return uint16(k.DNSInboundPort), uint16(k.LocalInboundPort), nil
}

func listenOn(addr netip.Addr, port uint16) option.ListenOptions {
	listen := badoption.Addr(addr)
	return option.ListenOptions{Listen: &listen, ListenPort: port}
}

// fallbackDNS 兜底配置的 DNS 部分。
func fallbackDNS(d settings.DNS) *option.DNSOptions {
	var ups []dnsUpstream
	for _, s := range d.DirectServers {
		if u, ok := upstreamOf(s.Address); ok {
			ups = append(ups, u)
		}
	}
	if len(ups) == 0 {
		ups = []dnsUpstream{{typ: C.DNSTypeUDP, host: fallbackDNSServer}}
	}
	boot, needBoot := -1, false
	for i, u := range ups {
		if !isIPLiteral(u.host) {
			needBoot = true
		} else if boot < 0 {
			boot = i
		}
	}
	if needBoot && boot < 0 {
		ups = append(ups, dnsUpstream{typ: C.DNSTypeUDP, host: fallbackDNSServer})
		boot = len(ups) - 1
	}
	servers := make([]option.DNSServerOptions, 0, len(ups))
	for i, u := range ups {
		resolver := ""
		if !isIPLiteral(u.host) {
			resolver = fallbackDNSTag(boot)
		}
		servers = append(servers, u.server(fallbackDNSTag(i), resolver))
	}
	out := &option.DNSOptions{RawDNSOptions: option.RawDNSOptions{Servers: servers, Final: TagDNSDirect}}
	if s, ok := domainStrategy(d.Strategy); ok {
		out.Strategy = s
	}
	return out
}

func fallbackDNSTag(i int) string {
	if i == 0 {
		return TagDNSDirect
	}
	return TagDNSDirect + PrefixDNSAlt + strconv.Itoa(i)
}

func domainStrategy(s string) (option.DomainStrategy, bool) {
	switch s {
	case "prefer_ipv4":
		return option.DomainStrategy(C.DomainStrategyPreferIPv4), true
	case "prefer_ipv6":
		return option.DomainStrategy(C.DomainStrategyPreferIPv6), true
	case "ipv4_only":
		return option.DomainStrategy(C.DomainStrategyIPv4Only), true
	case "ipv6_only":
		return option.DomainStrategy(C.DomainStrategyIPv6Only), true
	}
	return 0, false
}

// dnsUpstream 一个上游 DNS 地址换算出的服务器类型、主机、端口(0 为该类型的默认端口)与路径(https / h3)。
type dnsUpstream struct {
	typ  string
	host string
	port uint16
	path string
}

// upstreamOf 按 settings.DNSServer 的地址写法换算:"223.5.5.5"、"223.5.5.5:53"、"udp://…"、"tcp://1.1.1.1"、
// "tls://dns.google"、"https://1.1.1.1/dns-query"、"quic://…"、"h3://dns.google/dns-query";主机可带端口,
// IPv6 带端口时写在方括号里。local、dhcp:// 与写错的地址返回 false。
func upstreamOf(addr string) (dnsUpstream, bool) {
	addr = strings.TrimSpace(addr)
	if addr == "" || strings.EqualFold(addr, "local") {
		return dnsUpstream{}, false
	}
	typ, rest, found := strings.Cut(addr, "://")
	if !found {
		typ, rest = C.DNSTypeUDP, addr
	}
	typ = strings.ToLower(typ)
	withPath := false
	switch typ {
	case C.DNSTypeUDP, C.DNSTypeTCP, C.DNSTypeTLS, C.DNSTypeQUIC:
	case C.DNSTypeHTTPS, C.DNSTypeHTTP3:
		withPath = true
	default:
		return dnsUpstream{}, false
	}
	hostport, path, hasPath := strings.Cut(rest, "/")
	if hasPath {
		if !withPath && path != "" {
			return dnsUpstream{}, false
		}
		if path != "" {
			path = "/" + path
		}
	}
	host, port, ok := splitDNSHost(hostport)
	if !ok {
		return dnsUpstream{}, false
	}
	return dnsUpstream{typ: typ, host: host, port: port, path: path}, true
}

// splitDNSHost 拆出主机与端口:裸 IPv4 / IPv6、方括号里的 IPv6、主机:端口、域名。
func splitDNSHost(s string) (string, uint16, bool) {
	if s == "" {
		return "", 0, false
	}
	if ip, err := netip.ParseAddr(strings.TrimSuffix(strings.TrimPrefix(s, "["), "]")); err == nil {
		return ip.String(), 0, true
	}
	if host, port, err := net.SplitHostPort(s); err == nil {
		p, err := strconv.Atoi(port)
		if err != nil || p < 1 || p > 65535 || !validDNSHost(host) {
			return "", 0, false
		}
		if ip, err := netip.ParseAddr(host); err == nil {
			host = ip.String()
		}
		return host, uint16(p), true
	}
	if !validDNSHost(s) {
		return "", 0, false
	}
	return s, 0, true
}

// validDNSHost 主机名只许字母、数字、点、连字符与下划线;IP 地址另行认可。
func validDNSHost(s string) bool {
	if s == "" {
		return false
	}
	if _, err := netip.ParseAddr(s); err == nil {
		return true
	}
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '-', r == '_':
		default:
			return false
		}
	}
	return true
}

// server 换算成上游的 DNS 服务器选项;resolver 不为空时写进 domain_resolver。
func (u dnsUpstream) server(tag, resolver string) option.DNSServerOptions {
	remote := option.RemoteDNSServerOptions{
		DNSServerAddressOptions: option.DNSServerAddressOptions{Server: u.host, ServerPort: u.port},
	}
	if resolver != "" {
		remote.DomainResolver = &option.DomainResolveOptions{Server: resolver}
	}
	var opts any
	switch u.typ {
	case C.DNSTypeUDP, C.DNSTypeTCP:
		opts = &remote
	case C.DNSTypeTLS, C.DNSTypeQUIC:
		opts = &option.RemoteTLSDNSServerOptions{RemoteDNSServerOptions: remote}
	default:
		opts = &option.RemoteHTTPSDNSServerOptions{
			RemoteTLSDNSServerOptions: option.RemoteTLSDNSServerOptions{RemoteDNSServerOptions: remote},
			Path:                      u.path,
		}
	}
	return option.DNSServerOptions{Type: u.typ, Tag: tag, Options: opts}
}
