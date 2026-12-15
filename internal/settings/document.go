package settings

import (
	"time"

	"wayfinder/internal/model"
)

// SchemaVersion 当前设置文档的结构版本。结构变化时递增,由存储实现负责从旧版本迁移。
const SchemaVersion = 3

// Document 面板的全部持久化设置。
type Document struct {
	SchemaVersion int `json:"schemaVersion"`
	// Revision 每次成功写入递增,由存储实现维护。
	Revision      int64                  `json:"revision"`
	Subscriptions []model.Subscription   `json:"subscriptions"`
	Groups        []model.Group          `json:"groups"`
	Routing       Routing                `json:"routing"`
	Terminals     []model.TerminalPolicy `json:"terminals"`
	StrictDevices []model.StrictDevice   `json:"strictDevices"`
	Chains        []model.Chain          `json:"chains"`
	SharedServers []model.SharedServer   `json:"sharedServers"`
	ShareLinks    []model.ShareLink      `json:"shareLinks"`
	DNS           DNS                    `json:"dns"`
	TProxy        TProxy                 `json:"tproxy"`
	Probe         Probe                  `json:"probe"`
	Kernel        Kernel                 `json:"kernel"`
	Panel         Panel                  `json:"panel"`
	// Auth 鉴权数据,只给鉴权模块使用,任何接口都不返回。
	Auth Auth `json:"auth"`
}

// Section 设置文档的一个部分,用于变更通知与默认值登记。
type Section string

const (
	SectionSubscriptions Section = "subscriptions" // 订阅(internal/subscription)
	SectionGroups        Section = "groups"        // 节点组(internal/outbound)
	SectionRouting       Section = "routing"       // 目标分流(internal/routing)
	SectionTerminals     Section = "terminals"     // 终端策略(internal/routing)
	SectionStrictDevices Section = "strictDevices" // 独立严格代理设备（不参与面板备份）
	SectionChains        Section = "chains"        // 链式代理(internal/routing)
	SectionSharedServers Section = "sharedServers" // 共享网络(internal/share)
	SectionShareLinks    Section = "shareLinks"    // 订阅分享(internal/subscription/sharelink)
	SectionDNS           Section = "dns"           // DNS(internal/dns)
	SectionTProxy        Section = "tproxy"        // 透明代理(internal/tproxy)
	SectionProbe         Section = "probe"         // 测速设置(internal/probe)
	SectionKernel        Section = "kernel"        // 内核设置(internal/kernel)
	SectionPanel         Section = "panel"         // 面板设置(internal/backup)
	SectionAuth          Section = "auth"          // 鉴权数据(internal/auth;它的变化不发设置变更通知)
)

// EnumValues 供前端类型生成。
func (Section) EnumValues() []string {
	out := make([]string, 0, len(AllSections))
	for _, s := range AllSections {
		out = append(out, string(s))
	}
	return out
}

// AllSections 全部部分,按文档顺序。
var AllSections = []Section{
	SectionSubscriptions, SectionGroups, SectionRouting, SectionTerminals, SectionStrictDevices, SectionChains,
	SectionSharedServers, SectionShareLinks, SectionDNS, SectionTProxy, SectionProbe,
	SectionKernel, SectionPanel, SectionAuth,
}

// Routing 目标分流设置(internal/routing)。
type Routing struct {
	EntryMode model.EntryMode      `json:"entryMode"`
	Entries   []model.RoutingEntry `json:"entries"`
	// Fallback 未命中任何条目时的出口。
	Fallback model.ExitRef `json:"fallback"`
	// SubscriptionSitesDirect 订阅和节点站点直连:订阅地址与节点服务器的域名 / IP 一律直连。
	SubscriptionSitesDirect bool `json:"subscriptionSitesDirect"`
	// DirectBypassKernel 直连不进内核:被判直连的目标在透明代理入口直接放行。
	DirectBypassKernel bool `json:"directBypassKernel"`
	// RuleSetSource 公共规则集的下载地址模板,{name} 替换为规则集名;空表示用默认来源。
	RuleSetSource string `json:"ruleSetSource,omitempty"`
	// RuleSetUpdate 规则集定时更新。
	RuleSetUpdate model.AutoUpdate `json:"ruleSetUpdate"`
}

