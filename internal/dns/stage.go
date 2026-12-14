package dns

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"regexp"
	"slices"

	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing/common/json/badoption"

	mdns "github.com/miekg/dns"

	"wayfinder/internal/kconfig"
	"wayfinder/internal/model"
	"wayfinder/internal/routing"
)

// routing 导出的函数经包级变量调用,单元测试可替换成固定结果或注入错误。
var (
	buildLocalSets = routing.BuildLocalSets
	inRuleSet      = routing.InRuleSet
)

// stageContributor 生成内核配置的 dns 段(服务器、规则、final、strategy)。
type stageContributor struct{}

func (stageContributor) Name() string         { return "dns.stage" }
func (stageContributor) Stage() kconfig.Stage { return kconfig.StageDNS }

func (stageContributor) Contribute(ctx context.Context, in *kconfig.Input, cfg *kconfig.Config) error {
	plan, err := buildPlan(ctx, in)
	if err != nil {
		return err
	}
	servers, err := plan.servers(ctx)
	if err != nil {
		return err
	}
	// 只追加 / 填写本段负责的字段,前面阶段若已在 dns 段里写过别的项,原样保留。
	d := cfg.Options.DNS
	if d == nil {
		d = &option.DNSOptions{}
		cfg.Options.DNS = d
	}
	d.Servers = append(d.Servers, servers...)
	d.Rules = append(d.Rules, plan.rules()...)
	d.Final = plan.finalServerTag()
	d.Strategy = plan.strategy
	return nil
}

// dnsPlan 一次生成的 DNS 方案:上游、有序查询落点与全局参数。stage 据此生成 dns 段,Predict 据此推算,
// 两者共用同一方案,保证规则顺序与推算结论一致。
type dnsPlan struct {
	in *kconfig.Input
	up upstreamSet
	// rewrites 启用的 DNS 改写(按顺序),排在全部落点之前。
	rewrites []rewriteRule
	steps    []resolveStep
	strategy option.DomainStrategy
	// fakeIP 为 FakeIP 实际生效(设置开启且透明代理接管流量)。
	fakeIP   bool
	fakeV4   netip.Prefix
	fakeV6   netip.Prefix
	fallback model.ExitRef
	// bootstrapTag 查询域名写的上游地址时用的引导直连 DNS 标签;没有引导服务器时为空。
	bootstrapTag string
	// lanDNS 有本地域名与私有地址反查的落点,要生成 dns-lan。
	lanDNS bool
}

// resolveStep 一个查询落点:命中 match 的查询由 class 回答;reject 为真时返回空应答(NOERROR);lan 为真时交给路由器
// 自己的 DNS(dns-lan,见 lan.go),class 不用。
type resolveStep struct {
	match  matchSet
	class  serverClass
	reject bool
	lan    bool
}

// matchSet 一个落点的匹配条件:域名类项之间为或;每个规则集单独成一条规则(见 units)。
type matchSet struct {
	domains  []string
	suffixes []string
	keywords []string
	regexes  []*regexp.Regexp
	ruleSets []string // routing 会定义的 geosite 规则集标签
	all      bool     // 兜底:匹配所有查询
}

func (m matchSet) hasDomainItems() bool {
	return len(m.domains)+len(m.suffixes)+len(m.keywords)+len(m.regexes) > 0
}

