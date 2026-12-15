package routing

import (
	"context"
	"errors"
	"log/slog"
	"net/netip"
	"os"
	"regexp"
	"slices"
	"strings"

	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/option"

	"wayfinder/internal/kconfig"
	"wayfinder/internal/model"
	"wayfinder/internal/settings"
)

// 本文件是 route.rules 的「计划」:生成配置(route.go)与推算(Explain)都从同一份计划出发,
// 保证两边的规则顺序与匹配条件一致。顺序固定为:
//
//	严格设备误入阻断 → 嗅探 → 劫持 DNS(dns-in 入站 / dns 协议)→ 私有目标直连 → NTP 直连 → 终端策略 → 屏蔽 QUIC → 进内核端口
//	→ 直连名单 → 目标分流条目 → 兜底出口

// ntpPort NTP 对时的 UDP 端口。
const ntpPort = 123

type ruleKind int

const (
	kindSniff ruleKind = iota
	kindStrict
	kindHijack
	kindPrivate
	kindNTP
	kindTerminal
	kindQUIC
	kindPorts
	kindLocalDirect
	kindEntry
)

type action int

const (
	actSniff action = iota
	actHijackDNS
	actRoute
	actReject
)

// cond 一条子规则的条件,对应内核的一条 default 规则(不带动作)。内核语义:inbound / network / protocol /
// source_mac_address / source_hostname 每项都要命中;source_ip_cidr 为一组,domain 类与 ip_cidr 为一组,
// port / port_range 为一组,组内取或、组间取与;rule_set 与其余条件取与。
type cond struct {
	inbound, network, protocol []string
	srcCIDRs                   []netip.Prefix
	srcMACs, srcHosts          []string
	domains, suffixes          []string
	keywords                   []string
	regexes                    []*regexp.Regexp
	cidrs                      []netip.Prefix
	ruleSets                   []string
	ports                      []portRange
}

// plannedRule 一条 route 规则:conds 为空时无条件命中,多于一条时按「或」组合(type: logical, mode: or)。
type plannedRule struct {
	kind   ruleKind
	conds  []cond
	invert bool
	act    action
	// tag act 为 actRoute 时的出站标签。
	tag string
	// 推算结论用。
	source   model.RuleSource
	id, name string
	exit     model.ExitRef
}

type routePlan struct {
	rules []plannedRule
	// final 兜底出站标签;finalAct 为 actReject 时兜底出口已失效,按拒绝处理。
	final    string
	finalAct action
	fallback model.ExitRef
	local    LocalSets
	// public 写进 route.rule_set 的公共规则集(被启用条目引用且已下载),按条目顺序。
	public []string
	// missing 被启用条目引用但还没下载的公共规则集。
	missing []string
	// neighbor 有按 MAC / 主机名匹配的终端策略,需要内核读邻居表与 DHCP 租约。
	neighbor bool
}

