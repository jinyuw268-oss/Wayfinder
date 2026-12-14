package dns

import (
	"fmt"
	"net/netip"
	"slices"
	"strings"

	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/option"

	"wayfinder/internal/kconfig"
	"wayfinder/internal/model"
	"wayfinder/internal/ports"
	"wayfinder/internal/settings"
)

// maxServersPerClass 每类上游最多几个。多上游会按并发方式展开成多条规则(见 doc.go),数量要有上限。
const maxServersPerClass = 8

// serverClass 一类 DNS 上游。
type serverClass int

const (
	classDirect serverClass = iota
	classProxy
	classNode
)

// field 该类在 settings.DNS 里的 JSON 字段名。
func (c serverClass) field() string {
	switch c {
	case classProxy:
		return "proxyServers"
	case classNode:
		return "nodeServers"
	default:
		return "directServers"
	}
}

// baseTag 该类首个上游的内核标签;第 2 个起加 kconfig.PrefixDNSAlt 与序号。
func (c serverClass) baseTag() string {
	switch c {
	case classProxy:
		return kconfig.TagDNSProxy
	case classNode:
		return kconfig.TagDNSNode
	default:
		return kconfig.TagDNSDirect
	}
}

// serverTag 该类第 i 个上游的内核标签,如 dns-direct、dns-direct__alt1。
func (c serverClass) serverTag(i int) string {
	if i == 0 {
		return c.baseTag()
	}
	return fmt.Sprintf("%s%s%d", c.baseTag(), kconfig.PrefixDNSAlt, i)
}

// parsedServer 拆分后的一个上游。
type parsedServer struct {
	field string
	addr  serverAddr
	exit  *model.ExitRef
}

// upstreamSet 三类上游。
type upstreamSet struct {
	direct, proxy, node []parsedServer
}

func (u upstreamSet) of(c serverClass) []parsedServer {
	switch c {
	case classProxy:
		return u.proxy
	case classNode:
		return u.node
	default:
		return u.direct
	}
}

// parseUpstreams 拆分三类上游并核对写法、出口是否允许、是否重复,以及域名写的上游有没有可用的引导 DNS。
// 不核对出口引用的对象是否存在:保存时由 checkDNS 核对;生成时对象已不存在的经拒绝出站(见 proxyDetour)。
func parseUpstreams(d settings.DNS, kernelDNSPort int) (upstreamSet, error) {
	var u upstreamSet
	var err error
	if u.direct, err = parseClass(classDirect, d.DirectServers, kernelDNSPort); err != nil {
		return u, err
	}
	if u.proxy, err = parseClass(classProxy, d.ProxyServers, kernelDNSPort); err != nil {
		return u, err
	}
	if u.node, err = parseClass(classNode, d.NodeServers, kernelDNSPort); err != nil {
		return u, err
	}
	if len(u.direct) == 0 {
		return u, badField("directServers", "至少需要一个直连 DNS")
	}
	if len(u.proxy) == 0 {
		return u, badField("proxyServers", "至少需要一个代理 DNS")
	}
	if bootstrapIndex(u.direct) < 0 {
		for _, c := range []serverClass{classDirect, classProxy, classNode} {
			for _, s := range u.of(c) {
				if s.addr.hostIsDomain() && (c != classProxy || s.exit == nil) {
					return u, badField(s.field+".address",
						"用域名写的上游在不经出口时要先查询它的地址，直连 DNS 里至少要有一个用 IP 写的服务器（或 dhcp:// / local）")
				}
			}
		}
	}
	return u, nil
}

