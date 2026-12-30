package model

import "time"

// MemSource 内存数值的口径。
type MemSource string

const (
	MemRSS   MemSource = "rss"   // 内核进程常驻内存(优先采用)
	MemInuse MemSource = "inuse" // Go 运行时在用内存(拿不到 RSS 时)
)

// EnumValues 供前端类型生成。
func (MemSource) EnumValues() []string {
	return []string{string(MemRSS), string(MemInuse)}
}

// MemSample 内核内存样本。展示优先用 RSSBytes,并保留 InuseBytes 的语义。
type MemSample struct {
	RSSBytes     int64     `json:"rssBytes,omitzero"`
	InuseBytes   int64     `json:"inuseBytes"`
	OSLimitBytes int64     `json:"oslimitBytes,omitzero"`
	Source       MemSource `json:"source"`
	At           time.Time `json:"at"`
}

// TrafficSample 流量样本:速率为字节 / 秒,总量为内核本次运行累计。
type TrafficSample struct {
	UpBps          int64     `json:"upBps"`
	DownBps        int64     `json:"downBps"`
	UpTotalBytes   int64     `json:"upTotalBytes"`
	DownTotalBytes int64     `json:"downTotalBytes"`
	At             time.Time `json:"at"`
}

// LogLevel 日志级别(与内核管理接口的级别一致)。
type LogLevel string

const (
	LogDebug   LogLevel = "debug"
	LogInfo    LogLevel = "info"
	LogWarning LogLevel = "warning"
	LogError   LogLevel = "error"
)

// EnumValues 供前端类型生成。
func (LogLevel) EnumValues() []string {
	return []string{string(LogDebug), string(LogInfo), string(LogWarning), string(LogError)}
}

// LogSource 日志来源。
type LogSource string

const (
	LogFromKernel LogSource = "kernel"
	LogFromPanel  LogSource = "panel"
)

// EnumValues 供前端类型生成。
func (LogSource) EnumValues() []string {
	return []string{string(LogFromKernel), string(LogFromPanel)}
}

// LogEntry 一条日志。
type LogEntry struct {
	Time    time.Time `json:"time"`
	Level   LogLevel  `json:"level"`
	Source  LogSource `json:"source"`
	Message string    `json:"message"`
}

// KernelState 内核进程状态。
type KernelState string

const (
	KernelStopped  KernelState = "stopped"
	KernelStarting KernelState = "starting"
	KernelRunning  KernelState = "running"
	KernelStopping KernelState = "stopping"
	KernelFailed   KernelState = "failed"
)

// EnumValues 供前端类型生成。
func (KernelState) EnumValues() []string {
	return []string{string(KernelStopped), string(KernelStarting), string(KernelRunning), string(KernelStopping), string(KernelFailed)}
}

// TProxyMode 透明代理方式。
type TProxyMode string

const (
	TProxyAutoRedirect TProxyMode = "auto_redirect" // 内核 auto_redirect(默认)
	TProxyTun          TProxyMode = "tun"           // 纯 tun(auto_redirect 不可用时的降级方式)
	TProxyOff          TProxyMode = "off"           // 不接管流量,只提供本机入站
)

// EnumValues 供前端类型生成。
func (TProxyMode) EnumValues() []string {
	return []string{string(TProxyAutoRedirect), string(TProxyTun), string(TProxyOff)}
}

// TransparentProxyStatus 透明代理的生效状态。
type TransparentProxyStatus struct {
	// Configured 设置里选的方式;Effective 实际生效的方式(降级后为 tun)。
	Configured TProxyMode `json:"configured"`
	Effective  TProxyMode `json:"effective"`
	Degraded   bool       `json:"degraded"`
	// DegradedReason 降级原因摘要(如 auto_redirect 规则提交失败的内核原文)。
	DegradedReason string `json:"degradedReason,omitempty"`
	// PassMark 放行位(十六进制,如 "0x02000000");只按位或写入、按位与判断。
	PassMark string `json:"passMark,omitempty"`
	// ForceSourceMissing 设置为 auto_redirect 且这颗内核没报 force_source。
	// 内核在跑正常配置时由状态接口填写;没在跑时不报。为 true 时两个强制进入字段不会写入。
	ForceSourceMissing bool `json:"forceSourceMissing,omitempty"`
}

// KernelCapability 内核能力。上游内核不具备的扩展能力由版本或接口探测得出,功能按能力降级。
type KernelCapability string

const (
	CapHotReplaceOutbounds KernelCapability = "hot_replace_outbounds" // PUT /wayfinder/outbounds 运行中替换出站
	CapProbeQueue          KernelCapability = "probe_queue"           // GET /wayfinder/probes 测速排队状态
	CapMemoryRSS           KernelCapability = "memory_rss"            // /memory 带 rss 字段
	CapExpectedStatus      KernelCapability = "expected_status"       // 测速接口与 urltest 支持可接受状态码
	CapHTTPProbe           KernelCapability = "http_probe"            // 测速接受原样的 http:// 地址
	CapDirectAnswer        KernelCapability = "direct_answer"         // 直连应答在回复前写入放行集
	CapPassMark            KernelCapability = "pass_mark"             // 透明代理规则识别放行位
	CapForceSource         KernelCapability = "force_source"          // 直连不进内核时,出口或拒绝策略的来源仍进内核
	CapExactUID            KernelCapability = "exact_uid"             // 本机输出逐个匹配两个专用服务账户
)