// DNSServer 一个 DNS 上游,地址写法:
// "223.5.5.5"(UDP)、"tcp://1.1.1.1"、"tls://dns.google"、"https://1.1.1.1/dns-query"、
// "quic://dns.adguard-dns.com"、"h3://dns.google/dns-query"、"dhcp://auto"、"local"。
type DNSServer struct {
	Address string `json:"address"`
	// Exit 代理 DNS 经哪个出口查询;直连 DNS 为空。
	Exit *model.ExitRef `json:"exit,omitempty"`
}

// FakeIP 设置。
type FakeIP struct {
	Enabled    bool   `json:"enabled"`
	Inet4Range string `json:"inet4Range,omitempty"`
	Inet6Range string `json:"inet6Range,omitempty"`
}

// DNSRewriteMatch DNS 改写匹配域名的方式。
type DNSRewriteMatch string

const (
	RewriteExact  DNSRewriteMatch = "exact"  // 只匹配这个域名
	RewriteSuffix DNSRewriteMatch = "suffix" // 匹配这个域名和它的所有子域名
)

// EnumValues 供前端类型生成。
func (DNSRewriteMatch) EnumValues() []string {
	return []string{string(RewriteExact), string(RewriteSuffix)}
}

// DNSRewrite 一条 DNS 改写(为域名自定义应答):查询的域名命中时直接回答设定的地址,不再查询上游。
type DNSRewrite struct {
	// Domain 域名,不带通配符;要连子域名一起改写时匹配方式选 suffix。
	Domain string          `json:"domain"`
	Match  DNSRewriteMatch `json:"match"`
	// Addresses 回答的 IPv4 / IPv6 地址,至少一个。
	Addresses []string `json:"addresses"`
	Enabled   bool     `json:"enabled"`
}

// DNS 设置(internal/dns)。
type DNS struct {
	ProxyServers  []DNSServer `json:"proxyServers"`
	DirectServers []DNSServer `json:"directServers"`
	// NodeServers 只用于查询节点服务器域名的 DNS(订阅开了 NodeDNS 时使用),不混入普通网站与局域网查询。
	NodeServers []DNSServer `json:"nodeServers,omitempty"`
	FakeIP      FakeIP      `json:"fakeip"`
	// Hijack 在防火墙层把局域网 DNS 劫持进内核。
	Hijack bool `json:"hijack"`
	// Strategy prefer_ipv4 / prefer_ipv6 / ipv4_only / ipv6_only。
	Strategy string `json:"strategy"`
	// DirectAnswer 直连应答在回复前写入放行集(需要内核 direct_answer 能力)。
	DirectAnswer bool `json:"directAnswer"`
	// Rewrites DNS 改写,按顺序取第一条命中的启用条目;排在其余 DNS 规则之前。
	Rewrites []DNSRewrite `json:"rewrites,omitempty"`
}

// PortFilterMode 按端口筛选的方式。上游内核不能按端口在透明代理入口放行,筛选由内核的路由规则实现:
// 筛出的连接经路由规则直连出去,仍经过内核,只是不走代理;这条规则排在目标分流条目之前。
type PortFilterMode string

const (
	PortsAll       PortFilterMode = "all"       // 全部端口按目标分流
	PortsWhitelist PortFilterMode = "whitelist" // 只有所列端口按目标分流,其余端口的连接经路由规则直连出去(仍经过内核)
	PortsBlacklist PortFilterMode = "blacklist" // 所列端口的连接经路由规则直连出去(仍经过内核),其余按目标分流
)

// EnumValues 供前端类型生成。
func (PortFilterMode) EnumValues() []string {
	return []string{string(PortsAll), string(PortsWhitelist), string(PortsBlacklist)}
}

// PortFilter 按端口筛选:哪些端口的连接直连出去(仍经过内核,见 PortFilterMode)。
type PortFilter struct {
	Mode PortFilterMode `json:"mode"`
	// Ports 端口与端口段,如 "80,443,8000-8100"。
	Ports string `json:"ports,omitempty"`
}

// TunParams TUN 高级参数。
type TunParams struct {
	InterfaceName string `json:"interfaceName"`
	MTU           int    `json:"mtu,omitzero"`
	// Stack system / gvisor / mixed。
	Stack         string `json:"stack"`
	Inet4Address  string `json:"inet4Address"`
	Inet6Address  string `json:"inet6Address,omitempty"`
	UDPTimeoutSec int    `json:"udpTimeoutSec,omitzero"`
	StrictRoute   bool   `json:"strictRoute"`
}

