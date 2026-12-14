package model

import "time"

// ProbePriority 测速优先级。所有测速共用一份并发额度与最小间隔,critical / interactive 有保留名额。
type ProbePriority string

const (
	ProbeCritical    ProbePriority = "critical"    // 故障转移复查、正在使用的节点复查
	ProbeInteractive ProbePriority = "interactive" // 用户在界面上发起的测速
	ProbeBackground  ProbePriority = "background"  // 定时后台测速
)

// EnumValues 供前端类型生成。
func (ProbePriority) EnumValues() []string {
	return []string{string(ProbeCritical), string(ProbeInteractive), string(ProbeBackground)}
}

// ProbeScope 测速范围。
type ProbeScope string

const (
	ProbeAll   ProbeScope = "all"   // 全部组
	ProbeGroup ProbeScope = "group" // 一个组的全部成员
	ProbeNode  ProbeScope = "node"  // 单个节点
	ProbeChain ProbeScope = "chain" // 单条链式代理(延迟含一次拨号链路)
)

// EnumValues 供前端类型生成。
func (ProbeScope) EnumValues() []string {
	return []string{string(ProbeAll), string(ProbeGroup), string(ProbeNode), string(ProbeChain)}
}

// ProbeRequest 发起测速。URL / AcceptStatus / TimeoutMs 为空时按组参数或全局设置。
// 接口发起的测速一律按 interactive 排队,Priority 只供模块之间调用时指定。
type ProbeRequest struct {
	Scope ProbeScope `json:"scope"`
	// Target 组 / 节点 / 链的 id;Scope 为 all 时为空。
	Target       string        `json:"target,omitempty"`
	URL          string        `json:"url,omitempty"`
	AcceptStatus string        `json:"acceptStatus,omitempty"`
	TimeoutMs    int           `json:"timeoutMs,omitzero"`
	Priority     ProbePriority `json:"priority,omitempty"`
}

// ProbeAccepted 测速已受理(202),结果经 GET /proxies 或事件流查看。
type ProbeAccepted struct {
	// Started 本次受理的对象 id;同参数的测速仍在进行时不重复发起,但照常列出。
	Started []string `json:"started"`
}

// QueueCounts 一个优先级的排队数。
type QueueCounts struct {
	Running int `json:"running"`
	Queued  int `json:"queued"`
}

// ProbeQueueStatus 测速排队状态。
type ProbeQueueStatus struct {
	Running     int         `json:"running"`
	Queued      int         `json:"queued"`
	Critical    QueueCounts `json:"critical"`
	Interactive QueueCounts `json:"interactive"`
	Background  QueueCounts `json:"background"`
	// Kernel 内核自身的测速排队(需要 probe_queue 能力),原样转出。
	Kernel RawJSON `json:"kernel,omitempty"`
}

// ConnectivityRequest 网络检测请求。
type ConnectivityRequest struct {
	// Force 为 true 时不用缓存的结果,重新检测;同一时刻已有检测在进行时仍并入它。
	Force bool `json:"force,omitzero"`
}

// ConnectivityFailure 网络检测一项不可达的原因分类;原文见 ConnectivityCheck.Reason。
type ConnectivityFailure string

const (
	ConnectivityKernelNotRunning ConnectivityFailure = "kernel_not_running" // 内核没在运行
	ConnectivityNotSupported     ConnectivityFailure = "not_supported"      // 当前内核做不了这项检测(如不支持 http:// 测速地址、没有给出默认出口)
	ConnectivityTimeout          ConnectivityFailure = "timeout"            // 超时:内核测速超时,或等测速名额、等内核应答超时
	ConnectivityUnexpectedStatus ConnectivityFailure = "unexpected_status"  // 应答状态码不在可接受范围内
	ConnectivityFailed           ConnectivityFailure = "failed"             // 内核报告测速失败(连不上、握手出错等)
	ConnectivityError            ConnectivityFailure = "error"              // 面板这边出错(读不到内核、内核拒绝请求、测速设置不合法等)
)

// EnumValues 供前端类型生成。
func (ConnectivityFailure) EnumValues() []string {
	return []string{
		string(ConnectivityKernelNotRunning), string(ConnectivityNotSupported), string(ConnectivityTimeout),
		string(ConnectivityUnexpectedStatus), string(ConnectivityFailed), string(ConnectivityError),
	}
}

