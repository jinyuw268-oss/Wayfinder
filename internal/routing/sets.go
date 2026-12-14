package routing

import (
	"context"
	"net/netip"
	"net/url"
	"slices"
	"strings"

	"wayfinder/internal/kconfig"
	"wayfinder/internal/model"
)

// bypassReservedPrefixes 私有与保留地址段:透明代理入口默认放行、不进内核,私有直连规则也按它直连
// (见 privateDirectCIDRs)。内核 ip_is_private 认作私有的地址(私有、回环、链路本地、组播、未指定地址)都在里面,
// 另有内核不算私有的「本网络」0.0.0.0/8、运营商级 NAT 与 Tailscale 等使用的 100.64.0.0/10、IETF 协议分配
// 192.0.0.0/24、保留段与广播 240.0.0.0/4。
// 与 FakeIP 地址池或走代理 / 拒绝的自定义 IP 段重叠的部分会被扣掉(见 buildLocalSets),
// 例如 IPv6 FakeIP 常用的 fc00::/18 落在 fc00::/7 里,必须进内核才能换回真实目标。
var bypassReservedPrefixes = parsePrefixes(
	"0.0.0.0/8", "10.0.0.0/8", "100.64.0.0/10", "127.0.0.0/8", "169.254.0.0/16",
	"172.16.0.0/12", "192.0.0.0/24", "192.168.0.0/16", "224.0.0.0/4", "240.0.0.0/4",
	"::/128", "::1/128", "fc00::/7", "fe80::/10", "ff00::/8",
)

// privateDirectCIDRs 私有直连规则的目标段:bypassReservedPrefixes 扣掉必须进内核的段(FakeIP 地址池、走代理 / 拒绝的
// 自定义 IP 段),与入口旁路 local-bypass 的扣法相同。auto_redirect 下这些目标在入口就被旁路;纯 tun 或降级(没有入口
// 旁路)时它们同样直连,不会落到兜底的代理出口。不用内核的 ip_is_private:它无条件命中全部私有段,用户在私有段里写的
// 「走代理」「拒绝」自定义 IP 条目(如公司内网经某个节点)就永远轮不到;扣掉之后这些段照常按条目分流。
func privateDirectCIDRs(local LocalSets) []netip.Prefix {
	return subtractAll(bypassReservedPrefixes, local.KernelCIDRs)
}

// subtractAll 返回 list 里的段逐个去掉 cut 里每一段之后剩下的段(按原顺序)。
func subtractAll(list, cut []netip.Prefix) []netip.Prefix {
	out := slices.Clone(list)
	for _, k := range cut {
		var rest []netip.Prefix
		for _, p := range out {
			rest = append(rest, subtractPrefix(p, k)...)
		}
		out = rest
	}
	return out
}

func parsePrefixes(cidrs ...string) []netip.Prefix {
	out := make([]netip.Prefix, 0, len(cidrs))
	for _, s := range cidrs {
		out = append(out, netip.MustParsePrefix(s))
	}
	return out
}