// buildPlan 由设置与当前节点算出 DNS 方案。
func buildPlan(ctx context.Context, in *kconfig.Input) (*dnsPlan, error) {
	doc := in.Settings
	d := doc.DNS

	up, err := parseUpstreams(d, doc.Kernel.DNSInboundPort)
	if err != nil {
		return nil, err
	}
	strategy, err := effectiveStrategy(d.Strategy, doc.TProxy)
	if err != nil {
		return nil, err
	}
	rewrites, err := parseRewrites(d.Rewrites)
	if err != nil {
		return nil, err
	}
	v4, v6, err := parseFakeIP(d.FakeIP, doc.TProxy.Tun)
	if err != nil {
		return nil, err
	}
	if !doc.TProxy.IPv6 {
		v6 = netip.Prefix{}
	}

	p := &dnsPlan{
		in:       in,
		up:       up,
		rewrites: rewrites,
		strategy: strategy,
		fakeIP:   d.FakeIP.Enabled && doc.TProxy.Mode != model.TProxyOff,
		fakeV4:   v4,
		fakeV6:   v6,
		fallback: doc.Routing.Fallback,
	}
	if bi := bootstrapIndex(up.direct); bi >= 0 {
		p.bootstrapTag = classDirect.serverTag(bi)
	}

	// 1. 本地域名与私有地址反查:交给路由器自己的 DNS(dnsmasq),其余查询照旧由内核回答。
	if step, ok := lanStep(doc.Kernel.DNSInboundPort); ok {
		p.steps = append(p.steps, step)
		p.lanDNS = true
	}
	// 2、3 两条的名单随节点变化,在 routing 写出的本地规则集文件里,规则只引用标签(见 doc.go「随节点变化的名单」)。
	sets, err := buildLocalSets(ctx, in)
	if err != nil {
		return nil, err
	}
	// 2. 节点专用 DNS:只回答开了 NodeDNS 的订阅的节点服务器域名(需求 8.4)。
	if len(up.node) > 0 && sets.Has(routing.TagLocalNodeDNS) {
		p.steps = append(p.steps, resolveStep{match: matchSet{ruleSets: []string{routing.TagLocalNodeDNS}}, class: classNode})
	}
	// 3. 直连名单里的域名(只有域名的那份文件)。
	if sets.Has(routing.TagLocalDirectDomain) {
		p.steps = append(p.steps, resolveStep{match: matchSet{ruleSets: []string{routing.TagLocalDirectDomain}}, class: classDirect})
	}
	// 4. 目标分流条目(启用的、按顺序):只取域名类匹配。
	for _, e := range doc.Routing.Entries {
		if !e.Enabled {
			continue
		}
		if step, ok := p.entryStep(e); ok {
			p.steps = append(p.steps, step)
		}
	}
	// 5. 兜底,总在最后、匹配所有查询。
	p.steps = append(p.steps, p.finalStep())
	return p, nil
}

// entryStep 把一条分流条目换算成查询落点:只取域名类匹配与 routing 会定义的 geosite 规则集,都没有时跳过。
func (p *dnsPlan) entryStep(e model.RoutingEntry) (resolveStep, bool) {
	m := entryMatch(e.Match)
	for _, rs := range e.Match.RuleSets {
		if ruleSetDefined(p.in.Paths.RuleSetDir, rs) && !slices.Contains(m.ruleSets, routing.RuleSetTag(rs)) {
			m.ruleSets = append(m.ruleSets, routing.RuleSetTag(rs))
		}
	}
	if !m.hasDomainItems() && len(m.ruleSets) == 0 {
		return resolveStep{}, false
	}
	class, reject := classOf(e.Exit)
	return resolveStep{match: m, class: class, reject: reject}, true
}

// finalStep 兜底落点:兜底出口为直连 → 直连 DNS;为拒绝 → 空应答;否则代理 DNS(FakeIP 生效时 A/AAAA 走 FakeIP)。
func (p *dnsPlan) finalStep() resolveStep {
	class, reject := classOf(p.fallback)
	return resolveStep{match: matchSet{all: true}, class: class, reject: reject}
}

// classOf 按出口种类定回答者:直连 → 直连 DNS;拒绝 → 空应答;节点 / 组 / 链 → 代理 DNS。
func classOf(ref model.ExitRef) (serverClass, bool) {
	switch ref.Kind {
	case model.RefDirect:
		return classDirect, false
	case model.RefReject:
		return classProxy, true
	default:
		return classProxy, false
	}
}

// finalServerTag dns.final:内核在没有规则命中时用。兜底落点的规则总会命中,这里只作后备:与兜底落点取同一类
// 上游的首个,兜底为拒绝时取 dns-direct。
func (p *dnsPlan) finalServerTag() string {
	if p.fallback.Kind == model.RefDirect || p.fallback.Kind == model.RefReject {
		return kconfig.TagDNSDirect
	}
	return kconfig.TagDNSProxy
}