func buildPlan(ctx context.Context, in *kconfig.Input) (*routePlan, error) {
	doc := in.Settings
	local, err := BuildLocalSets(ctx, in)
	if err != nil {
		return nil, err
	}
	p := &routePlan{local: local}
	p.public, p.missing = publicSets(in)
	direct := model.ExitRef{Kind: model.RefDirect}
	reject := model.ExitRef{Kind: model.RefReject}

	// 严格设备只准走自己的隔离网关。误进普通内核时在任何 DNS/私网/分流例外之前拒绝。
	for _, d := range doc.StrictDevices {
		conds := terminalConds(model.TerminalMatch{IPs: []string{d.IP}, MACs: []string{d.MAC}}, nil)
		if len(conds) == 0 {
			continue
		}
		p.neighbor = p.neighbor || d.MAC != ""
		p.rules = append(p.rules, plannedRule{kind: kindStrict, conds: conds, source: model.RuleFromTerminal,
			id: d.ID, name: d.Name, tag: kconfig.TagReject, act: actReject, exit: reject})
	}
	p.rules = append(p.rules, plannedRule{kind: kindSniff, act: actSniff})
	if doc.Kernel.DNSInboundPort > 0 {
		p.rules = append(p.rules, plannedRule{kind: kindHijack, act: actHijackDNS, source: model.RuleFromTarget,
			conds: []cond{{inbound: []string{kconfig.TagInboundDNS}}}})
	}
	if doc.DNS.Hijack {
		p.rules = append(p.rules, plannedRule{kind: kindHijack, act: actHijackDNS, source: model.RuleFromTarget,
			conds: []cond{{protocol: []string{C.ProtocolDNS}}}})
	}
	if private := privateDirectCIDRs(local); len(private) > 0 { // 一条没有条件的规则会命中一切,空时不加
		p.rules = append(p.rules, plannedRule{kind: kindPrivate, act: actRoute, tag: kconfig.TagDirect,
			source: model.RuleFromTarget, exit: direct, conds: []cond{{cidrs: private}}})
	}
	// NTP 对时直连:经代理的 UDP 要节点支持,时钟偏差大时 TLS 类节点又因证书校验失败而不通,对时就再也校不准。
	p.rules = append(p.rules, plannedRule{kind: kindNTP, act: actRoute, tag: kconfig.TagDirect,
		source: model.RuleFromTarget, exit: direct, conds: []cond{{network: []string{"udp"}, ports: []portRange{{ntpPort, ntpPort}}}}})
	if err := p.addTerminals(ctx, in); err != nil {
		return nil, err
	}
	if doc.TProxy.BlockQUIC {
		p.rules = append(p.rules, plannedRule{kind: kindQUIC, act: actReject, tag: kconfig.TagReject,
			source: model.RuleFromTarget, exit: reject, conds: []cond{
				{protocol: []string{C.ProtocolQUIC}},
				{network: []string{"udp"}, ports: []portRange{{443, 443}}},
			}})
	}
	if err := p.addPortFilter(doc.TProxy.PortFilter); err != nil {
		return nil, err
	}
	if local.Direct {
		// 直连名单在两份本地文件里(域名、IP):规则只引用标签,名单为空时也写,节点变了配置不变。
		p.rules = append(p.rules, plannedRule{kind: kindLocalDirect, act: actRoute, tag: kconfig.TagDirect,
			source: model.RuleFromTarget, exit: direct, conds: []cond{{ruleSets: []string{TagLocalDirectDomain, TagLocalDirectIP}}}})
	}
	if err := p.addEntries(ctx, in); err != nil {
		return nil, err
	}
	act, tag, err := resolveExit(ctx, in, doc.Routing.Fallback, "fallback")
	if err != nil {
		return nil, err
	}
	p.final, p.finalAct, p.fallback = tag, act, doc.Routing.Fallback
	return p, nil
}

// publicSets 被启用条目引用的公共规则集:已下载的(写进配置)与还没下载的,各自按条目顺序。
func publicSets(in *kconfig.Input) (have, missing []string) {
	for _, n := range referencedSets(in.Settings) {
		if _, ok := ruleSetFile(in.Paths.RuleSetDir, n); ok {
			have = append(have, n)
		} else {
			missing = append(missing, n)
		}
	}
	return have, missing
}

// resolveExit 把出口换算成规则动作。引用的对象已不存在(TagOf 报 bad_request)时按拒绝处理并记警告:
// 宁可断开也不让流量错走;节点来源不可用等其他错误原样返回。
func resolveExit(ctx context.Context, in *kconfig.Input, ref model.ExitRef, owner string) (action, string, error) {
	switch ref.Kind {
	case model.RefDirect:
		return actRoute, kconfig.TagDirect, nil
	case model.RefReject:
		return actReject, kconfig.TagReject, nil
	}
	tag, err := kconfig.TagOf(ctx, in, ref)
	if err == nil {
		return actRoute, tag, nil
	}
	var me *model.Error
	if errors.As(err, &me) && me.Code == model.CodeBadRequest {
		slog.Default().Warn("routing: exit no longer exists, its traffic is rejected", "owner", owner, "kind", ref.Kind, "id", ref.ID)
		return actReject, kconfig.TagReject, nil
	}
	return 0, "", err
}

