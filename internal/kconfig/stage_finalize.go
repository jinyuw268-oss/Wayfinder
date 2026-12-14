package kconfig

import (
	"context"
	"slices"

	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/option"

	"wayfinder/internal/model"
)

// stageFinalize 补齐各分段可能漏填、而上游 v1.14.1 内核要求的项(StageFinalize),只填空着的项:
//
//   - route.final 为空 → TagDirect;
//   - tun 入站开了 auto_redirect 而没开 auto_route → auto_route 为 true(protocol/tun/inbound.go:前者要求后者);
//   - 有开了 auto_route、没开 auto_redirect 的 tun 入站(纯 tun),而 route.auto_detect_interface 空着 → true:
//     没有 auto_redirect 的出站标记,内核自身的出站要绑定默认网卡才不会被路由回 tun。auto_redirect 时不补:上游给
//     内核自身的出站打 output 标记、由策略路由直接查主表,再绑定默认网卡只会让它们绕开 mwan3 的多线选路
//     (internal/tproxy/doc.go;透明代理分段已按方式设置,这里只兜住没设的配置);
//   - dns.final 为空而有 DNS 服务器 → TagDNSDirect(存在时),否则第一台不是 fakeip 的服务器。上游在 final 为空时
//     把第一台服务器当默认,第一台若是 fakeip 就拒绝启动(dns/transport_manager.go:default server cannot be fakeip);
//   - route.default_domain_resolver 为空:有 TagDNSDirect 时用它;没有它而 DNS 服务器不止一台时,用第一台不经代理的
//     上游 DNS 服务器,一台都没有就报 bad_request。依据 common/dialer/dialer.go:出站(直连出站总在)要连的地址是域名、
//     自己又没写 domain_resolver 时,DNS 服务器不止一台就要求有默认值,否则报 missing-domain-resolver
//     (experimental/deprecated 里它的期限是 1.14.0,版本号正式的 1.14 内核会直接退出);只有一台时上游直接用它;
//   - 地址是域名、不经代理、没写 domain_resolver 的 DNS 服务器:上游一律拒绝(DNS 服务器拨号走 DirectResolver,
//     缺了报 missing domain resolver for domain server address)。补成一台以 IP 地址写出、不经代理的上游 DNS 服务器,
//     优先 TagDNSDirect;一台都没有就报 bad_request。
//
// 整体校验(标签唯一、引用可达)在编码之后做,见 validate.go。
type stageFinalize struct{}

func (stageFinalize) Name() string { return "kernel.finalize" }

func (stageFinalize) Stage() Stage { return StageFinalize }

func (stageFinalize) Contribute(ctx context.Context, _ *Input, cfg *Config) error {
	// 先按当前内容编码一次(含扩展字段),在 JSON 上判断,再填上游类型里的字段。
	raw, err := Marshal(ctx, cfg)
	if err != nil {
		return err
	}
	doc, err := decodeJSON(raw)
	if err != nil {
		return err
	}
	// 只改副本:各分段交来的选项可能留作下次生成再用,改了原值会让下次的输出跟着变。
	route := &option.RouteOptions{}
	if cfg.Options.Route != nil {
		*route = *cfg.Options.Route
	}
	cfg.Options.Route = route
	if cfg.Options.DNS != nil {
		dns := *cfg.Options.DNS
		cfg.Options.DNS = &dns
	}
	if route.Final == "" {
		route.Final = TagDirect
	}
	pureTun := false
	for _, in := range objectsAt(doc["inbounds"]) {
		if stringAt(in["type"]) != C.TypeTun {
			continue
		}
		redirect := in["auto_redirect"] == true
		if redirect && in["auto_route"] != true {
			if err := enableAutoRoute(cfg, stringAt(in["tag"])); err != nil {
				return err
			}
		}
		if in["auto_route"] == true && !redirect {
			pureTun = true
		}
	}
	if pureTun {
		route.AutoDetectInterface = true
	}
	servers := objectsAt(objectAt(doc["dns"])["servers"])
	if err := fillDNSFinal(cfg, servers); err != nil {
		return err
	}
	if route.DefaultDomainResolver == nil || route.DefaultDomainResolver.Server == "" {
		tag, err := defaultResolver(servers)
		if err != nil {
			return err
		}
		if tag != "" {
			r := option.DomainResolveOptions{}
			if route.DefaultDomainResolver != nil {
				r = *route.DefaultDomainResolver
			}
			r.Server = tag
			route.DefaultDomainResolver = &r
		}
	}
	return fillServerResolvers(cfg, servers)
}

// enableAutoRoute 打开标签为 tag 的 tun 入站的 auto_route(改在入站列表与选项的副本上)。
func enableAutoRoute(cfg *Config, tag string) error {
	for i, in := range cfg.Options.Inbounds {
		if in.Tag != tag || in.Type != C.TypeTun {
			continue
		}
		var opts any
		switch o := in.Options.(type) {
		case *option.TunInboundOptions:
			c := *o
			c.AutoRoute = true
			opts = &c
		case option.TunInboundOptions:
			o.AutoRoute = true
			opts = o
		default:
			continue
		}
		inbounds := slices.Clone(cfg.Options.Inbounds)
		inbounds[i].Options = opts
		cfg.Options.Inbounds = inbounds
		return nil
	}
	return model.Errorf(model.CodeInternal, "tun 入站 %q 的选项类型不认识，无法打开 auto_route", tag)
}