// TProxy 透明代理设置(internal/tproxy)。不自写防火墙规则,由内核 auto_redirect 实现。
type TProxy struct {
	Mode       model.TProxyMode `json:"mode"`
	PortFilter PortFilter       `json:"portFilter"`
	BlockQUIC  bool             `json:"blockQuic"`
	IPv6       bool             `json:"ipv6"`
	Tun        TunParams        `json:"tun"`
}

// Probe 全局测速与调度设置(internal/probe)。
type Probe struct {
	// URL 测速地址(节点与组测速、网络检测的代理一项);DomesticURL 国内测速地址(网络检测的直连一项,经直连出站访问)。
	URL          string `json:"url"`
	DomesticURL  string `json:"domesticUrl"`
	AcceptStatus string `json:"acceptStatus,omitempty"`
	TimeoutMs    int    `json:"timeoutMs"`
	// Concurrency 全部测速共用的并发额度;ReservedCritical / ReservedInteractive 为前两档保留的名额。
	Concurrency         int `json:"concurrency"`
	ReservedCritical    int `json:"reservedCritical"`
	ReservedInteractive int `json:"reservedInteractive"`
	// MinIntervalMs 相邻两次发起测速的最小间隔。
	MinIntervalMs int `json:"minIntervalMs"`
	// SlowThresholdMs 延迟达到它判为「延迟偏高」。
	SlowThresholdMs int `json:"slowThresholdMs"`
	// RecheckDelaySec 正在使用的节点测速失败后,隔多久复查。
	RecheckDelaySec int `json:"recheckDelaySec"`
	// BackgroundIntervalSec 后台定时测速间隔;0 表示不做后台测速。
	BackgroundIntervalSec int `json:"backgroundIntervalSec"`
}

// Kernel 内核运行设置(internal/kernel)。
type Kernel struct {
	Autostart bool `json:"autostart"`
	// LogLevel 内核日志级别:debug / info / warn / error。
	LogLevel string `json:"logLevel"`
	// ClashAPIListen 内核管理接口监听地址(只听回环)。
	ClashAPIListen string `json:"clashApiListen"`
	// ClashAPISecret 内核管理接口密钥,首次启动随机生成。
	ClashAPISecret string `json:"clashApiSecret" wf:"secret"`
	// LocalInboundPort 回环混合入站端口,供面板经内核发起诊断与拉取。
	LocalInboundPort int `json:"localInboundPort"`
	// DNSInboundPort 内核 DNS 入站端口(供 dnsmasq 转发)。
	DNSInboundPort int `json:"dnsInboundPort"`
}

// PanelFont 界面字体。只用系统字体栈,不随产品分发字体文件。
type PanelFont string

const (
	FontSystem PanelFont = "system" // 系统无衬线
	FontSerif  PanelFont = "serif"  // 系统衬线
	FontMono   PanelFont = "mono"   // 系统等宽
)

// EnumValues 供前端类型生成。
func (PanelFont) EnumValues() []string {
	return []string{string(FontSystem), string(FontSerif), string(FontMono)}
}

// PanelTheme 界面配色。
type PanelTheme string

const (
	ThemeSystem PanelTheme = "system" // 随系统亮 / 暗切换
	ThemeLight  PanelTheme = "light"  // 浅色
	ThemeDark   PanelTheme = "dark"   // 深色
)

// EnumValues 供前端类型生成。
func (PanelTheme) EnumValues() []string {
	return []string{string(ThemeSystem), string(ThemeLight), string(ThemeDark)}
}

// Panel 面板设置(internal/backup)。
type Panel struct {
	// Font 界面字体。
	Font PanelFont `json:"font"`
	// Theme 界面配色。
	Theme PanelTheme `json:"theme"`
	// TimeZone IANA 时区名;空表示用系统时区。
	TimeZone string `json:"timeZone,omitempty"`
	// Sites 概览上检测的常用网站,最多 8 个。用户清空后保持空列表,不再填回缺省。
	Sites []WatchSite `json:"sites,omitempty"`
}

// WatchSite 一个常用网站。
type WatchSite struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

// Auth 鉴权数据(internal/auth)。
type Auth struct {
	PasswordHash  string     `json:"passwordHash,omitempty" wf:"secret"`
	PasswordSetAt *time.Time `json:"passwordSetAt,omitempty"`
	// SessionKey 会话签名密钥。
	SessionKey string `json:"sessionKey,omitempty" wf:"secret"`
}