func parseClass(c serverClass, list []settings.DNSServer, kernelDNSPort int) ([]parsedServer, error) {
	if len(list) > maxServersPerClass {
		return nil, badField(c.field(), fmt.Sprintf("最多 %d 个", maxServersPerClass))
	}
	out := make([]parsedServer, 0, len(list))
	for i, s := range list {
		field := fmt.Sprintf("%s[%d]", c.field(), i)
		addr, err := parseServerAddress(s.Address)
		if err != nil {
			return nil, badField(field+".address", err)
		}
		if err := checkClassAddress(c, addr, kernelDNSPort); err != nil {
			return nil, badField(field+".address", err)
		}
		if s.Exit != nil {
			if c != classProxy {
				return nil, badField(field+".exit", "直连 DNS 与节点专用 DNS 不经出口，不能设出口")
			}
			switch s.Exit.Kind {
			case model.RefNode, model.RefGroup, model.RefChain:
				if s.Exit.ID == "" {
					return nil, badField(field+".exit.id", "缺少引用对象的 id")
				}
			default:
				return nil, badField(field+".exit.kind", "代理 DNS 的出口只能是节点、节点组或链式代理（直连的上游请写进直连 DNS）")
			}
		}
		for j, prev := range out {
			if prev.addr == addr {
				return nil, badField(field+".address", fmt.Sprintf("与 %s[%d] 重复", c.field(), j))
			}
		}
		out = append(out, parsedServer{field: field, addr: addr, exit: s.Exit})
	}
	return out, nil
}

// checkClassAddress 按上游的类别核对地址:dhcp / local 只能用于直连 DNS;代理 DNS 在出口的远端查询,
// 不能是本机或局域网地址;直连与节点专用 DNS 不能指向内核自己的 DNS 入站(会形成回环)。
func checkClassAddress(c serverClass, a serverAddr, kernelDNSPort int) error {
	if c != classDirect && (a.Type == C.DNSTypeDHCP || a.Type == C.DNSTypeLocal) {
		return fmt.Errorf("%s 只能用于直连 DNS", a.Type)
	}
	ip := a.ip()
	if !ip.IsValid() {
		return nil
	}
	if c == classProxy {
		if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() {
			return fmt.Errorf("代理 DNS 经出口在远端查询，不能用本机或局域网地址 %s", a.Host)
		}
		return nil
	}
	if ip.IsLoopback() && kernelDNSPort > 0 && int(a.effectivePort()) == kernelDNSPort &&
		(a.Type == C.DNSTypeUDP || a.Type == C.DNSTypeTCP) {
		return fmt.Errorf("%s:%d 是内核自己的 DNS 入站，会形成回环", a.Host, kernelDNSPort)
	}
	return nil
}

// bootstrapIndex 返回查询域名写的上游地址时用的直连 DNS:首个用 IP 写的直连 DNS,
// 没有时取首个 dhcp / local;都没有返回 -1。
func bootstrapIndex(direct []parsedServer) int {
	for i, s := range direct {
		if s.addr.ip().IsValid() {
			return i
		}
	}
	for i, s := range direct {
		if s.addr.Type == C.DNSTypeDHCP || s.addr.Type == C.DNSTypeLocal {
			return i
		}
	}
	return -1
}

// checkDNS 保存前核对整份 DNS 设置。doc 为当前设置(核对出口引用、TUN 地址、透明代理的方式与 IPv6 开关、
// 目标分流的入口模式、内核 DNS 入站端口);nodes 为当前节点,只有代理 DNS 引用了节点时才需要。
func checkDNS(d settings.DNS, doc *settings.Document, nodes []ports.NodeDefinition) error {
	u, err := parseUpstreams(d, doc.Kernel.DNSInboundPort)
	if err != nil {
		return err
	}
	for _, s := range u.proxy {
		if s.exit != nil {
			if err := checkExitRef(s.field+".exit", *s.exit, doc, nodes); err != nil {
				return err
			}
		}
	}
	if _, _, err := parseFakeIP(d.FakeIP, doc.TProxy.Tun); err != nil {
		return err
	}
	if _, err := parseRewrites(d.Rewrites); err != nil {
		return err
	}
	// 入口白名单只让进内核集合里的地址进内核,按域名走代理的网站要拿到 FakeIP 地址才会落进去(见 routing 的 doc.go);
	// routing 保存入口白名单时要求 FakeIP 开着,这里对称地不让在入口白名单下关掉它。
	if !d.FakeIP.Enabled && doc.TProxy.Mode != model.TProxyOff && doc.Routing.EntryMode == model.EntryWhitelist {
		return badField("fakeip.enabled",
			"目标分流的入口模式是白名单，透明代理开着时不能关闭 FakeIP（按域名走代理的网站会拿到真实地址，在入口被放行、不进内核）；请先把入口模式改成黑名单")
	}
	// 同理要求 DNS 劫持开着:关闭劫持时终端的 DNS 查询照常由 dnsmasq 回答、不进内核,拿不到 FakeIP 地址(见 doc.go)。
	if !d.Hijack && doc.TProxy.Mode != model.TProxyOff && doc.Routing.EntryMode == model.EntryWhitelist {
		return badField("hijack",
			"目标分流的入口模式是白名单，透明代理开着时不能关闭 DNS 劫持（终端的 DNS 查询不进内核、拿不到 FakeIP 地址，按域名走代理的网站在入口被放行、不进内核）；请先把入口模式改成黑名单")
	}
	return checkStrategy(d.Strategy, doc.TProxy)
}