// fillDNSFinal dns.final 为空时补上:TagDNSDirect(存在时),否则第一台不是 fakeip 的服务器。
func fillDNSFinal(cfg *Config, servers []map[string]any) error {
	if cfg.Options.DNS == nil || cfg.Options.DNS.Final != "" || len(servers) == 0 {
		return nil
	}
	first := ""
	for _, s := range servers {
		tag := stringAt(s["tag"])
		if tag == TagDNSDirect {
			first = tag
			break
		}
		if first == "" && stringAt(s["type"]) != C.DNSTypeFakeIP {
			first = tag
		}
	}
	if first == "" {
		return model.NewError(model.CodeBadRequest, "DNS 服务器全是 FakeIP，没有可作默认的服务器")
	}
	cfg.Options.DNS.Final = first
	return nil
}

// defaultResolver 选 route.default_domain_resolver;返回空串表示不需要。
func defaultResolver(servers []map[string]any) (string, error) {
	for _, s := range servers {
		if stringAt(s["tag"]) == TagDNSDirect {
			return TagDNSDirect, nil
		}
	}
	if len(servers) < 2 {
		return "", nil
	}
	for _, s := range servers {
		if directUpstream(s) {
			return stringAt(s["tag"]), nil
		}
	}
	return "", model.NewError(model.CodeBadRequest, "DNS 服务器不止一台，但没有不经代理的上游 DNS 服务器，无法确定出站连接用哪台查询域名")
}

// directUpstream 报告 DNS 服务器是否为不经代理的上游(udp / tcp / tls / https / quic / h3,没有 detour)。
// local、dhcp 不算:路由器上的系统 DNS 是 dnsmasq,它把查询转给内核,会绕回自己。
func directUpstream(s map[string]any) bool {
	switch stringAt(s["type"]) {
	case C.DNSTypeUDP, C.DNSTypeTCP, C.DNSTypeTLS, C.DNSTypeHTTPS, C.DNSTypeQUIC, C.DNSTypeHTTP3:
		return stringAt(s["detour"]) == ""
	}
	return false
}

func hasResolver(s map[string]any) bool {
	v := s["domain_resolver"]
	if m, ok := v.(map[string]any); ok {
		v = m["server"]
	}
	return stringAt(v) != ""
}

// fillServerResolvers 给地址是域名、不经代理、没写 domain_resolver 的 DNS 服务器补上 domain_resolver。
func fillServerResolvers(cfg *Config, servers []map[string]any) error {
	for _, s := range servers {
		tag, addr := stringAt(s["tag"]), stringAt(s["server"])
		if !directUpstream(s) || addr == "" || isIPLiteral(addr) || hasResolver(s) {
			continue
		}
		boot := bootstrapServer(servers, tag)
		if boot == "" {
			return model.Errorf(model.CodeBadRequest, "DNS 服务器 %q 的地址是域名，需要另有一台以 IP 地址写出、不经代理的 DNS 服务器来查询它", tag)
		}
		if !setServerResolver(cfg, tag, boot) {
			return model.Errorf(model.CodeInternal, "DNS 服务器 %q 的选项类型不认识，无法补上 domain_resolver", tag)
		}
	}
	return nil
}

// bootstrapServer 选一台以 IP 地址写出、不经代理的上游 DNS 服务器(不是 self),优先 TagDNSDirect。
func bootstrapServer(servers []map[string]any, self string) string {
	first := ""
	for _, s := range servers {
		tag := stringAt(s["tag"])
		if tag == self || !directUpstream(s) || !isIPLiteral(stringAt(s["server"])) {
			continue
		}
		if tag == TagDNSDirect {
			return tag
		}
		if first == "" {
			first = tag
		}
	}
	return first
}

// setServerResolver 在上游的远程 DNS 服务器选项上填 domain_resolver(改在服务器列表与选项的副本上);
// 选项类型不认识时返回 false。
func setServerResolver(cfg *Config, tag, resolver string) bool {
	if cfg.Options.DNS == nil {
		return false
	}
	for i, s := range cfg.Options.DNS.Servers {
		if s.Tag != tag {
			continue
		}
		r := &option.DomainResolveOptions{Server: resolver}
		var opts any
		switch o := s.Options.(type) {
		case *option.RemoteDNSServerOptions:
			c := *o
			c.DomainResolver = r
			opts = &c
		case *option.RemoteTLSDNSServerOptions:
			c := *o
			c.DomainResolver = r
			opts = &c
		case *option.RemoteHTTPSDNSServerOptions:
			c := *o
			c.DomainResolver = r
			opts = &c
		case option.RemoteDNSServerOptions:
			o.DomainResolver = r
			opts = o
		case option.RemoteTLSDNSServerOptions:
			o.DomainResolver = r
			opts = o
		case option.RemoteHTTPSDNSServerOptions:
			o.DomainResolver = r
			opts = o
		default:
			return false
		}
		servers := slices.Clone(cfg.Options.DNS.Servers)
		servers[i].Options = opts
		cfg.Options.DNS.Servers = servers
		return true
	}
	return false
}