// buildLocalSets 按设置与当前节点算出本地规则集内容(见 shared.go 的 LocalSets)。
func buildLocalSets(ctx context.Context, in *kconfig.Input) (LocalSets, error) {
	doc := in.Settings
	r := doc.Routing
	var s LocalSets

	domainSeen := map[string]bool{}
	directSeen := map[netip.Prefix]bool{}
	addDirectDomain := func(host string) {
		if d, ok := normalizeDomain(host); ok && !domainSeen[d] {
			domainSeen[d] = true
			s.DirectDomains = append(s.DirectDomains, d)
		}
	}
	addDirectHost := func(host string) {
		host = strings.TrimSpace(host)
		if host == "" {
			return
		}
		if a, err := netip.ParseAddr(host); err == nil {
			p := netip.PrefixFrom(a.Unmap(), a.Unmap().BitLen())
			if !directSeen[p] {
				directSeen[p] = true
				s.DirectCIDRs = append(s.DirectCIDRs, p)
			}
			return
		}
		addDirectDomain(host)
	}

	if r.SubscriptionSitesDirect {
		s.Direct = true
		for _, sub := range doc.Subscriptions {
			if sub.Source != model.SourceRemote {
				continue
			}
			for _, raw := range sub.URLs {
				if h := urlHost(raw); h != "" {
					addDirectHost(h)
				}
			}
		}
		nodes, err := in.Nodes(ctx)
		if err != nil {
			return LocalSets{}, err
		}
		for _, n := range nodes {
			addDirectHost(n.Server)
		}
	}

	// 节点专用 DNS 的名单:开了它的启用订阅的节点服务器域名(IP 写的服务器不用查询)。
	nodeDNSSubs := map[string]bool{}
	for _, sub := range doc.Subscriptions {
		if sub.Enabled && sub.NodeDNS {
			nodeDNSSubs[sub.ID] = true
		}
	}
	if len(doc.DNS.NodeServers) > 0 && len(nodeDNSSubs) > 0 {
		s.NodeDNS = true
		nodes, err := in.Nodes(ctx)
		if err != nil {
			return LocalSets{}, err
		}
		seen := map[string]bool{}
		for _, n := range nodes {
			if !nodeDNSSubs[n.Node.SubscriptionID] {
				continue
			}
			if _, err := netip.ParseAddr(strings.TrimSpace(n.Server)); err == nil {
				continue
			}
			if d, ok := normalizeDomain(n.Server); ok && !seen[d] {
				seen[d] = true
				s.NodeDNSDomains = append(s.NodeDNSDomains, d)
			}
		}
	}

	bypassSeen := map[netip.Prefix]bool{}
	addBypass := func(p netip.Prefix) {
		if !bypassSeen[p] {
			bypassSeen[p] = true
			s.BypassCIDRs = append(s.BypassCIDRs, p)
		}
	}
	for _, p := range bypassReservedPrefixes {
		addBypass(p)
	}

	kernelSeen := map[netip.Prefix]bool{}
	addKernel := func(p netip.Prefix) {
		if !kernelSeen[p] {
			kernelSeen[p] = true
			s.KernelCIDRs = append(s.KernelCIDRs, p)
		}
	}
	if doc.DNS.FakeIP.Enabled {
		for _, rng := range []string{doc.DNS.FakeIP.Inet4Range, doc.DNS.FakeIP.Inet6Range} {
			if rng = strings.TrimSpace(rng); rng == "" {
				continue
			}
			if p, err := parsePrefixOrAddr(rng); err == nil {
				addKernel(p)
			}
		}
	}

	for _, e := range r.Entries {
		if !e.Enabled {
			continue
		}
		custom := entryCustomCIDRs(e.Match)
		if e.Exit.Kind == model.RefDirect {
			if r.DirectBypassKernel {
				for _, p := range custom {
					addBypass(p)
				}
			}
		} else {
			for _, p := range custom {
				addKernel(p)
			}
		}
	}

	// 节点服务器 IP 进入旁路:仅当「订阅和节点站点直连」与「直连不进内核」同时开启。它们随节点变化,单独一份文件。
	if r.DirectBypassKernel && r.SubscriptionSitesDirect {
		s.NodeBypass = true
		nodes, err := in.Nodes(ctx)
		if err != nil {
			return LocalSets{}, err
		}
		seen := map[netip.Prefix]bool{}
		for _, n := range nodes {
			if a, err := netip.ParseAddr(strings.TrimSpace(n.Server)); err == nil {
				if p := netip.PrefixFrom(a.Unmap(), a.Unmap().BitLen()); !seen[p] {
					seen[p] = true
					s.NodeBypassCIDRs = append(s.NodeBypassCIDRs, p)
				}
			}
		}
	}

	// 必须进内核的段(FakeIP 地址池、走代理 / 拒绝的自定义 IP 段)从旁路里扣掉:入口宁可多放进内核,
	// 由 route.rules 按顺序判定,也不能让这些目标绕过内核。
	s.BypassCIDRs = subtractAll(s.BypassCIDRs, s.KernelCIDRs)
	s.NodeBypassCIDRs = subtractAll(s.NodeBypassCIDRs, s.KernelCIDRs)
	return s, nil
}