// ---- 服务器 -------------------------------------------------------------------

func (p *dnsPlan) servers(ctx context.Context) ([]option.DNSServerOptions, error) {
	var out []option.DNSServerOptions
	for _, c := range []serverClass{classDirect, classProxy, classNode} {
		for i, s := range p.up.of(c) {
			srv, err := p.buildServer(ctx, c, i, s)
			if err != nil {
				return nil, err
			}
			out = append(out, srv)
		}
	}
	if p.lanDNS {
		out = append(out, lanServerOptions())
	}
	if p.fakeIP {
		out = append(out, p.fakeipServer())
	}
	return out, nil
}

func (p *dnsPlan) buildServer(ctx context.Context, c serverClass, i int, s parsedServer) (option.DNSServerOptions, error) {
	detour := ""
	if c == classProxy {
		var err error
		if detour, err = p.proxyDetour(ctx, s); err != nil {
			return option.DNSServerOptions{}, err
		}
	}
	// 域名写的上游在不经出口时要先查询它的地址:指向引导直连 DNS;有出口时由远端查询,不设 domain_resolver(防泄漏)。
	var resolver *option.DomainResolveOptions
	if s.addr.hostIsDomain() && detour == "" {
		resolver = &option.DomainResolveOptions{Server: p.bootstrapTag}
	}
	dialer := option.DialerOptions{Detour: detour, DomainResolver: resolver}
	opts, err := buildServerOptions(s.addr, dialer)
	if err != nil {
		return option.DNSServerOptions{}, err
	}
	return option.DNSServerOptions{Type: s.addr.Type, Tag: c.serverTag(i), Options: opts}, nil
}

// proxyDetour 代理 DNS 经哪个出站查询:服务器自己的出口;没有时经首个代理组(firstProxyGroup),一个组都没有时
// 不经出站(返回空串)。不跟随兜底出口:兜底常是直连(迁移来的设置多是这样),代理 DNS 跟着直连查询就失去了意义。
// 引用的对象已不存在时经拒绝出站,查询直接失败:与 routing 对失效出口的处理一致,宁可查不到,
// 也不让代理 DNS 改走直连,整份配置照常加载。节点来源不可用等其他错误原样返回。
func (p *dnsPlan) proxyDetour(ctx context.Context, s parsedServer) (string, error) {
	ref := s.exit
	if ref == nil {
		if ref = firstProxyGroup(p.in.Settings.Groups); ref == nil {
			return "", nil
		}
	}
	tag, err := kconfig.TagOf(ctx, p.in, *ref)
	var me *model.Error
	if errors.As(err, &me) && me.Code == model.CodeBadRequest {
		slog.Default().Warn("dns: proxy DNS exit no longer exists, its queries are rejected",
			"server", s.field, "kind", ref.Kind, "id", ref.ID)
		return kconfig.TagReject, nil
	}
	return tag, err
}

// buildServerOptions 按上游类型组装内核服务器选项(v1.14.1 新式格式)。
func buildServerOptions(a serverAddr, dialer option.DialerOptions) (any, error) {
	remote := option.RemoteDNSServerOptions{
		RawLocalDNSServerOptions: option.RawLocalDNSServerOptions{DialerOptions: dialer},
		DNSServerAddressOptions:  option.DNSServerAddressOptions{Server: a.Host, ServerPort: a.Port},
	}
	switch a.Type {
	case C.DNSTypeUDP, C.DNSTypeTCP:
		return remote, nil
	case C.DNSTypeTLS, C.DNSTypeQUIC:
		return option.RemoteTLSDNSServerOptions{RemoteDNSServerOptions: remote}, nil
	case C.DNSTypeHTTPS, C.DNSTypeHTTP3:
		return option.RemoteHTTPSDNSServerOptions{
			RemoteTLSDNSServerOptions: option.RemoteTLSDNSServerOptions{RemoteDNSServerOptions: remote},
			Path:                      a.Path,
		}, nil
	case C.DNSTypeLocal:
		return option.LocalDNSServerOptions{RawLocalDNSServerOptions: option.RawLocalDNSServerOptions{DialerOptions: dialer}}, nil
	case C.DNSTypeDHCP:
		return option.DHCPDNSServerOptions{
			LocalDNSServerOptions: option.LocalDNSServerOptions{RawLocalDNSServerOptions: option.RawLocalDNSServerOptions{DialerOptions: dialer}},
			Interface:             a.Interface,
		}, nil
	default:
		return nil, fmt.Errorf("internal: unsupported DNS server type %q", a.Type)
	}
}