// EnumValues 供前端类型生成。
func (KernelCapability) EnumValues() []string {
	return []string{
		string(CapHotReplaceOutbounds), string(CapProbeQueue), string(CapMemoryRSS),
		string(CapExpectedStatus), string(CapHTTPProbe), string(CapDirectAnswer), string(CapPassMark),
		string(CapForceSource), string(CapExactUID),
	}
}

// KernelBuild 内核构建方式(展示用)。
type KernelBuild struct {
	GoVersion string   `json:"goVersion,omitempty"`
	CGO       bool     `json:"cgo"`
	Static    bool     `json:"static"`
	Tags      []string `json:"tags,omitempty"`
}

// KernelAction 内核操作。
type KernelAction string

const (
	ActionStart   KernelAction = "start"
	ActionStop    KernelAction = "stop"
	ActionRestart KernelAction = "restart" // 必须真正重启进程并按当前设置重新生成配置
	ActionDeploy  KernelAction = "deploy"  // 按当前设置重新生成配置并应用
)

// EnumValues 供前端类型生成。
func (KernelAction) EnumValues() []string {
	return []string{string(ActionStart), string(ActionStop), string(ActionRestart), string(ActionDeploy)}
}

// KernelOperation 一次内核操作的结果。失败时 Error 给出原因;部署失败已自动回退直连时 FallbackToDirect 为 true。
type KernelOperation struct {
	Action           KernelAction `json:"action"`
	OK               bool         `json:"ok"`
	StartedAt        time.Time    `json:"startedAt"`
	DurationMs       int          `json:"durationMs"`
	FallbackToDirect bool         `json:"fallbackToDirect"`
	Error            *Error       `json:"error,omitempty"`
}

// KernelStatus 内核运行状态。
type KernelStatus struct {
	State KernelState `json:"state"`
	// Version 内核版本串(去掉程序名前缀),未运行时为最近一次读到的值。
	Version   string     `json:"version,omitempty"`
	PID       int        `json:"pid,omitzero"`
	StartedAt *time.Time `json:"startedAt,omitempty"`
	UptimeSec int64      `json:"uptimeSec,omitzero"`
	// Autostart 开机自启。
	Autostart        bool                   `json:"autostart"`
	Capabilities     []KernelCapability     `json:"capabilities"`
	TransparentProxy TransparentProxyStatus `json:"transparentProxy"`
	Build            *KernelBuild           `json:"build,omitempty"`
	LastOperation    *KernelOperation       `json:"lastOperation,omitempty"`
	// Error 处于 failed 时的原因。
	Error *Error `json:"error,omitempty"`
}

// AutostartRequest 开关开机自启。
type AutostartRequest struct {
	Enabled bool `json:"enabled"`
}

// ConflictService 会与本面板冲突的其他代理工具(如 OpenClash、PassWall)。
type ConflictService struct {
	// Name 服务名(init 脚本名或进程名)。
	Name    string `json:"name"`
	Running bool   `json:"running"`
	// Enabled 是否开机自启。
	Enabled bool `json:"enabled"`
}

// ApplyMode 设置变更下发到内核的方式。
type ApplyMode string

const (
	ApplyNone       ApplyMode = "none"        // 无需下发(内核未运行或配置无变化)
	ApplyHotReplace ApplyMode = "hot_replace" // 运行中替换出站,不重启内核
	ApplyRedeploy   ApplyMode = "redeploy"    // 重新生成配置并重启内核
)

// EnumValues 供前端类型生成。
func (ApplyMode) EnumValues() []string {
	return []string{string(ApplyNone), string(ApplyHotReplace), string(ApplyRedeploy)}
}

// ApplyResult 一次下发的结果。
type ApplyResult struct {
	Mode       ApplyMode `json:"mode"`
	OK         bool      `json:"ok"`
	DurationMs int       `json:"durationMs"`
	// Created / Replaced / Removed 热替换时新增 / 替换 / 删除的出站标签。
	Created  []string `json:"created,omitempty"`
	Replaced []string `json:"replaced,omitempty"`
	Removed  []string `json:"removed,omitempty"`
	Error    *Error   `json:"error,omitempty"`
}

// KernelConfigPreview 当前设置生成的内核配置(已抹去密钥、密码、订阅地址等敏感值)。
type KernelConfigPreview struct {
	GeneratedAt time.Time `json:"generatedAt"`
	// Config 配置 JSON 原文。
	Config RawJSON `json:"config"`
}

// OverviewSnapshot 概览页数据。
type OverviewSnapshot struct {
	Kernel      KernelStatus     `json:"kernel"`
	Traffic     *TrafficSample   `json:"traffic,omitempty"`
	Memory      *MemSample       `json:"memory,omitempty"`
	Connections int              `json:"connections"`
	Probes      ProbeQueueStatus `json:"probes"`
	// PanelUptimeSec 面板进程运行时长。
	PanelUptimeSec int64 `json:"panelUptimeSec"`
	// Errors 某项数据读不到时的原因(键为 traffic / memory / connections / probes),对应字段为空。
	Errors map[string]*Error `json:"errors,omitempty"`
}