// subtractPrefix 返回 a 去掉 b 后剩下的段(按地址顺序):不相交时原样返回 a,b 覆盖 a 时返回空。
func subtractPrefix(a, b netip.Prefix) []netip.Prefix {
	a, b = a.Masked(), b.Masked()
	if !a.Overlaps(b) {
		return []netip.Prefix{a}
	}
	if b.Bits() <= a.Bits() {
		return nil
	}
	lo := netip.PrefixFrom(a.Addr(), a.Bits()+1)
	hi := netip.PrefixFrom(setBit(a.Addr(), a.Bits()), a.Bits()+1)
	return append(subtractPrefix(lo, b), subtractPrefix(hi, b)...)
}

// setBit 把地址从高位数第 i 位(从 0 起)置 1。
func setBit(a netip.Addr, i int) netip.Addr {
	b := a.AsSlice()
	b[i/8] |= 0x80 >> (i % 8)
	out, _ := netip.AddrFromSlice(b)
	return out
}

// entrySets 见 shared.go 的 EntrySets。
func entrySets(ctx context.Context, in *kconfig.Input) (include, exclude []string, err error) {
	local, err := buildLocalSets(ctx, in)
	if err != nil {
		return nil, nil, err
	}
	defined := map[string]bool{}
	for _, tag := range local.Defined() {
		defined[tag] = true
	}
	dir := in.Paths.RuleSetDir
	r := in.Settings.Routing

	// geoipSets 返回被启用、且出口方向符合 wantDirect 的条目所引用、并且已下载的 geoip 规则集。
	geoipSets := func(wantDirect bool) []string {
		var out []string
		for _, e := range r.Entries {
			if !e.Enabled || (e.Exit.Kind == model.RefDirect) != wantDirect {
				continue
			}
			for _, n := range e.Match.RuleSets {
				kind, ok := publicKind(n)
				if !ok || kind != model.RuleSetGeoIP || slices.Contains(out, n) {
					continue
				}
				if _, ok := ruleSetFile(dir, n); ok {
					out = append(out, n)
				}
			}
		}
		return out
	}
	keep := func(tags ...string) []string {
		var out []string
		for _, t := range tags {
			if defined[t] {
				out = append(out, t)
			}
		}
		return out
	}

	switch r.EntryMode {
	case model.EntryWhitelist:
		include = append(keep(TagLocalKernel), geoipSets(false)...)
		exclude = keep(TagLocalBypass, TagLocalNodeBypass)
	default:
		exclude = keep(TagLocalBypass, TagLocalNodeBypass)
		if r.DirectBypassKernel {
			exclude = append(exclude, geoipSets(true)...)
		}
	}
	return include, exclude, nil
}

// match 报告 et 是否命中本地规则集 tag。
func (s LocalSets) match(tag string, et *evalTarget) (bool, error) {
	switch tag {
	case TagLocalDirectDomain:
		return et.domain != "" && slices.Contains(s.DirectDomains, et.domain), nil
	case TagLocalDirectIP:
		return et.ip.IsValid() && containsPrefix(s.DirectCIDRs, et.ip), nil
	case TagLocalNodeDNS:
		return et.domain != "" && slices.Contains(s.NodeDNSDomains, et.domain), nil
	case TagLocalBypass:
		return et.ip.IsValid() && containsPrefix(s.BypassCIDRs, et.ip), nil
	case TagLocalNodeBypass:
		return et.ip.IsValid() && containsPrefix(s.NodeBypassCIDRs, et.ip), nil
	case TagLocalKernel:
		return et.ip.IsValid() && containsPrefix(s.KernelCIDRs, et.ip), nil
	}
	return false, model.Errorf(model.CodeNotFound, "本地规则集不存在：%s", tag)
}

func entryCustomCIDRs(m model.RouteMatch) []netip.Prefix {
	var out []netip.Prefix
	for _, s := range m.IPCIDRs {
		if p, err := parsePrefixOrAddr(s); err == nil && !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}

func containsPrefix(list []netip.Prefix, a netip.Addr) bool {
	_, ok := firstPrefix(list, a)
	return ok
}

// urlHost 取地址的主机名(不含端口、路径、凭据);读不出返回空串。
func urlHost(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return ""
	}
	return u.Hostname()
}