// referencesNode 报告代理 DNS 是否有以节点为出口的(保存前据此决定要不要取节点列表)。
func referencesNode(d settings.DNS) bool {
	return slices.ContainsFunc(d.ProxyServers, func(s settings.DNSServer) bool {
		return s.Exit != nil && s.Exit.Kind == model.RefNode
	})
}

func checkExitRef(field string, ref model.ExitRef, doc *settings.Document, nodes []ports.NodeDefinition) error {
	switch ref.Kind {
	case model.RefGroup:
		if slices.ContainsFunc(doc.Groups, func(g model.Group) bool { return g.ID == ref.ID }) {
			return nil
		}
		return badField(field, "引用的节点组不存在："+ref.ID)
	case model.RefChain:
		i := slices.IndexFunc(doc.Chains, func(c model.Chain) bool { return c.ID == ref.ID })
		if i < 0 {
			return badField(field, "引用的链式代理不存在："+ref.ID)
		}
		if !doc.Chains[i].Enabled {
			return badField(field, "引用的链式代理已停用："+doc.Chains[i].Name)
		}
		return nil
	case model.RefNode:
		if slices.ContainsFunc(nodes, func(n ports.NodeDefinition) bool { return n.Node.ID == ref.ID }) {
			return nil
		}
		return badField(field, "引用的节点不存在："+ref.ID)
	}
	return badField(field+".kind", "代理 DNS 的出口只能是节点、节点组或链式代理")
}

// fakeIPv4Conflicts / fakeIPv6Conflicts FakeIP 地址段不能碰的范围:局域网常用私有段、运营商级 NAT、
// 回环、链路本地、组播与保留段;IPv6 另加全局单播(真实地址)与本地唯一地址 fd00::/8(OpenWrt 局域网前缀)。
var (
	fakeIPv4Conflicts = mustPrefixes("0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8",
		"169.254.0.0/16", "172.16.0.0/12", "192.168.0.0/16", "224.0.0.0/4", "240.0.0.0/4")
	fakeIPv6Conflicts = mustPrefixes("::/8", "2000::/3", "fd00::/8", "fe80::/10", "ff00::/8")
)

func mustPrefixes(list ...string) []netip.Prefix {
	out := make([]netip.Prefix, len(list))
	for i, s := range list {
		out[i] = netip.MustParsePrefix(s)
	}
	return out
}

// parseFakeIP 核对并换算 FakeIP 地址段;未填写的段返回零值。开启时必须有 IPv4 段。FakeIP 关着时不核对留着的旧地址段,
// 返回零值:它们不生效,不该挡住保存(如 TUN 地址与它重叠)与生成(如恢复备份带进来的坏地址段),开启时再核对。
func parseFakeIP(f settings.FakeIP, tun settings.TunParams) (v4, v6 netip.Prefix, err error) {
	if !f.Enabled {
		return v4, v6, nil
	}
	if f.Inet4Range == "" {
		return v4, v6, badField("fakeip.inet4Range", "开启 FakeIP 时必须填写 IPv4 地址段")
	}
	if f.Inet4Range != "" {
		if v4, err = parseFakeRange("fakeip.inet4Range", f.Inet4Range, false, tun.Inet4Address); err != nil {
			return v4, v6, err
		}
	}
	if f.Inet6Range != "" {
		if v6, err = parseFakeRange("fakeip.inet6Range", f.Inet6Range, true, tun.Inet6Address); err != nil {
			return v4, v6, err
		}
	}
	return v4, v6, nil
}

