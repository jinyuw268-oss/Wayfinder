package dns

import (
	"fmt"
	"net/netip"
	"strings"

	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing/common/json/badoption"

	mdns "github.com/miekg/dns"

	"wayfinder/internal/model"
	"wayfinder/internal/routing"
	"wayfinder/internal/settings"
)

const (
	// maxRewrites DNS 改写最多几条;每条按匹配方式展开成 3 或 6 条规则(见 rewriteRules)。
	maxRewrites = 256
	// maxRewriteAddresses 每条改写最多几个地址。
	maxRewriteAddresses = 8
	// rewriteTTL 改写应答的 TTL(秒):改了设置之后,终端最多过这么久就会用上新地址。
	rewriteTTL = 60
)

// rewriteRule 一条启用的 DNS 改写:域名已规范化,地址按 IPv4 / IPv6 分开,各自保持填写顺序。
type rewriteRule struct {
	domain string
	suffix bool
	v4, v6 []netip.Addr
}

// matches 报告规范化后的域名是否命中:完整匹配只认这个域名,后缀匹配还认它的子域名。
func (r rewriteRule) matches(domain string) bool {
	return domain == r.domain || (r.suffix && strings.HasSuffix(domain, "."+r.domain))
}

// parseRewrites 核对全部改写条目(停用的也核对),返回启用的条目,保持顺序。域名经 routing.NormalizeDomain 规范化,
// 不接受通配符与 IP;匹配方式为 exact / suffix;地址 1–8 个,都是不带区域的 IP 字面量(IPv4 映射的 IPv6 地址要写成
// IPv4),同一条里不重复;域名与匹配方式都相同的条目只能有一条(后面那条永远命中不了)。
func parseRewrites(list []settings.DNSRewrite) ([]rewriteRule, error) {
	if len(list) > maxRewrites {
		return nil, badField("rewrites", fmt.Sprintf("最多 %d 条", maxRewrites))
	}
	var out []rewriteRule
	seen := map[rewriteKey]int{}
	for i, rw := range list {
		field := fmt.Sprintf("rewrites[%d]", i)
		domain, ok := routing.NormalizeDomain(rw.Domain)
		if _, err := netip.ParseAddr(strings.Trim(strings.TrimSpace(rw.Domain), "[]")); err == nil {
			ok = false
		}
		if !ok {
			return nil, badField(field+".domain", fmt.Sprintf("%q 不是合法的域名（不带通配符；要连子域名一起改写时匹配方式选「匹配子域名」）", rw.Domain))
		}
		var suffix bool
		switch rw.Match {
		case settings.RewriteExact:
		case settings.RewriteSuffix:
			suffix = true
		default:
			return nil, badField(field+".match", "须为 exact 或 suffix")
		}
		key := rewriteKey{domain, suffix}
		if j, dup := seen[key]; dup {
			return nil, badField(field+".domain", fmt.Sprintf("与 rewrites[%d] 的域名和匹配方式都相同", j))
		}
		seen[key] = i
		r, err := parseRewriteAddresses(field+".addresses", rw.Addresses)
		if err != nil {
			return nil, err
		}
		if rw.Enabled {
			r.domain, r.suffix = domain, suffix
			out = append(out, r)
		}
	}
	return out, nil
}

type rewriteKey struct {
	domain string
	suffix bool
}

func parseRewriteAddresses(field string, list []string) (rewriteRule, error) {
	var r rewriteRule
	switch {
	case len(list) == 0:
		return r, badField(field, "至少填一个地址")
	case len(list) > maxRewriteAddresses:
		return r, badField(field, fmt.Sprintf("最多 %d 个地址", maxRewriteAddresses))
	}
	seen := map[netip.Addr]int{}
	for i, s := range list {
		a, err := netip.ParseAddr(strings.TrimSpace(s))
		switch {
		case err != nil:
			return r, badField(field, fmt.Sprintf("%q 不是合法的 IPv4 或 IPv6 地址", s))
		case a.Zone() != "":
			return r, badField(field, fmt.Sprintf("%s 带了网卡区域，改写只能回答不带区域的地址", s))
		case a.Is4In6():
			return r, badField(field, fmt.Sprintf("%s 是 IPv4 映射的 IPv6 地址，请直接写 IPv4 地址 %s", s, a.Unmap()))
		}
		if j, dup := seen[a]; dup {
			return r, badField(field, fmt.Sprintf("第 %d 个地址与第 %d 个重复", i+1, j+1))
		}
		seen[a] = i
		if a.Is4() {
			r.v4 = append(r.v4, a)
		} else {
			r.v6 = append(r.v6, a)
		}
	}
	return r, nil
}

