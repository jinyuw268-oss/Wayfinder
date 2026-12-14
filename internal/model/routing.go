package model

import "time"

// EntryMode 透明代理入口模式。
type EntryMode string

const (
	// EntryWhitelist 入口白名单:只有命中「需要进内核」名单的目标进内核,其余在入口直接放行。
	EntryWhitelist EntryMode = "whitelist"
	// EntryBlacklist 入口黑名单:除命中旁路名单的目标外都进内核。
	EntryBlacklist EntryMode = "blacklist"
)

// EnumValues 供前端类型生成。
func (EntryMode) EnumValues() []string {
	return []string{string(EntryWhitelist), string(EntryBlacklist)}
}

// RouteMatch 分流条目的匹配条件,任一条命中即命中该条目。
type RouteMatch struct {
	// RuleSets 规则集名,如 "geosite-cn"、"geoip-telegram"(公共来源,见 RuleSetInfo)。
	RuleSets       []string `json:"ruleSets,omitempty"`
	Domains        []string `json:"domains,omitempty"`
	DomainSuffixes []string `json:"domainSuffixes,omitempty"`
	DomainKeywords []string `json:"domainKeywords,omitempty"`
	DomainRegexes  []string `json:"domainRegexes,omitempty"`
	IPCIDRs        []string `json:"ipCidrs,omitempty"`
	// Ports 目标端口或端口段,如 "443"、"8000-8100"。
	Ports []string `json:"ports,omitempty"`
}

// RoutingEntry 目标分流条目(按目的地分流)。
type RoutingEntry struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Builtin 内置条目:可改出口、可开关、可恢复默认,不可删除。
	Builtin bool       `json:"builtin"`
	Enabled bool       `json:"enabled"`
	Exit    ExitRef    `json:"exit"`
	Match   RouteMatch `json:"match"`
}

// RoutingEntryPatch 单条分流条目的局部修改;为 null 的字段不改。
type RoutingEntryPatch struct {
	Enabled *bool    `json:"enabled,omitempty"`
	Exit    *ExitRef `json:"exit,omitempty"`
}

// RuleSetKind 规则集种类。
type RuleSetKind string

const (
	RuleSetGeosite RuleSetKind = "geosite"
	RuleSetGeoIP   RuleSetKind = "geoip"
	RuleSetLocal   RuleSetKind = "local" // 面板按设置生成的本地规则集(直连集合等)
)

// EnumValues 供前端类型生成。
func (RuleSetKind) EnumValues() []string {
	return []string{string(RuleSetGeosite), string(RuleSetGeoIP), string(RuleSetLocal)}
}

// RuleSetInfo 规则集的本地状态。
type RuleSetInfo struct {
	Name string      `json:"name"`
	Kind RuleSetKind `json:"kind"`
	// Source 公共数据来源说明(仓库名或地址,不含凭据)。
	Source    string     `json:"source,omitempty"`
	UpdatedAt *time.Time `json:"updatedAt,omitempty"`
	SizeBytes int64      `json:"sizeBytes"`
	// UsedBy 引用它的分流条目 id。
	UsedBy []string `json:"usedBy,omitempty"`
	// Missing 来源里没有这个规则集:最近一次下载时来源的每个下载地址都回 404。
	Missing bool `json:"missing,omitempty"`
	// LastError 最近一次下载失败的原因(立即更新、定时更新与后台补下载都算);之后下载成功即清空。
	// 只记在面板进程的内存里,面板重启后为空,直到下一次下载。
	LastError string `json:"lastError,omitempty"`
	// LastErrorAt 最近一次下载失败的时间。
	LastErrorAt *time.Time `json:"lastErrorAt,omitempty"`
}

// RuleSetUpdateResult 规则集更新结果。
type RuleSetUpdateResult struct {
	Updated []string  `json:"updated"`
	Failed  []string  `json:"failed,omitempty"`
	Errors  []string  `json:"errors,omitempty"`
	At      time.Time `json:"at"`
}

// DNSResolverKind 一次域名查询由哪类 DNS 回答。
type DNSResolverKind string

