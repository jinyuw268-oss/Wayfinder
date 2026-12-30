package ports

import (
	"context"
	"encoding/json"
	"net/url"
	"time"

	"wayfinder/internal/model"
)

// KernelController 内核进程与部署(internal/kernel 实现)。
// 返回的错误一律是 *model.Error;冲突服务在运行时 Do(start/restart/deploy) 返回 conflicting_service。
type KernelController interface {
	Status(ctx context.Context) (model.KernelStatus, error)
	// Do 执行启动 / 停止 / 重启 / 部署。重启必须真正重启进程并按当前设置重新生成配置;
	// 部署失败自动回退直连,结果里 FallbackToDirect 为 true;停止同时关闭开机自启。
	Do(ctx context.Context, action model.KernelAction) (model.KernelOperation, error)
	SetAutostart(ctx context.Context, enabled bool) (model.KernelStatus, error)
	Conflicts(ctx context.Context) ([]model.ConflictService, error)
}

// ApplyScope 下发范围。
type ApplyScope string

const (
	// ApplyOutbounds 只有出站相关输入变了(订阅节点、节点组、链式代理、故障转移):优先热替换,内核不支持时重新部署。
	ApplyOutbounds ApplyScope = "outbounds"
	// ApplyFull 其余变化(分流、DNS、透明代理、共享网络、内核设置):重新生成配置并部署。
	ApplyFull ApplyScope = "full"
)

// ApplyRequest 下发请求。
type ApplyRequest struct {
	Scope ApplyScope
	// Reason 触发原因(写日志用),如 "subscription refresh"。
	Reason string
}

// Applier 把当前设置下发到运行中的内核(internal/kernel 实现)。实现应合并短时间内的多次请求;
// 内核未运行时返回 Mode 为 none 的结果。
type Applier interface {
	Apply(ctx context.Context, req ApplyRequest) (model.ApplyResult, error)
}

// GenerateOptions 生成内核配置的选项。
type GenerateOptions struct {
	// Redact 抹去密钥、密码、订阅地址等敏感值(诊断导出与预览用)。
	Redact bool
}

// ConfigGenerator 由当前设置生成内核 config.json(internal/kernel 实现,汇总各功能包登记的 kconfig.Contributor)。
type ConfigGenerator interface {
	Generate(ctx context.Context, opts GenerateOptions) ([]byte, error)
}

// ClashProxy 内核管理接口 /proxies 里的一项。
type ClashProxy struct {
	Name    string       `json:"name"`
	Type    string       `json:"type"`
	Now     string       `json:"now,omitempty"`
	All     []string     `json:"all,omitempty"`
	UDP     bool         `json:"udp"`
	History []ClashDelay `json:"history"`
}

// ClashDelay 一次测速记录;Delay 为 0 表示失败。
type ClashDelay struct {
	Time  time.Time `json:"time"`
	Delay int       `json:"delay"`
}

// DelayParams 测速参数。
type DelayParams struct {
	URL       string
	TimeoutMs int
	// AcceptStatus 可接受状态码(需要 expected_status 能力,否则忽略并在结果里不判状态码)。
	AcceptStatus string
	// Priority 面板的排队优先级;内核有 probe_queue 能力时随测速请求带上,内核按同一档排队。
	// 为空时不带,由内核按它的缺省档排;内核没有该能力时忽略。
	Priority model.ProbePriority
	// ProveFreshProductRoute asks the trusted local kernel to distinguish
	// a concrete measurement from a joined/cached job. No new probe is requested.
	ProveFreshProductRoute bool
}

// DelayResult 一个对象的测速结果。
type DelayResult struct {
	OK         bool
	DelayMs    int
	StatusCode int
	// Error 内核原文(截短),OK 为 false 时有值。
	Error             string
	ProductRouteFresh bool
}