// answerAddrs 按查询策略取改写回答的地址:只取 IPv4 / 只取 IPv6 时另一种不回答(与 dns.strategy 对上游应答的处理一致,
// 透明代理没开 IPv6 时 AAAA 一律空应答)。
func (r rewriteRule) answerAddrs(strategy option.DomainStrategy) (v4, v6 []netip.Addr) {
	switch strategy {
	case option.DomainStrategy(C.DomainStrategyIPv4Only):
		return r.v4, nil
	case option.DomainStrategy(C.DomainStrategyIPv6Only):
		return nil, r.v6
	}
	return r.v4, r.v6
}

// rewriteRules 生成全部改写规则,排在其余 DNS 规则之前。每条改写的每个匹配条件生成三条 predefined 规则:A 查询回答
// IPv4 地址、AAAA 查询回答 IPv6 地址(没有这种地址时空应答),其余类型的查询一律空应答。其余类型也拦下:HTTPS / SVCB
// 记录里的地址提示会让终端绕过改写,MX、TXT 等也不该再拿真实域名去问上游。
//
// 上游的 predefined 不按查询类型筛选记录,所以按类型分开写;记录名以「*」开头时上游把它换成查询名(区分大小写地比较
// 后缀),所以完整匹配写一条域名条件、记录名就是域名本身;后缀匹配另加一条「.域名」的后缀条件(只命中子域名),
// 记录名写成「*.域名」。
func (p *dnsPlan) rewriteRules() []option.DNSRule {
	var out []option.DNSRule
	for _, r := range p.rewrites {
		v4, v6 := r.answerAddrs(p.strategy)
		conds := []rewriteCond{{option.RawDefaultDNSRule{Domain: badoption.Listable[string]{r.domain}}, r.domain + "."}}
		if r.suffix {
			conds = append(conds, rewriteCond{
				option.RawDefaultDNSRule{DomainSuffix: badoption.Listable[string]{"." + r.domain}}, "*." + r.domain + ".",
			})
		}
		for _, c := range conds {
			a, aaaa := c.raw, c.raw
			a.QueryType = badoption.Listable[option.DNSQueryType]{option.DNSQueryType(mdns.TypeA)}
			aaaa.QueryType = badoption.Listable[option.DNSQueryType]{option.DNSQueryType(mdns.TypeAAAA)}
			out = append(out,
				dnsRule(a, predefinedAnswerAction(c.name, v4)),
				dnsRule(aaaa, predefinedAnswerAction(c.name, v6)),
				dnsRule(c.raw, predefinedEmptyAction()),
			)
		}
	}
	return out
}

// rewriteCond 改写的一个匹配条件与应答记录名。
type rewriteCond struct {
	raw  option.RawDefaultDNSRule
	name string
}

// predefinedAnswerAction 回答 addrs 的 predefined 动作(rcode NOERROR,记录名为 name);没有地址时为空应答。
func predefinedAnswerAction(name string, addrs []netip.Addr) option.DNSRuleAction {
	if len(addrs) == 0 {
		return predefinedEmptyAction()
	}
	action := predefinedEmptyAction()
	for _, a := range addrs {
		hdr := mdns.RR_Header{Name: name, Class: mdns.ClassINET, Ttl: rewriteTTL}
		var rr mdns.RR
		if a.Is4() {
			hdr.Rrtype = mdns.TypeA
			rr = &mdns.A{Hdr: hdr, A: a.AsSlice()}
		} else {
			hdr.Rrtype = mdns.TypeAAAA
			rr = &mdns.AAAA{Hdr: hdr, AAAA: a.AsSlice()}
		}
		action.PredefinedOptions.Answer = append(action.PredefinedOptions.Answer, option.DNSRecordOptions{RR: rr})
	}
	return action
}

// rewriteFor 第一条命中 domain(已规范化)的启用改写。
func (p *dnsPlan) rewriteFor(domain string) (rewriteRule, bool) {
	for _, r := range p.rewrites {
		if r.matches(domain) {
			return r, true
		}
	}
	return rewriteRule{}, false
}

// rewriteAnswer 改写的推算结论:Resolver rewrite,没有服务器;Answers 为按查询策略回答的地址(「A <地址>」「AAAA <地址>」)。
func (p *dnsPlan) rewriteAnswer(r rewriteRule) model.DNSStep {
	step := model.DNSStep{Resolver: model.ResolverRewrite}
	v4, v6 := r.answerAddrs(p.strategy)
	for _, a := range v4 {
		step.Answers = append(step.Answers, "A "+a.String())
	}
	for _, a := range v6 {
		step.Answers = append(step.Answers, "AAAA "+a.String())
	}
	return step
}