const (
	ResolverDirect  DNSResolverKind = "direct"  // 直连 DNS
	ResolverProxy   DNSResolverKind = "proxy"   // 代理 DNS(经出口)
	ResolverFakeIP  DNSResolverKind = "fakeip"  // FakeIP
	ResolverCache   DNSResolverKind = "cache"   // 命中缓存
	ResolverSystem  DNSResolverKind = "system"  // 路由器系统 DNS(dnsmasq 等)
	ResolverNone    DNSResolverKind = "none"    // 目标是 IP,无需查询
	ResolverRewrite DNSResolverKind = "rewrite" // DNS 改写:按设置直接回答,不查询上游
)

// EnumValues 供前端类型生成。
func (DNSResolverKind) EnumValues() []string {
	return []string{
		string(ResolverDirect), string(ResolverProxy), string(ResolverFakeIP),
		string(ResolverCache), string(ResolverSystem), string(ResolverNone), string(ResolverRewrite),
	}
}

// EntryDecision 透明代理入口对目标的判定。
type EntryDecision string

const (
	EntryKernel EntryDecision = "kernel" // 进内核
	EntryBypass EntryDecision = "bypass" // 入口旁路,不进内核
)

// EnumValues 供前端类型生成。
func (EntryDecision) EnumValues() []string {
	return []string{string(EntryKernel), string(EntryBypass)}
}

// RuleSource 最终判定来自哪一层。
type RuleSource string

const (
	RuleFromTerminal RuleSource = "terminal" // 终端策略命中(覆盖目标分流)
	RuleFromTarget   RuleSource = "target"   // 目标分流条目
	RuleFromFallback RuleSource = "fallback" // 未命中任何条目,走兜底
)

// EnumValues 供前端类型生成。
func (RuleSource) EnumValues() []string {
	return []string{string(RuleFromTerminal), string(RuleFromTarget), string(RuleFromFallback)}
}

// DNSStep 路径中的 DNS 一步。
type DNSStep struct {
	Resolver DNSResolverKind `json:"resolver"`
	// Server 实际回答的服务器标签或地址(不含凭据)。
	Server string `json:"server,omitempty"`
	// Answers 应答记录,每条写成「<记录类型> <值>」,如 "A 93.184.216.34"、"AAAA 2001:db8::1"、
	// "CNAME edge.example.net"(域名末尾不带点);记录类型只有 A、AAAA、CNAME。
	Answers    []string `json:"answers,omitempty"`
	DurationMs int      `json:"durationMs,omitzero"`
	Error      *Error   `json:"error,omitempty"`
}

// EntryStep 路径中的入口一步。
type EntryStep struct {
	Decision EntryDecision `json:"decision"`
	// Via 进内核的方式:auto_redirect / tun;旁路时为空。
	Via TProxyMode `json:"via,omitempty"`
	// MatchedSet 判定依据的地址集合名(如旁路集合),没有时为空。
	MatchedSet string `json:"matchedSet,omitempty"`
}

// RuleStep 路径中的规则匹配一步。
type RuleStep struct {
	Source    RuleSource `json:"source"`
	EntryID   string     `json:"entryId,omitempty"`
	EntryName string     `json:"entryName,omitempty"`
	// Rule 命中的具体规则,如 "domain_suffix:google.com"、"rule_set:geosite-cn"。
	Rule string `json:"rule,omitempty"`
}

// ExitStep 路径中的出口一步。
type ExitStep struct {
	Exit     ExitRef `json:"exit"`
	ExitName string  `json:"exitName,omitempty"`
	// Chain 实际经过的出站链,从组到最终节点,如 ["Google","自动选择","香港 01"]。
	Chain []string `json:"chain,omitempty"`
	// HTTPStatus 真实访问得到的状态码(只有真实路由诊断有)。
	HTTPStatus int    `json:"httpStatus,omitzero"`
	DelayMs    int    `json:"delayMs,omitzero"`
	Error      *Error `json:"error,omitempty"`
}

// TraceNote 附加说明:语义码 + 参数,文案由前端按 Code 映射。
type TraceNote struct {
	Code TraceNoteCode `json:"code"`
	// Params 参数,键为 TraceNoteParam 的取值;哪个码带哪些键见该码的说明,没写参数的码不带。
	Params map[string]string `json:"params,omitempty"`
}

// TraceNoteCode 附加说明的语义码。
type TraceNoteCode string