func (p *routePlan) addTerminals(ctx context.Context, in *kconfig.Input) error {
	var hosts []string
	for _, tp := range in.Settings.Terminals {
		if tp.Enabled && len(tp.Match.Names) > 0 {
			hosts = leaseHostnames()
			break
		}
	}
	for _, tp := range in.Settings.Terminals {
		if !tp.Enabled {
			continue
		}
		conds := terminalConds(tp.Match, hosts)
		if len(conds) == 0 {
			continue
		}
		r := plannedRule{kind: kindTerminal, conds: conds, source: model.RuleFromTerminal, id: tp.ID, name: tp.Name}
		switch {
		case tp.Mode == model.TerminalDirect:
			r.act, r.tag, r.exit = actRoute, kconfig.TagDirect, model.ExitRef{Kind: model.RefDirect}
		case tp.Mode == model.TerminalReject:
			r.act, r.tag, r.exit = actReject, kconfig.TagReject, model.ExitRef{Kind: model.RefReject}
		case tp.Mode == model.TerminalExit && tp.Exit != nil:
			act, tag, err := resolveExit(ctx, in, *tp.Exit, "terminal "+tp.ID)
			if err != nil {
				return err
			}
			r.act, r.tag, r.exit = act, tag, *tp.Exit
		default:
			slog.Default().Warn("routing: terminal policy has no valid action, skipped", "id", tp.ID, "mode", tp.Mode)
			continue
		}
		for _, c := range conds {
			if len(c.srcMACs) > 0 || len(c.srcHosts) > 0 {
				p.neighbor = true
			}
		}
		p.rules = append(p.rules, r)
	}
	return nil
}

// terminalConds 终端策略的条件:IP 段、MAC、主机名各成一条子规则(任一命中即命中)。
// 主机名按 hosts(DHCP 租约里的主机名)展开,见 expandHostnames;展开后为空的不生成。
func terminalConds(m model.TerminalMatch, hosts []string) []cond {
	var out []cond
	var cidrs []netip.Prefix
	for _, s := range m.IPs {
		if p, err := parsePrefixOrAddr(s); err == nil && !slices.Contains(cidrs, p) {
			cidrs = append(cidrs, p)
		}
	}
	if len(cidrs) > 0 {
		out = append(out, cond{srcCIDRs: cidrs})
	}
	var macs []string
	for _, s := range m.MACs {
		if mac, ok := normalizeMAC(s); ok && !slices.Contains(macs, mac) {
			macs = append(macs, mac)
		}
	}
	if len(macs) > 0 {
		out = append(out, cond{srcMACs: macs})
	}
	if names := expandHostnames(m.Names, hosts); len(names) > 0 {
		out = append(out, cond{srcHosts: names})
	}
	return out
}

// addPortFilter 进内核端口:上游 tun 没有按端口放行的能力,用路由规则实现,这类连接仍经过内核,只是直连出去。
// blacklist:所列端口直连;whitelist:不在所列端口里的直连;all 或端口为空时不生成。
func (p *routePlan) addPortFilter(pf settings.PortFilter) error {
	if pf.Mode != settings.PortsBlacklist && pf.Mode != settings.PortsWhitelist {
		return nil
	}
	ranges, err := parsePortList(pf.Ports)
	if err != nil {
		return badField("tproxy.portFilter.ports", "%v", err)
	}
	if len(ranges) == 0 {
		return nil
	}
	p.rules = append(p.rules, plannedRule{kind: kindPorts, act: actRoute, tag: kconfig.TagDirect,
		source: model.RuleFromTarget, exit: model.ExitRef{Kind: model.RefDirect},
		conds: []cond{{ports: ranges}}, invert: pf.Mode == settings.PortsWhitelist})
	return nil
}

func (p *routePlan) addEntries(ctx context.Context, in *kconfig.Input) error {
	for _, e := range in.Settings.Routing.Entries {
		if !e.Enabled {
			continue
		}
		conds := entryConds(e.Match, p.public)
		if len(conds) == 0 {
			continue
		}
		act, tag, err := resolveExit(ctx, in, e.Exit, "entry "+e.ID)
		if err != nil {
			return err
		}
		p.rules = append(p.rules, plannedRule{kind: kindEntry, conds: conds, act: act, tag: tag,
			source: model.RuleFromTarget, id: e.ID, name: e.Name, exit: e.Exit})
	}
	return nil
}

