package routing

import (
	"context"
	"net/netip"
	"slices"
	"strings"

	"wayfinder/internal/kconfig"
	"wayfinder/internal/model"
)

// 本文件是 routing 与 dns / tproxy / diagnose 之间的共享约定:规则集标签、推算对象与结论、
// 本地规则集与透明代理入口的地址集合。dns / tproxy / diagnose 只经这里列出的名字使用本包。
// 那几个包都依赖这些名字与签名:需要更多能力时新增函数,不改已有签名。

// 规则集标签约定:
//   - 公共规则集(geosite / geoip)在内核 route.rule_set 里的标签就是规则集名(如 "geosite-cn"),
//     本地文件为 ports.Paths.RuleSetDir 下的「<名>.srs」(内核二进制规则集格式),由本包下载与更新;
//   - 面板生成的本地规则集以 kconfig.PrefixLocalRuleSet 开头:只看设置的以 inline 规则集写进配置;随节点变化的
//     写成 ports.Paths.KernelDir 下的「<标签>.json」(source 格式,经 kconfig.FileProducer 由内核管理写出),配置里
//     只有固定的标签与路径。
const (
	// TagLocalDirectDomain / TagLocalDirectIP 直连名单(「订阅和节点站点直连」开启时):订阅地址的主机与节点服务器,
	// 域名与 IP 分开两份文件(DNS 规则只引用域名那份)。
	TagLocalDirectDomain = kconfig.PrefixLocalRuleSet + "direct-domain"
	TagLocalDirectIP     = kconfig.PrefixLocalRuleSet + "direct-ip"
	// TagLocalNodeDNS 开了节点专用 DNS 的订阅的节点服务器域名(文件)。
	TagLocalNodeDNS = kconfig.PrefixLocalRuleSet + "node-dns"
	// TagLocalBypass 入口旁路的 IP 段:透明代理入口直接放行、不进内核(只看设置的部分)。
	TagLocalBypass = kconfig.PrefixLocalRuleSet + "bypass"
	// TagLocalNodeBypass 入口旁路的节点服务器 IP(「直连不进内核」也开启时,文件)。
	TagLocalNodeBypass = kconfig.PrefixLocalRuleSet + "node-bypass"
	// TagLocalKernel 入口白名单模式下必须进内核的 IP 段(FakeIP 地址池、走代理或拒绝的自定义 IP 段)。
	TagLocalKernel = kconfig.PrefixLocalRuleSet + "kernel"
)

const (
	prefixGeosite = "geosite-"
	prefixGeoIP   = "geoip-"
)

// RuleSetTag 返回规则集名在内核配置里的标签。
func RuleSetTag(name string) string { return name }

// NormalizeDomain 把域名换成内核比较用的形式(大小写、全角字符与全角句号按查询用途映射,非 ASCII 换成 Punycode,
// 去掉末尾的点);写法不合法时 ok 为 false。routing 的规则、dns 的规则与 diagnose 的推算输入都用它,三处的换算一致。
func NormalizeDomain(s string) (string, bool) { return normalizeDomain(s) }

// NormalizeSuffix 域名后缀:写法同 NormalizeDomain,可以带一个前导点(".example.com" 只命中子域名)。
func NormalizeSuffix(s string) (string, bool) { return normalizeSuffix(s) }

// NormalizeKeyword 域名关键字:转小写;含空白或控制字符时返回空串(不合法)。
func NormalizeKeyword(s string) string { return normalizeKeyword(s) }

// NormalizeMAC 把 MAC 换成内核比较用的小写冒号写法;只接受 6 字节的以太网地址(与终端策略的写法相同)。
func NormalizeMAC(s string) (string, bool) { return normalizeMAC(s) }

// LeaseHostname 按 IP(优先)或 MAC(NormalizeMAC 的写法)从本机 DHCP 租约里取终端的主机名;对不上或租约读不出时为空串。
// 内核的 source_hostname 也只认租约里的主机名,规则页推算据此按主机名套用终端策略。
func LeaseHostname(ip netip.Addr, mac string) string { return leaseHostname(ip, mac) }

// RuleSetKindOf 按名字判断规则集种类:geosite- / geoip- 开头为公共规则集,local- 开头为本地规则集。
func RuleSetKindOf(name string) (model.RuleSetKind, bool) {
	switch {
	case strings.HasPrefix(name, prefixGeosite) && len(name) > len(prefixGeosite):
		return model.RuleSetGeosite, true
	case strings.HasPrefix(name, prefixGeoIP) && len(name) > len(prefixGeoIP):
		return model.RuleSetGeoIP, true
	case strings.HasPrefix(name, kconfig.PrefixLocalRuleSet) && len(name) > len(kconfig.PrefixLocalRuleSet):
		return model.RuleSetLocal, true
	}
	return "", false
}

// Target 推算或诊断的对象。
type Target struct {
	// Domain 目标域名(小写、去掉末尾的点);目标是 IP 或关键字时为空。
	Domain string
	// IP 目标地址;只有域名、还没做 DNS 查询时为零值。
	IP netip.Addr
	// Port 目标端口;0 表示未知。
	Port uint16
	// Network "tcp" 或 "udp";空按 "tcp"。
	Network string
	// Keyword 关键字查询(既不是域名也不是 IP),只用于 domain_keyword 一类的匹配。
	Keyword string
	// SourceIP / SourceMAC / SourceHostname 来源终端,用于终端分流;全为零值时不考虑终端策略。
	SourceIP       netip.Addr
	SourceMAC      string
	SourceHostname string
}

