package tproxy

import (
	"context"
	"net"
	"net/netip"
	"slices"
	"strings"

	"wayfinder/internal/kconfig"
	"wayfinder/internal/model"
	"wayfinder/internal/routing"
	"wayfinder/internal/settings"
)

// MatchedSet 里用到的集合名(除 routing 的规则集标签外)。
const (
	// matchedMACSet 按 MAC 直连的终端:tun 入站的 exclude_mac_address(FakeIP 关闭时才写)。
	matchedMACSet = "exclude_mac_address"
	// 直连应答放行集:内核扩展在 nft 表 inet wayfinder 里的两个集合。
	matchedDirectAnswer4 = "direct_answer4"
	matchedDirectAnswer6 = "direct_answer6"
)

// nodeDNS 报告应答是否来自节点专用 DNS(dns-node 及其备用上游)。tun 入站的 direct_answer.servers 只列直连 DNS,
// 节点专用 DNS 的应答不进放行集,所以不能按直连应答判旁路。
func nodeDNS(server string) bool {
	return server == kconfig.TagDNSNode || strings.HasPrefix(server, kconfig.TagDNSNode+kconfig.PrefixDNSAlt)
}

// PredictEntry 推算 t 在透明代理入口的判定,与本包生成的 tun 入站(含 routing.EntrySets 给的地址集合)一致;
// 生效方式取当前状态(降级后按纯 tun)。t.IP 为零值时参考 dnsStep:FakeIP 应答一律进内核。
// diagnose 经函数字段调用它,改签名时两边一起改。
func PredictEntry(ctx context.Context, in *kconfig.Input, t routing.Target, dnsStep model.DNSStep) (model.EntryStep, error) {
	doc := in.Settings
	bypass := model.EntryStep{Decision: model.EntryBypass}
	st := statusOf(doc, sharedState)
	if st.Effective == model.TProxyOff {
		return bypass, nil
	}
	ip := t.IP.Unmap()
	if !ip.IsValid() {
		ip = firstAnswer(dnsStep.Answers)
	}
	ipv4Only := ip.Is6() && !doc.TProxy.IPv6
	if st.Effective == model.TProxyTun {
		if ipv4Only {
			return outsideIPv4Tun(doc.TProxy)
		}
		return model.EntryStep{Decision: model.EntryKernel, Via: model.TProxyTun}, nil
	}
	kernel := model.EntryStep{Decision: model.EntryKernel, Via: model.TProxyAutoRedirect}

	// 与 nft 排除链相同的顺序:强制进入、放行位、按网卡放行,然后才是地址集合。
	// 强制链在链内做不可达和打标记,不会回到后面的放行规则。没有这项能力时不看,与不写字段一致。
	// IPv6 关着时没有 IPv6 策略路由;strict_route 开时强制链里的不可达会拒绝这些包。
	if in.Has(model.CapForceSource) {
		macs, prefixes, err := forceSourceLists(doc)
		if err != nil {
			return model.EntryStep{}, err
		}
		if sourceForced(t, macs, prefixes) {
			if ipv4Only {
				return outsideIPv4Tun(doc.TProxy)
			}
			return kernel, nil
		}
	}
	// 直连应答的放行位写在更早的钩子上,排除链里紧挨在强制匹配之后返回。先于按网卡放行。
	if t.Domain != "" && dnsStep.Resolver == model.ResolverDirect && !nodeDNS(dnsStep.Server) && directAnswerOn(in) {
		set := matchedDirectAnswer4
		if ip.Is6() {
			set = matchedDirectAnswer6
		}
		return model.EntryStep{Decision: model.EntryBypass, MatchedSet: set}, nil
	}
	// FakeIP 生效时没有按网卡放行(与生成一致,见 entryBypassMACs)。
	if t.SourceMAC != "" {
		macs, err := entryBypassMACs(doc)
		if err != nil {
			return model.EntryStep{}, err
		}
		if hw, err := net.ParseMAC(t.SourceMAC); err == nil && slices.Contains(macs, hw.String()) {
			return model.EntryStep{Decision: model.EntryBypass, MatchedSet: matchedMACSet}, nil
		}
	}
	// 没被强制的 IPv6:地址集合的放行在 strict_route 的不可达之前;都没命中时不进 tun。
	if ipv4Only {
		decided, err := entryFromSets(ctx, in, ip, t, &kernel)
		if err != nil {
			return model.EntryStep{}, err
		}
		if decided && kernel.Decision == model.EntryBypass {
			return kernel, nil
		}
		return outsideIPv4Tun(doc.TProxy)
	}
	fake, err := inFakeIP(doc.DNS.FakeIP, ip)
	if err != nil {
		return model.EntryStep{}, err
	}
	if fake || (!ip.IsValid() && dnsStep.Resolver == model.ResolverFakeIP) {
		return kernel, nil
	}
	decided, err := entryFromSets(ctx, in, ip, t, &kernel)
	if err != nil {
		return model.EntryStep{}, err
	}
	if decided && kernel.Decision == model.EntryBypass {
		return kernel, nil
	}
	return kernel, nil
}

