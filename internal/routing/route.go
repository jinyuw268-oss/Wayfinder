package routing

import (
	"context"
	"log/slog"
	"net/netip"
	"slices"

	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/option"

	"wayfinder/internal/kconfig"
)

// routeContributor kconfig.StageRoute:route 段的规则、规则集、兜底出口与默认域名 DNS。
// 只追加 / 填写本包负责的字段(rules、rule_set、final、default_domain_resolver、find_neighbor、
// dhcp_lease_files),前面阶段已设的字段(如透明代理设的 auto_detect_interface)原样保留。
type routeContributor struct{}

func (routeContributor) Name() string         { return "routing.route" }
func (routeContributor) Stage() kconfig.Stage { return kconfig.StageRoute }

func (routeContributor) Contribute(ctx context.Context, in *kconfig.Input, cfg *kconfig.Config) error {
	p, err := buildPlan(ctx, in)
	if err != nil {
		return err
	}
	if len(p.missing) > 0 {
		var absent, pending []string
		s := state.Load()
		for _, n := range p.missing {
			if s != nil && s.isAbsent(n) {
				absent = append(absent, n)
			} else {
				pending = append(pending, n)
			}
		}
		if len(pending) > 0 {
			slog.Default().Warn("routing: rule sets not downloaded yet, left out of the config", "rule_sets", pending)
		}
		if len(absent) > 0 {
			slog.Default().Warn("routing: rule sets not in the source, left out of the config", "rule_sets", absent)
		}
	}
	r := cfg.Options.Route
	if r == nil {
		r = &option.RouteOptions{}
		cfg.Options.Route = r
	}
	for i := range p.rules {
		r.Rules = append(r.Rules, p.rules[i].option())
	}
	for _, name := range p.public {
		r.RuleSet = append(r.RuleSet, option.RuleSet{
			Type:         C.RuleSetTypeLocal,
			Tag:          []string{RuleSetTag(name)},
			Format:       C.RuleSetFormatBinary,
			LocalOptions: option.LocalRuleSet{Path: ruleSetPath(in.Paths.RuleSetDir, name)},
		})
	}
	r.RuleSet = append(r.RuleSet, p.local.ruleSets(in.Paths.KernelDir)...)
	r.Final = p.final
	r.DefaultDomainResolver = &option.DomainResolveOptions{Server: kconfig.TagDNSDirect}
	if p.neighbor {
		// 内核在有 source_mac_address / source_hostname 规则时本来就会读邻居表;显式写上,并给出 dnsmasq 租约文件,
		// 主机名只能从租约里得到。
		r.FindNeighbor = true
		if !slices.Contains(r.DHCPLeaseFiles, leaseFile) {
			r.DHCPLeaseFiles = append(r.DHCPLeaseFiles, leaseFile)
		}
	}
	return nil
}

// ruleSets 本地规则集的定义,顺序与 Defined 一致。随节点变化的写成内核工作目录下的本地文件(内容见 localfiles.go),
// 只看设置的写成 inline 规则集:入口旁路与进内核集合只有 IP 段(透明代理入口按它们建地址集合)。
func (s LocalSets) ruleSets(kernelDir string) []option.RuleSet {
	var out []option.RuleSet
	inline := func(tag string, rule option.DefaultHeadlessRule) {
		out = append(out, option.RuleSet{
			Type: C.RuleSetTypeInline,
			Tag:  []string{tag},
			InlineOptions: option.PlainRuleSet{Rules: []option.HeadlessRule{
				{Type: C.RuleTypeDefault, DefaultOptions: rule},
			}},
		})
	}
	file := func(tag string) {
		out = append(out, option.RuleSet{
			Type:         C.RuleSetTypeLocal,
			Tag:          []string{tag},
			Format:       C.RuleSetFormatSource,
			LocalOptions: option.LocalRuleSet{Path: localRuleSetPath(kernelDir, tag)},
		})
	}
	if s.Direct {
		file(TagLocalDirectDomain)
		file(TagLocalDirectIP)
	}
	if s.NodeDNS {
		file(TagLocalNodeDNS)
	}
	if len(s.BypassCIDRs) > 0 {
		inline(TagLocalBypass, option.DefaultHeadlessRule{IPCIDR: prefixTexts(s.BypassCIDRs)})
	}
	if s.NodeBypass {
		file(TagLocalNodeBypass)
	}
	if len(s.KernelCIDRs) > 0 {
		inline(TagLocalKernel, option.DefaultHeadlessRule{IPCIDR: prefixTexts(s.KernelCIDRs)})
	}
	return out
}

func prefixTexts(list []netip.Prefix) []string {
	if len(list) == 0 {
		return nil
	}
	out := make([]string, len(list))
	for i, p := range list {
		out[i] = prefixText(p)
	}
	return out
}