const (
	// NoteGatewayRepointed 旁路由形态:虚拟终端的网关 / DNS 已改指本机,结果不代表某台真实终端。
	// 参数 dhcpGateway、dhcpDns、repointedTo。
	NoteGatewayRepointed TraceNoteCode = "gateway_repointed"
	// NoteLogStreamTimeout 没等到内核的 DNS 日志,DNS 一步的结论来自应答本身。日志流出错结束时带参数 error。
	NoteLogStreamTimeout TraceNoteCode = "log_stream_timeout"
	// NoteKernelModeNoEntry 内核诊断经内核回环入站发起,看不到入口旁路。
	NoteKernelModeNoEntry TraceNoteCode = "kernel_mode_no_entry"
	// NoteKernelStopped 内核未运行,只能给出推算结果。
	NoteKernelStopped TraceNoteCode = "kernel_stopped"
	// NoteVirtualClientLimit 设备缺少 veth / ip-full,不能模拟终端;出现在 not_supported 错误的 detail.notes 里。
	NoteVirtualClientLimit TraceNoteCode = "virtual_client_unsupported"
	// NoteDNSQueried 规则页推算为了给出入口判定,经内核做了一次真实的直连 DNS 查询,DNS 一步的应答来自这次查询。
	NoteDNSQueried TraceNoteCode = "dns_queried"
	// NoteConnectionNotObserved 推算应进内核,但访问期间内核连接表里没有这次访问(可能被拒绝,或内核没有登记)。
	// 参数 rule、exit。
	NoteConnectionNotObserved TraceNoteCode = "connection_not_observed"
	// NotePredictionMismatch 内核实际选择的出口与按当前设置推算的不一致(设置可能尚未下发到内核)。
	// 参数 predicted、actual。
	NotePredictionMismatch TraceNoteCode = "prediction_mismatch"
	// NoteEntryNeedsAddress 规则页推算拿不到目标地址(关键字、代理 DNS 在远端查询、DNS 拒绝、直连 DNS 查询失败或内核不在跑),
	// 而透明代理入口要按地址判定:入口一步留空,规则与出口按进内核给出。
	NoteEntryNeedsAddress TraceNoteCode = "entry_needs_address"
	// NoteFakeIPAddress 规则页推算的目标是 FakeIP 地址:内核会把它换回当初查询的域名再按域名分流(没有记录时断开),
	// 推算不知道它对应哪个域名,只给入口一步。
	NoteFakeIPAddress TraceNoteCode = "fakeip_address"
	// NoteDNSHijacked 规则页推算命中劫持 DNS 的规则(发往 53 端口):查询由内核的 DNS 回答,不经出站,没有出口一步。
	NoteDNSHijacked TraceNoteCode = "dns_hijacked"
)

// EnumValues 供前端类型生成。
func (TraceNoteCode) EnumValues() []string {
	return []string{
		string(NoteGatewayRepointed), string(NoteLogStreamTimeout), string(NoteKernelModeNoEntry),
		string(NoteKernelStopped), string(NoteVirtualClientLimit), string(NoteDNSQueried),
		string(NoteConnectionNotObserved), string(NotePredictionMismatch), string(NoteEntryNeedsAddress),
		string(NoteFakeIPAddress), string(NoteDNSHijacked),
	}
}

// TraceNoteParam 附加说明的参数键(TraceNote.Params 的键)。
type TraceNoteParam string

const (
	NoteParamDHCPGateway TraceNoteParam = "dhcpGateway" // gateway_repointed:DHCP 给的网关,没给时为空
	NoteParamDHCPDNS     TraceNoteParam = "dhcpDns"     // gateway_repointed:DHCP 给的 DNS,没给时为空
	NoteParamRepointedTo TraceNoteParam = "repointedTo" // gateway_repointed:改指到的本机地址
	NoteParamError       TraceNoteParam = "error"       // log_stream_timeout:内核日志流出错结束时的原因
	NoteParamRule        TraceNoteParam = "rule"        // connection_not_observed:推算命中的规则
	NoteParamExit        TraceNoteParam = "exit"        // connection_not_observed:推算的出口标签
	NoteParamPredicted   TraceNoteParam = "predicted"   // prediction_mismatch:按当前设置推算的出口标签
	NoteParamActual      TraceNoteParam = "actual"      // prediction_mismatch:内核实际选择的出口标签
)

// EnumValues 供前端类型生成。
func (TraceNoteParam) EnumValues() []string {
	return []string{
		string(NoteParamDHCPGateway), string(NoteParamDHCPDNS), string(NoteParamRepointedTo), string(NoteParamError),
		string(NoteParamRule), string(NoteParamExit), string(NoteParamPredicted), string(NoteParamActual),
	}
}