// entryFromSets 按入口地址集合判定。没有集合时 decided 为 false,调用方继续。
// 命中时写进 kernel.MatchedSet。白名单未命中或命中排除集合则把 kernel 改成旁路。
func entryFromSets(ctx context.Context, in *kconfig.Input, ip netip.Addr, t routing.Target, kernel *model.EntryStep) (bool, error) {
	include, exclude, err := entrySets(ctx, in)
	if err != nil {
		return false, err
	}
	if len(include) == 0 && len(exclude) == 0 {
		return false, nil
	}
	if !ip.IsValid() {
		return false, model.Errorf(model.CodeBadRequest,
			"入口判定需要目标地址：%s 的 DNS 应答不是 FakeIP，是否进内核取决于应答地址是否落在入口集合里，请带上 DNS 查询结果", t.Domain)
	}
	target := t
	target.IP = ip
	if len(include) > 0 {
		hit, err := firstHit(ctx, in, include, target)
		if err != nil {
			return false, err
		}
		if hit == "" {
			*kernel = model.EntryStep{Decision: model.EntryBypass} // 入口白名单:不在 route_address_set 里的目标在入口放行
			return true, nil
		}
		kernel.MatchedSet = hit
	}
	hit, err := firstHit(ctx, in, exclude, target)
	if err != nil {
		return false, err
	}
	if hit != "" {
		*kernel = model.EntryStep{Decision: model.EntryBypass, MatchedSet: hit}
		return true, nil
	}
	return true, nil
}

// Status 当前透明代理的设定方式、生效方式、降级原因与放行位;doc 为设置快照。
// diagnose 经函数字段调用它,改签名时两边一起改。
func Status(doc *settings.Document) model.TransparentProxyStatus {
	return statusOf(doc, sharedState)
}

func statusOf(doc *settings.Document, s *tproxyState) model.TransparentProxyStatus {
	degraded, reason, passMark := s.snapshot()
	out := model.TransparentProxyStatus{Configured: doc.TProxy.Mode, Effective: doc.TProxy.Mode}
	if doc.TProxy.Mode == model.TProxyOff {
		return out // 没有 tun 入站,也就没有放行位
	}
	out.PassMark = passMark
	if doc.TProxy.Mode == model.TProxyAutoRedirect {
		out.ForceSourceMissing = s.forceSourceMissingNow()
	}
	if doc.TProxy.Mode == model.TProxyAutoRedirect && degraded {
		out.Effective = model.TProxyTun
		out.Degraded = true
		out.DegradedReason = reason
	}
	return out
}

// outsideIPv4Tun IPv6 关时 tun 只有 IPv4 地址,IPv6 目标不进内核;strict_route 开时上游在入口直接拒绝它们
// (nft 的 reject 规则 / ip rule unreachable),连接建不起来:入口判定只有进内核与旁路两种,如实报错。
func outsideIPv4Tun(tp settings.TProxy) (model.EntryStep, error) {
	if tp.Tun.StrictRoute {
		return model.EntryStep{}, model.NewError(model.CodeConflict,
			"透明代理只接管 IPv4 且开了 strict_route：入口直接拒绝 IPv6 目标，连接不会建立")
	}
	return model.EntryStep{Decision: model.EntryBypass}, nil
}

func firstHit(ctx context.Context, in *kconfig.Input, tags []string, t routing.Target) (string, error) {
	for _, tag := range tags {
		ok, err := inRuleSet(ctx, in, tag, t)
		if err != nil {
			return "", err
		}
		if ok {
			return tag, nil
		}
	}
	return "", nil
}

// firstAnswer 取 DNS 应答里的第一个地址。应答可以写成纯地址("1.2.3.4"),也可以带记录类型("A 1.2.3.4",
// diagnose 的真实诊断这样写):取每条的最后一个字段读地址,读不出地址的(如 CNAME)跳过。
func firstAnswer(answers []string) netip.Addr {
	for _, a := range answers {
		f := strings.Fields(a)
		if len(f) == 0 {
			continue
		}
		if ip, err := netip.ParseAddr(f[len(f)-1]); err == nil {
			return ip.Unmap()
		}
	}
	return netip.Addr{}
}

// inFakeIP 报告 ip 是否落在开启的 FakeIP 地址段里。
func inFakeIP(f settings.FakeIP, ip netip.Addr) (bool, error) {
	if !f.Enabled || !ip.IsValid() {
		return false, nil
	}
	for _, r := range []string{f.Inet4Range, f.Inet6Range} {
		if r == "" {
			continue
		}
		p, err := netip.ParsePrefix(r)
		if err != nil {
			return false, model.Errorf(model.CodeInternal, "DNS 设置里的 FakeIP 地址段 %q 不合法", r)
		}
		if p.Contains(ip) {
			return true, nil
		}
	}
	return false, nil
}