func parseFakeRange(field, s string, v6 bool, tunAddress string) (netip.Prefix, error) {
	p, err := netip.ParsePrefix(s)
	if err != nil {
		return p, badField(field, fmt.Sprintf("%q 不是合法的地址段（如 198.18.0.0/15）", s))
	}
	family, minBits, maxBits, conflicts := "IPv4", 8, 24, fakeIPv4Conflicts
	if v6 {
		family, minBits, maxBits, conflicts = "IPv6", 8, 120, fakeIPv6Conflicts
	}
	switch {
	case p.Addr().Is6() != v6 || p.Addr().Is4In6():
		return p, badField(field, fmt.Sprintf("须是 %s 地址段", family))
	case p != p.Masked():
		return p, badField(field, fmt.Sprintf("须写成网络地址，如 %s", p.Masked()))
	case p.Bits() < minBits || p.Bits() > maxBits:
		return p, badField(field, fmt.Sprintf("前缀长度须在 /%d 到 /%d 之间", minBits, maxBits))
	}
	for _, c := range conflicts {
		if p.Overlaps(c) {
			return p, badField(field, fmt.Sprintf("与 %s 重叠（局域网、回环、组播或保留地址），请换一个段，如 %s", c, defaultFakeRange(v6)))
		}
	}
	if tun, err := netip.ParsePrefix(tunAddress); err == nil && p.Overlaps(tun.Masked()) {
		return p, badField(field, fmt.Sprintf("与透明代理 TUN 网卡地址 %s 重叠", tunAddress))
	}
	return p, nil
}

func defaultFakeRange(v6 bool) string {
	if v6 {
		return defaultFakeIPv6
	}
	return defaultFakeIPv4
}

// strategies settings.DNS.Strategy 的取值。
var strategies = map[string]option.DomainStrategy{
	"prefer_ipv4": option.DomainStrategy(C.DomainStrategyPreferIPv4),
	"prefer_ipv6": option.DomainStrategy(C.DomainStrategyPreferIPv6),
	"ipv4_only":   option.DomainStrategy(C.DomainStrategyIPv4Only),
	"ipv6_only":   option.DomainStrategy(C.DomainStrategyIPv6Only),
}

// parseStrategy 换算设置里的查询策略。
func parseStrategy(s string) (option.DomainStrategy, error) {
	v, ok := strategies[s]
	if !ok {
		names := make([]string, 0, len(strategies))
		for k := range strategies {
			names = append(names, k)
		}
		slices.Sort(names)
		return 0, badField("strategy", fmt.Sprintf("须为 %s 之一", strings.Join(names, " / ")))
	}
	return v, nil
}

// ipv4Only 透明代理开着却不接管 IPv6 时,DNS 一律只回 IPv4(理由见 doc.go)。
func ipv4Only(tp settings.TProxy) bool {
	return tp.Mode != model.TProxyOff && !tp.IPv6
}

// checkStrategy 保存时核对查询策略:取值合法;透明代理不接管 IPv6 时不接受 ipv6_only(生成时会收成 ipv4_only,
// 与用户的选择矛盾,保存时就说清楚)。
func checkStrategy(s string, tp settings.TProxy) error {
	if _, err := parseStrategy(s); err != nil {
		return err
	}
	if ipv4Only(tp) && s == "ipv6_only" {
		return badField("strategy", "透明代理没有开启 IPv6，不能只取 IPv6")
	}
	return nil
}

// effectiveStrategy 生成配置时的 dns.strategy:透明代理不接管 IPv6 时为 ipv4_only,否则为设置里的取值。
// 保存 DNS 之后才关掉透明代理 IPv6 的,这里同样收成 ipv4_only,不让整份配置因此生成失败。
func effectiveStrategy(s string, tp settings.TProxy) (option.DomainStrategy, error) {
	v, err := parseStrategy(s)
	if err != nil {
		return 0, err
	}
	if ipv4Only(tp) {
		return option.DomainStrategy(C.DomainStrategyIPv4Only), nil
	}
	return v, nil
}

// badField bad_request:消息为「字段:原因」,detail 为 model.FieldDetail(出错字段的 JSON 路径;routing、tproxy 同一写法)。
func badField(field string, msg any) *model.Error {
	return model.Errorf(model.CodeBadRequest, "%s:%v", field, msg).WithDetail(model.FieldDetail{Field: field})
}