// RouteTrace 一条访问的路径:DNS → 入口 → 规则 → 出口。规则页的推算与真实路由诊断都用它。
type RouteTrace struct {
	Target string      `json:"target"`
	DNS    *DNSStep    `json:"dns,omitempty"`
	Entry  *EntryStep  `json:"entry,omitempty"`
	Rule   *RuleStep   `json:"rule,omitempty"`
	Exit   *ExitStep   `json:"exit,omitempty"`
	Notes  []TraceNote `json:"notes,omitempty"`
}

// RuleLookupSource 规则推算假定的来源终端;IP、MAC 至少给一个,写法与终端策略的识别条件(TerminalMatch)相同。
type RuleLookupSource struct {
	// IP 终端的 IPv4 / IPv6 地址(单个地址,不是网段)。
	IP string `json:"ip,omitempty"`
	// MAC 终端的 MAC 地址,如 "aa:bb:cc:dd:ee:ff"。
	MAC string `json:"mac,omitempty"`
}

// RuleLookupRequest 规则推算请求:域名、IP 或关键字。
type RuleLookupRequest struct {
	Query string `json:"query"`
	// Source 来源终端,可选。给了来源才按终端策略推算(命中的终端策略覆盖目标分流);不给只按目标分流推算。
	Source *RuleLookupSource `json:"source,omitempty"`
}

// DiagnoseMode 真实路由诊断的发起方式。
type DiagnoseMode string

const (
	DiagnoseSelf          DiagnoseMode = "self"           // 面板自测:从路由器本机发起
	DiagnoseVirtualClient DiagnoseMode = "virtual_client" // 模拟局域网终端:临时虚拟终端经 DHCP 入网后发起
	DiagnoseKernel        DiagnoseMode = "kernel"         // 内核诊断:经内核回环入站发起
)

// EnumValues 供前端类型生成。
func (DiagnoseMode) EnumValues() []string {
	return []string{string(DiagnoseSelf), string(DiagnoseVirtualClient), string(DiagnoseKernel)}
}

// DiagnoseMethod 真实路由诊断访问目标用的 HTTP 方法。
type DiagnoseMethod string

const (
	DiagnoseMethodGet  DiagnoseMethod = "GET" // 默认
	DiagnoseMethodHead DiagnoseMethod = "HEAD"
)

// EnumValues 供前端类型生成。
func (DiagnoseMethod) EnumValues() []string {
	return []string{string(DiagnoseMethodGet), string(DiagnoseMethodHead)}
}

// DiagnoseRequest 真实路由诊断请求。
type DiagnoseRequest struct {
	// Target 域名、IP 或完整 URL;只给主机名时按 https:// 访问。
	Target string       `json:"target"`
	Mode   DiagnoseMode `json:"mode"`
	// Method 访问方法,不给时按 GET。
	Method DiagnoseMethod `json:"method,omitempty"`
}

// VirtualClient 模拟终端的入网信息。
type VirtualClient struct {
	Name    string `json:"name"`
	MAC     string `json:"mac"`
	IP      string `json:"ip,omitempty"`
	Gateway string `json:"gateway,omitempty"`
	DNS     string `json:"dns,omitempty"`
	// Repointed 旁路由形态下网关 / DNS 已改指本机。
	Repointed bool `json:"repointed"`
}

// RouteDiagnosis 真实路由诊断结果。
type RouteDiagnosis struct {
	Mode       DiagnoseMode   `json:"mode"`
	Trace      RouteTrace     `json:"trace"`
	Client     *VirtualClient `json:"client,omitempty"`
	StartedAt  time.Time      `json:"startedAt"`
	DurationMs int            `json:"durationMs"`
}

// DirectAnswerClearResult 清空直连应答放行集的结果。
type DirectAnswerClearResult struct {
	// Enabled 直连应答放行是否开启;未开启时什么都不做。
	Enabled bool `json:"enabled"`
	// Flushed 已清空的集合名。
	Flushed []string `json:"flushed,omitempty"`
	// Signaled 已按进程特征通知重读缓存的进程(如 "dnsmasq[1234]")。
	Signaled []string `json:"signaled,omitempty"`
	// Errors 失败步骤的原因;不影响其余步骤。
	Errors []string `json:"errors,omitempty"`
}