// ConnectivityCheck 网络检测的一项:经哪个出口访问哪个测速地址,结果如何。
type ConnectivityCheck struct {
	// URL 测速地址;Host 是其中的主机名。
	URL  string `json:"url"`
	Host string `json:"host"`
	// Exit 经过的出口(内核出站标签);代理一项在内核没运行或没读到内核的默认出口时为空。
	Exit string `json:"exit,omitempty"`
	// Chain 出口是组时,从出口起沿各级组当前的选择展开到实际出站,如 ["自动选择", "香港 01"];出口不是组时为空。
	Chain []string `json:"chain,omitempty"`
	// UnselectedGroup 出口展开停在一个还没有当前选择的组上时为这个组的名字,其余情况省略:内核刚启动或刚热替换出站后,
	// 自动择优组首轮测速完成前没有选择,Chain 只展开到这个组。可达与不可达都可能带它;带它的结果是过渡状态,不在 60 秒内复用。
	UnselectedGroup string `json:"unselectedGroup,omitempty"`
	// OK 可达:内核测速成功,且应答状态码在可接受范围内(内核不具备 expected_status 能力时不判状态码)。
	OK bool `json:"ok"`
	// DelayMs 可达时的延迟(毫秒,最小 1)。
	DelayMs int `json:"delayMs,omitzero"`
	// StatusCode 状态码不符时的应答状态码。
	StatusCode int `json:"statusCode,omitzero"`
	// Failure 不可达的原因分类;Reason 是不可达的原因摘要(内核原文或面板的错误信息),只用于展示。可达时两者都省略。
	Failure ConnectivityFailure `json:"failure,omitempty"`
	Reason  string              `json:"reason,omitempty"`
}

// SiteExitKind 常用网站检测时推算出的出口种类。
type SiteExitKind string

const (
	SiteExitGroup  SiteExitKind = "group"
	SiteExitChain  SiteExitKind = "chain"
	SiteExitNode   SiteExitKind = "node"
	SiteExitDirect SiteExitKind = "direct"
	SiteExitReject SiteExitKind = "reject"
)

// EnumValues 供前端类型生成。
func (SiteExitKind) EnumValues() []string {
	return []string{
		string(SiteExitGroup), string(SiteExitChain), string(SiteExitNode),
		string(SiteExitDirect), string(SiteExitReject),
	}
}

// SiteMark 常用网站检测里展示的标记。Kind 为 direct 或 reject 时是固定标记;
// 组或链省略 Kind,用 Color 与 Number(与保存的线路标记相同)。
type SiteMark struct {
	Kind   string `json:"kind,omitempty"`
	Color  *int   `json:"color,omitempty"`
	Number int    `json:"number,omitzero"`
}

// SiteCheck 一个常用网站的检测结果。
type SiteCheck struct {
	URL      string              `json:"url"`
	Host     string              `json:"host"`
	ExitKind SiteExitKind        `json:"exitKind"`
	ExitName string              `json:"exitName,omitempty"`
	Mark     *SiteMark           `json:"mark,omitempty"`
	OK       bool                `json:"ok"`
	DelayMs  int                 `json:"delayMs,omitzero"`
	Failure  ConnectivityFailure `json:"failure,omitempty"`
	Reason   string              `json:"reason,omitempty"`
	// UnselectedGroup 出口展开停在还没有当前选择的组上时,为这个组的名字。
	UnselectedGroup string `json:"unselectedGroup,omitempty"`
	// Blocked 出口是拒绝。拒绝不是测速失败,不填 Failure。
	Blocked bool `json:"blocked,omitzero"`
}

// SitesRequest 常用网站检测。Force 为真时不复用 60 秒内的结果。
type SitesRequest struct {
	Force bool `json:"force,omitzero"`
}

// SitesReport 常用网站检测结果。
type SitesReport struct {
	Sites     []SiteCheck `json:"sites"`
	CheckedAt time.Time   `json:"checkedAt"`
	Cached    bool        `json:"cached,omitzero"`
}

// ConnectivityReport 网络检测结果。
type ConnectivityReport struct {
	// Direct 国内测速地址经内核的直连出站(direct)。
	Direct ConnectivityCheck `json:"direct"`
	// Proxy 全局测速地址经内核的默认出口(内核配置的 route.final,即目标分流的兜底出口)。
	Proxy ConnectivityCheck `json:"proxy"`
	// CheckedAt 这次检测得出结果的时刻;Cached 为 true 表示结果取自缓存(60 秒内的上一次检测)。
	CheckedAt time.Time `json:"checkedAt"`
	Cached    bool      `json:"cached,omitzero"`
}