// entryConds 分流条目的条件,任一项命中即命中:域名类与 IP 段合成一条子规则(内核里同组取或),
// 规则集一条(只取已下载的),端口一条。写法不合法的项跳过(保存时已校验)。
func entryConds(m model.RouteMatch, available []string) []cond {
	var out []cond
	var addr cond
	for _, s := range m.Domains {
		if d, ok := normalizeDomain(s); ok && !slices.Contains(addr.domains, d) {
			addr.domains = append(addr.domains, d)
		}
	}
	for _, s := range m.DomainSuffixes {
		if d, ok := normalizeSuffix(s); ok && !slices.Contains(addr.suffixes, d) {
			addr.suffixes = append(addr.suffixes, d)
		}
	}
	for _, s := range m.DomainKeywords {
		if k := normalizeKeyword(s); k != "" && !slices.Contains(addr.keywords, k) {
			addr.keywords = append(addr.keywords, k)
		}
	}
	for _, s := range m.DomainRegexes {
		if re, err := regexp.Compile(s); err == nil {
			addr.regexes = append(addr.regexes, re)
		}
	}
	for _, s := range m.IPCIDRs {
		if p, err := parsePrefixOrAddr(s); err == nil && !slices.Contains(addr.cidrs, p) {
			addr.cidrs = append(addr.cidrs, p)
		}
	}
	if len(addr.domains)+len(addr.suffixes)+len(addr.keywords)+len(addr.regexes)+len(addr.cidrs) > 0 {
		out = append(out, addr)
	}
	var sets []string
	for _, n := range m.RuleSets {
		if slices.Contains(available, n) && !slices.Contains(sets, n) {
			sets = append(sets, n)
		}
	}
	if len(sets) > 0 {
		out = append(out, cond{ruleSets: sets})
	}
	var ports []portRange
	for _, s := range m.Ports {
		if r, err := parsePortSpec(s); err == nil && !slices.Contains(ports, r) {
			ports = append(ports, r)
		}
	}
	if len(ports) > 0 {
		out = append(out, cond{ports: ports})
	}
	return out
}

// ---- 写成内核配置 -------------------------------------------------------------

func (r *plannedRule) option() option.Rule {
	act := r.ruleAction()
	switch len(r.conds) {
	case 0:
		return option.Rule{Type: C.RuleTypeDefault, DefaultOptions: option.DefaultRule{
			RawDefaultRule: option.RawDefaultRule{Invert: r.invert}, RuleAction: act}}
	case 1:
		raw := r.conds[0].raw()
		raw.Invert = r.invert
		return option.Rule{Type: C.RuleTypeDefault, DefaultOptions: option.DefaultRule{RawDefaultRule: raw, RuleAction: act}}
	}
	subs := make([]option.Rule, len(r.conds))
	for i := range r.conds {
		subs[i] = option.Rule{Type: C.RuleTypeDefault, DefaultOptions: option.DefaultRule{RawDefaultRule: r.conds[i].raw()}}
	}
	return option.Rule{Type: C.RuleTypeLogical, LogicalOptions: option.LogicalRule{
		RawLogicalRule: option.RawLogicalRule{Mode: C.LogicalTypeOr, Rules: subs, Invert: r.invert},
		RuleAction:     act,
	}}
}

func (r *plannedRule) ruleAction() option.RuleAction {
	switch r.act {
	case actSniff:
		return option.RuleAction{Action: C.RuleActionTypeSniff}
	case actHijackDNS:
		return option.RuleAction{Action: C.RuleActionTypeHijackDNS}
	case actReject:
		return option.RuleAction{Action: C.RuleActionTypeReject}
	}
	return option.RuleAction{Action: C.RuleActionTypeRoute, RouteOptions: option.RouteActionOptions{Outbound: r.tag}}
}

func (c *cond) raw() option.RawDefaultRule {
	raw := option.RawDefaultRule{
		Inbound:          c.inbound,
		Network:          c.network,
		Protocol:         c.protocol,
		SourceMACAddress: c.srcMACs,
		SourceHostname:   c.srcHosts,
		Domain:           c.domains,
		DomainSuffix:     c.suffixes,
		DomainKeyword:    c.keywords,
		RuleSet:          c.ruleSets,
	}
	for _, p := range c.srcCIDRs {
		raw.SourceIPCIDR = append(raw.SourceIPCIDR, prefixText(p))
	}
	for _, re := range c.regexes {
		raw.DomainRegex = append(raw.DomainRegex, re.String())
	}
	for _, p := range c.cidrs {
		raw.IPCIDR = append(raw.IPCIDR, prefixText(p))
	}
	for _, pr := range c.ports {
		if pr.lo == pr.hi {
			raw.Port = append(raw.Port, pr.lo)
		} else {
			raw.PortRange = append(raw.PortRange, kernelPortRange(pr))
		}
	}
	return raw
}