// Decision 规则推算的结论,与内核按本包生成的 route.rules 顺序匹配的结果一致。
type Decision struct {
	Source model.RuleSource
	// EntryID / EntryName 命中的终端策略或分流条目;兜底时为空。
	EntryID   string
	EntryName string
	// Rule 命中的具体规则,写法同 model.RuleStep.Rule,如 "domain_suffix:google.com"、"rule_set:geosite-cn"。
	Rule string
	// Exit 出口引用;ExitTag 为其内核出站标签(direct / reject / 组名 / 链名 / 节点名)。
	Exit    model.ExitRef
	ExitTag string
	// Reject 为 true 时连接被拒绝(出口为拒绝,或屏蔽 QUIC 一类的动作规则)。
	Reject bool
}

// LocalSets 本包按设置与当前节点生成的本地规则集内容。随节点变化的三类(直连名单、节点专用 DNS 的域名、入口旁路的
// 节点 IP)写成本地规则集文件,写不写进配置只看设置(Direct / NodeDNS / NodeBypass),名单为空时也写:节点变了只改文件,
// 配置本身只剩出站有变化,内核能热替换时不必重新部署。其余只看设置,写成 inline 规则集。
type LocalSets struct {
	// Direct「订阅和节点站点直连」开着;DirectDomains / DirectCIDRs 为订阅地址的主机与节点服务器
	// (TagLocalDirectDomain / TagLocalDirectIP)。
	Direct        bool
	DirectDomains []string
	DirectCIDRs   []netip.Prefix
	// NodeDNS 节点专用 DNS 不为空、且有启用的订阅开了它;NodeDNSDomains 为这些订阅的节点服务器域名(TagLocalNodeDNS,
	// 用 IP 写的服务器不用查询,不进名单)。
	NodeDNS        bool
	NodeDNSDomains []string
	// BypassCIDRs 入口旁路(TagLocalBypass)只看设置的 IP 段。
	BypassCIDRs []netip.Prefix
	// NodeBypass「订阅和节点站点直连」与「直连不进内核」都开着;NodeBypassCIDRs 为节点服务器 IP 扣掉必须进内核的段
	// (TagLocalNodeBypass)。
	NodeBypass      bool
	NodeBypassCIDRs []netip.Prefix
	// KernelCIDRs 入口白名单模式下必须进内核(TagLocalKernel)的 IP 段。
	KernelCIDRs []netip.Prefix
}

// Defined 返回会写进 route.rule_set 的本地规则集标签:文件类按设置决定(名单为空也写),inline 类内容为空的不写。
func (s LocalSets) Defined() []string {
	var out []string
	if s.Direct {
		out = append(out, TagLocalDirectDomain, TagLocalDirectIP)
	}
	if s.NodeDNS {
		out = append(out, TagLocalNodeDNS)
	}
	if len(s.BypassCIDRs) > 0 {
		out = append(out, TagLocalBypass)
	}
	if s.NodeBypass {
		out = append(out, TagLocalNodeBypass)
	}
	if len(s.KernelCIDRs) > 0 {
		out = append(out, TagLocalKernel)
	}
	return out
}

// Has 报告 tag 是否会写进 route.rule_set(见 Defined)。
func (s LocalSets) Has(tag string) bool { return slices.Contains(s.Defined(), tag) }

// BuildLocalSets 按设置与当前节点(in.Nodes)算出本地规则集的内容。
func BuildLocalSets(ctx context.Context, in *kconfig.Input) (LocalSets, error) {
	return buildLocalSets(ctx, in)
}

// EntrySets 透明代理入口要用的地址集合标签:include 写进 tun 入站的 route_address_set(入口白名单模式),
// exclude 写进 route_exclude_address_set(入口旁路)。返回的每个标签都保证在本包生成的 route.rule_set 里有定义。
func EntrySets(ctx context.Context, in *kconfig.Input) (include, exclude []string, err error) {
	return entrySets(ctx, in)
}

// InRuleSet 报告 t 是否命中标签为 tag 的规则集:公共规则集读 in.Paths.RuleSetDir 下的 .srs 文件,
// 本地规则集按 BuildLocalSets 的内容。规则集文件不存在时返回 not_found 错误,不当作「未命中」。
func InRuleSet(ctx context.Context, in *kconfig.Input, tag string, t Target) (bool, error) {
	kind, ok := RuleSetKindOf(tag)
	if !ok {
		return false, model.Errorf(model.CodeBadRequest, "不是规则集名：%s", tag)
	}
	var local LocalSets
	if kind == model.RuleSetLocal {
		var err error
		if local, err = buildLocalSets(ctx, in); err != nil {
			return false, err
		}
	}
	m := &setMatcher{dir: in.Paths.RuleSetDir, local: local}
	et := newEvalTarget(t)
	return m.match(tag, &et)
}

// Explain 按与本包生成的 route.rules 相同的顺序推算 t 命中的规则与出口:t 带来源终端时终端策略在前,
// 其次是本包生成的动作规则(劫持 DNS、屏蔽 QUIC、端口放行等)与目标分流条目,最后是兜底出口。
func Explain(ctx context.Context, in *kconfig.Input, t Target) (Decision, error) {
	p, err := buildPlan(ctx, in)
	if err != nil {
		return Decision{}, err
	}
	m := &setMatcher{dir: in.Paths.RuleSetDir, local: p.local}
	return p.explain(m, t)
}