func (p *dnsPlan) fakeipServer() option.DNSServerOptions {
	opts := option.FakeIPDNSServerOptions{}
	v4 := badoption.Prefix(p.fakeV4)
	opts.Inet4Range = &v4
	if p.fakeV6.IsValid() {
		v6 := badoption.Prefix(p.fakeV6)
		opts.Inet6Range = &v6
	}
	return option.DNSServerOptions{Type: C.DNSTypeFakeIP, Tag: kconfig.TagDNSFakeIP, Options: opts}
}

// ---- 规则 ---------------------------------------------------------------------

func (p *dnsPlan) rules() []option.DNSRule {
	out := p.rewriteRules()
	seq := 0
	for _, step := range p.steps {
		for _, u := range step.units() {
			out = append(out, p.unitRules(u, step, &seq)...)
		}
	}
	return out
}

// units 把一个落点拆成若干匹配单元:域名类项合成一个单元(内核里同组取或),每个规则集单独成一个单元
// (同一条规则里的规则集与域名项之间是且,放一起会相互约束)。
func (s resolveStep) units() []matchUnit {
	if s.match.all {
		return []matchUnit{{all: true}}
	}
	var us []matchUnit
	m := s.match
	if m.hasDomainItems() {
		us = append(us, matchUnit{domains: m.domains, suffixes: m.suffixes, keywords: m.keywords, regexes: m.regexes})
	}
	for _, rs := range m.ruleSets {
		us = append(us, matchUnit{ruleSet: rs})
	}
	return us
}

// matchUnit 一条规则的匹配条件:要么一组域名类项,要么一个规则集,要么兜底(无条件)。
type matchUnit struct {
	domains  []string
	suffixes []string
	keywords []string
	regexes  []*regexp.Regexp
	ruleSet  string
	all      bool
}

func (u matchUnit) raw(queryTypes []option.DNSQueryType) option.RawDefaultDNSRule {
	var r option.RawDefaultDNSRule
	if len(u.domains) > 0 {
		r.Domain = badoption.Listable[string](u.domains)
	}
	if len(u.suffixes) > 0 {
		r.DomainSuffix = badoption.Listable[string](u.suffixes)
	}
	if len(u.keywords) > 0 {
		r.DomainKeyword = badoption.Listable[string](u.keywords)
	}
	for _, re := range u.regexes {
		r.DomainRegex = append(r.DomainRegex, re.String())
	}
	if u.ruleSet != "" {
		r.RuleSet = badoption.Listable[string]{u.ruleSet}
	}
	if len(queryTypes) > 0 {
		r.QueryType = badoption.Listable[option.DNSQueryType](queryTypes)
	}
	return r
}

// unitRules 生成一个匹配单元的规则:拒绝 → 空应答;代理且 FakeIP 生效 → HTTPS / SVCB 回空应答、A/AAAA 走 FakeIP、
// 其余走代理;否则按类回答。
func (p *dnsPlan) unitRules(u matchUnit, step resolveStep, seq *int) []option.DNSRule {
	if step.lan {
		return []option.DNSRule{dnsRule(u.raw(nil), routeAction(tagDNSLAN))}
	}
	if step.reject {
		return []option.DNSRule{dnsRule(u.raw(nil), predefinedEmptyAction())}
	}
	if step.class == classProxy && p.fakeIP {
		out := []option.DNSRule{
			dnsRule(u.raw(svcbQueryTypes()), predefinedEmptyAction()),
			dnsRule(u.raw(fakeIPQueryTypes()), routeAction(kconfig.TagDNSFakeIP)),
		}
		return append(out, p.raceRules(u, p.classTags(classProxy), seq)...)
	}
	return p.raceRules(u, p.classTags(step.class), seq)
}