// ClashConnectionMeta 连接元数据(内核原样字段)。
type ClashConnectionMeta struct {
	Network         string `json:"network"`
	Type            string `json:"type"`
	SourceIP        string `json:"sourceIP"`
	DestinationIP   string `json:"destinationIP"`
	SourcePort      string `json:"sourcePort"`
	DestinationPort string `json:"destinationPort"`
	Host            string `json:"host"`
	DNSMode         string `json:"dnsMode"`
}

// ClashConnection 一条连接(内核原样字段)。
type ClashConnection struct {
	ID          string              `json:"id"`
	Metadata    ClashConnectionMeta `json:"metadata"`
	Upload      int64               `json:"upload"`
	Download    int64               `json:"download"`
	Start       time.Time           `json:"start"`
	Chains      []string            `json:"chains"`
	Rule        string              `json:"rule"`
	RulePayload string              `json:"rulePayload"`
}

// ClashConnections /connections 的快照。
type ClashConnections struct {
	DownloadTotal int64             `json:"downloadTotal"`
	UploadTotal   int64             `json:"uploadTotal"`
	Connections   []ClashConnection `json:"connections"`
}

// StreamKind 内核管理接口的实时流。
type StreamKind string

const (
	StreamTraffic     StreamKind = "traffic"
	StreamMemory      StreamKind = "memory"
	StreamLogs        StreamKind = "logs"
	StreamConnections StreamKind = "connections"
)

// OutboundReplace PUT /wayfinder/outbounds 的请求体:完整定义的出站 / endpoint(按依赖顺序)与要删除的标签。
type OutboundReplace struct {
	Endpoints []json.RawMessage `json:"endpoints,omitempty"`
	Outbounds []json.RawMessage `json:"outbounds,omitempty"`
	Remove    []string          `json:"remove,omitempty"`
}

// OutboundReplaceResult 热替换的结果。
type OutboundReplaceResult struct {
	Created  []string `json:"created"`
	Replaced []string `json:"replaced"`
	Removed  []string `json:"removed"`
	Ms       int      `json:"ms"`
	Message  string   `json:"message,omitempty"`
}

// Clash 内核管理接口(Clash API)客户端(internal/kernel 实现)。
// 不可达返回 kernel_unreachable,非 2xx 返回 kernel_rejected,超时返回 timeout,
// 内核缺少所需能力返回 not_supported;绝不静默失败,也不返回替代数据。
type Clash interface {
	// Version 内核版本串(GET /version 的 version 字段,原样返回):本仓库的内核如 "wayfinder-kernel 1.14.1-wayfinder.4",
	// 上游原样构建的内核如 "sing-box 1.14.1"。
	Version(ctx context.Context) (string, error)
	Capabilities(ctx context.Context) ([]model.KernelCapability, error)
	Proxies(ctx context.Context) (map[string]ClashProxy, error)
	// Select 在 selector 组里选择成员(按显示名 / 标签)。
	Select(ctx context.Context, group, member string) error
	NodeDelay(ctx context.Context, name string, p DelayParams) (DelayResult, error)
	// GroupDelay 测一个组的全部成员,返回成员名 → 结果。
	GroupDelay(ctx context.Context, group string, p DelayParams) (map[string]DelayResult, error)
	Connections(ctx context.Context) (ClashConnections, error)
	CloseConnection(ctx context.Context, id string) error
	CloseAllConnections(ctx context.Context) error
	// Stream 订阅实时流,每收到一条消息调用 fn;ctx 取消或连接断开时返回。调用方负责重连与退避。
	Stream(ctx context.Context, kind StreamKind, query url.Values, fn func(raw json.RawMessage) error) error
	// ReplaceOutbounds 运行中替换出站(需要 hot_replace_outbounds 能力)。
	ReplaceOutbounds(ctx context.Context, req OutboundReplace) (OutboundReplaceResult, error)
	// ProbeQueue 内核测速排队状态原文(需要 probe_queue 能力)。
	ProbeQueue(ctx context.Context) (json.RawMessage, error)
	FlushFakeIP(ctx context.Context) error
	// DNSQuery 经内核 DNS 路由查询,返回内核原文。
	DNSQuery(ctx context.Context, name, qtype string) (json.RawMessage, error)
}