// prefixText 单个地址写成 IP,其余写成 IP 段。
func prefixText(p netip.Prefix) string {
	if p.IsSingleIP() {
		return p.Addr().String()
	}
	return p.String()
}

// ---- 推算 -------------------------------------------------------------------

// evalTarget 推算用的连接元数据,与内核匹配时看到的字段对应。局域网连接经 tun-in 入站进内核;
// 内核嗅探识别的协议按端口推断:目标端口 53 视为 DNS 查询,UDP 443 视为 QUIC。
type evalTarget struct {
	inbound, network, protocol string
	domain, keyword            string
	ip                         netip.Addr
	port                       uint16
	srcIP                      netip.Addr
	srcMAC, srcHost            string
}

func newEvalTarget(t Target) evalTarget {
	domain := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(t.Domain)), ".")
	if d, ok := normalizeDomain(domain); ok {
		domain = d
	}
	et := evalTarget{
		inbound: kconfig.TagInboundTun,
		network: strings.ToLower(strings.TrimSpace(t.Network)),
		domain:  domain,
		keyword: strings.ToLower(strings.TrimSpace(t.Keyword)),
		ip:      t.IP.Unmap(),
		port:    t.Port,
		srcIP:   t.SourceIP.Unmap(),
		srcHost: t.SourceHostname,
	}
	if et.network == "" {
		et.network = "tcp"
	}
	if mac, ok := normalizeMAC(t.SourceMAC); ok {
		et.srcMAC = mac
	}
	switch {
	case et.port == 53:
		et.protocol = C.ProtocolDNS
	case et.network == "udp" && et.port == 443:
		et.protocol = C.ProtocolQUIC
	}
	return et
}

// setMatcher 推算时判断规则集是否命中:本地规则集按 local,公共规则集读 dir 下的 .srs 文件。
type setMatcher struct {
	dir   string
	local LocalSets
}

func (m *setMatcher) match(tag string, et *evalTarget) (bool, error) {
	kind, ok := RuleSetKindOf(tag)
	if !ok {
		return false, model.Errorf(model.CodeBadRequest, "不是规则集名：%s", tag)
	}
	if kind == model.RuleSetLocal {
		return m.local.match(tag, et)
	}
	if _, ok := publicKind(tag); !ok {
		return false, model.Errorf(model.CodeBadRequest, "不是规则集名：%s", tag)
	}
	rules, err := loadRuleSetFile(ruleSetPath(m.dir, tag))
	if errors.Is(err, os.ErrNotExist) {
		return false, model.Errorf(model.CodeNotFound, "规则集还没下载：%s", tag)
	}
	if err != nil {
		return false, model.Errorf(model.CodeInternal, "规则集 %s 读不出：%v", tag, err)
	}
	for i := range rules {
		if headlessMatch(&rules[i], et) {
			return true, nil
		}
	}
	return false, nil
}

// explain 按计划顺序找出第一条命中的规则(嗅探只识别不决定,跳过)。
func (p *routePlan) explain(m *setMatcher, t Target) (Decision, error) {
	et := newEvalTarget(t)
	for i := range p.rules {
		r := &p.rules[i]
		// 嗅探只识别协议不决定去向;端口未知时只按端口判定的规则(进内核端口)无从判断,跳过。
		if r.act == actSniff || r.kind == kindPorts && et.port == 0 {
			continue
		}
		ok, desc, err := r.match(m, &et)
		if err != nil {
			return Decision{}, err
		}
		if ok {
			return r.decision(desc), nil
		}
	}
	return Decision{Source: model.RuleFromFallback, Rule: "final", Exit: p.fallback, ExitTag: p.final,
		Reject: p.finalAct == actReject}, nil
}

func (r *plannedRule) decision(desc string) Decision {
	d := Decision{Source: r.source, EntryID: r.id, EntryName: r.name, Rule: desc, Exit: r.exit}
	switch r.act {
	case actRoute:
		d.ExitTag = r.tag
	case actReject:
		d.ExitTag, d.Reject = kconfig.TagReject, true
	}
	return d
}