// raceRules 把一个匹配单元的查询交给一类上游。单上游:一条 route。多上游并发:每个上游一条带同样条件的
// evaluate(各自的结果标签),随后每个标签一条 race respond(只接受 NOERROR 应答,谁先到用谁),
// 最后一条带同样条件的 route 回到首个上游,在都失败或都不是 NOERROR 时给出它的应答。
// 条件没命中时 evaluate 不发查询,对应的 respond 没有结果、不命中,查询照常落到后面的落点。
func (p *dnsPlan) raceRules(u matchUnit, tags []string, seq *int) []option.DNSRule {
	if len(tags) == 1 {
		return []option.DNSRule{dnsRule(u.raw(nil), routeAction(tags[0]))}
	}
	var out []option.DNSRule
	respondTags := make([]string, 0, len(tags))
	for _, serverTag := range tags {
		*seq++
		rt := fmt.Sprintf("dns-race%d", *seq)
		respondTags = append(respondTags, rt)
		out = append(out, dnsRule(u.raw(nil), evaluateAction(serverTag, rt)))
	}
	for _, rt := range respondTags {
		out = append(out, respondRaceRule(rt))
	}
	return append(out, dnsRule(u.raw(nil), routeAction(tags[0])))
}

func (p *dnsPlan) classTags(c serverClass) []string {
	n := len(p.up.of(c))
	out := make([]string, n)
	for i := range out {
		out[i] = c.serverTag(i)
	}
	return out
}

func fakeIPQueryTypes() []option.DNSQueryType {
	return []option.DNSQueryType{option.DNSQueryType(mdns.TypeA), option.DNSQueryType(mdns.TypeAAAA)}
}

// svcbQueryTypes HTTPS 与 SVCB 记录:FakeIP 生效时代理类落点对它们回空应答(理由见 doc.go「规则顺序」第 4 条)。
func svcbQueryTypes() []option.DNSQueryType {
	return []option.DNSQueryType{option.DNSQueryType(mdns.TypeHTTPS), option.DNSQueryType(mdns.TypeSVCB)}
}

// ---- 规则 / 动作构造 ----------------------------------------------------------

// dnsRule 一条 default 类型的 DNS 规则。动作一律显式写出(route 也写),否则上游编码时会丢掉 server。
func dnsRule(raw option.RawDefaultDNSRule, action option.DNSRuleAction) option.DNSRule {
	return option.DNSRule{
		Type: C.RuleTypeDefault,
		DefaultOptions: option.DefaultDNSRule{
			RawDefaultDNSRule: raw,
			DNSRuleAction:     action,
		},
	}
}

func routeAction(server string) option.DNSRuleAction {
	return option.DNSRuleAction{Action: C.RuleActionTypeRoute, RouteOptions: option.DNSRouteActionOptions{Server: server}}
}

func evaluateAction(server, tag string) option.DNSRuleAction {
	return option.DNSRuleAction{
		Action:          C.RuleActionTypeEvaluate,
		EvaluateOptions: option.DNSEvaluateActionOptions{Server: server, Tag: tag},
	}
}

func respondRaceRule(tag string) option.DNSRule {
	rc := option.DNSRCode(mdns.RcodeSuccess)
	raw := option.RawDefaultDNSRule{
		MatchResponse: &option.DNSRuleMatchResponse{Enabled: true, Tag: tag},
		ResponseRcode: &rc,
	}
	return dnsRule(raw, option.DNSRuleAction{Action: C.RuleActionTypeRespond, Race: true})
}

func predefinedEmptyAction() option.DNSRuleAction {
	rc := option.DNSRCode(mdns.RcodeSuccess)
	return option.DNSRuleAction{
		Action:            C.RuleActionTypePredefined,
		PredefinedOptions: option.DNSRouteActionPredefined{Rcode: &rc},
	}
}