func (r *plannedRule) match(m *setMatcher, et *evalTarget) (bool, string, error) {
	hit, desc := len(r.conds) == 0, ""
	for i := range r.conds {
		ok, d, err := r.conds[i].match(m, et)
		if err != nil {
			return false, "", err
		}
		if ok {
			hit, desc = true, d
			break
		}
	}
	if !r.invert {
		return hit, desc, nil
	}
	if hit {
		return false, "", nil
	}
	return true, "!" + r.conds[0].describe(), nil
}

func (c *cond) match(m *setMatcher, et *evalTarget) (bool, string, error) {
	var parts []string
	for _, item := range []struct {
		key  string
		list []string
		val  string
	}{
		{"inbound", c.inbound, et.inbound},
		{"network", c.network, et.network},
		{"protocol", c.protocol, et.protocol},
		{"source_mac_address", c.srcMACs, et.srcMAC},
		{"source_hostname", c.srcHosts, et.srcHost},
	} {
		if len(item.list) == 0 {
			continue
		}
		if item.val == "" || !slices.Contains(item.list, item.val) {
			return false, "", nil
		}
		parts = append(parts, item.key+":"+item.val)
	}
	if len(c.srcCIDRs) > 0 {
		p, ok := firstPrefix(c.srcCIDRs, et.srcIP)
		if !ok {
			return false, "", nil
		}
		parts = append(parts, "source_ip_cidr:"+prefixText(p))
	}
	if c.hasDestination() {
		d, ok := c.matchDestination(et)
		if !ok {
			return false, "", nil
		}
		parts = append(parts, d)
	}
	if len(c.ports) > 0 {
		i := slices.IndexFunc(c.ports, func(r portRange) bool { return r.contains(et.port) })
		if et.port == 0 || i < 0 {
			return false, "", nil
		}
		parts = append(parts, "port:"+c.ports[i].String())
	}
	if len(c.ruleSets) > 0 {
		hit := ""
		for _, tag := range c.ruleSets {
			ok, err := m.match(tag, et)
			if err != nil {
				return false, "", err
			}
			if ok {
				hit = tag
				break
			}
		}
		if hit == "" {
			return false, "", nil
		}
		parts = append(parts, "rule_set:"+hit)
	}
	return true, strings.Join(parts, " "), nil
}

func (c *cond) hasDestination() bool {
	return len(c.domains)+len(c.suffixes)+len(c.keywords)+len(c.regexes)+len(c.cidrs) > 0
}

// matchDestination 目标地址一组:域名类比较嗅探到的域名(关键字查询只比较 domain_keyword),IP 类比较目标 IP。
func (c *cond) matchDestination(et *evalTarget) (string, bool) {
	if et.domain != "" {
		for _, d := range c.domains {
			if et.domain == d {
				return "domain:" + d, true
			}
		}
		for _, s := range c.suffixes {
			if suffixMatch(et.domain, s) {
				return "domain_suffix:" + s, true
			}
		}
	}
	if host := et.keywordHost(); host != "" {
		for _, k := range c.keywords {
			if strings.Contains(host, k) {
				return "domain_keyword:" + k, true
			}
		}
	}
	if et.domain != "" {
		for _, re := range c.regexes {
			if re.MatchString(et.domain) {
				return "domain_regex:" + re.String(), true
			}
		}
	}
	if et.ip.IsValid() {
		if p, ok := firstPrefix(c.cidrs, et.ip); ok {
			return "ip_cidr:" + prefixText(p), true
		}
	}
	return "", false
}

// keywordHost domain_keyword 比较的对象:有域名用域名,关键字查询用关键字。
func (et *evalTarget) keywordHost() string {
	if et.domain != "" {
		return et.domain
	}
	return et.keyword
}

// describe 条件的完整写法(取反规则的推算说明用)。
func (c *cond) describe() string {
	var parts []string
	if len(c.ports) > 0 {
		parts = append(parts, "port:"+portListString(c.ports))
	}
	for _, tag := range c.ruleSets {
		parts = append(parts, "rule_set:"+tag)
	}
	return strings.Join(parts, " ")
}

func firstPrefix(list []netip.Prefix, a netip.Addr) (netip.Prefix, bool) {
	if !a.IsValid() {
		return netip.Prefix{}, false
	}
	for _, p := range list {
		if p.Contains(a) {
			return p, true
		}
	}
	return netip.Prefix{}, false
}
