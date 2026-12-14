package ports

import (
	"context"
	"encoding/json"

	"wayfinder/internal/model"
)

// NodeDefinition 一个节点的完整定义(含凭据,只在模块之间传递,不得原样返回给接口或写日志)。
type NodeDefinition struct {
	Node model.Node
	// Outbound 内核出站(或 endpoint)定义 JSON,标签为 Node.Name。
	Outbound json.RawMessage
	// Endpoint 为 true 时属于内核的 endpoints(如 WireGuard)。
	Endpoint bool
	// Server / Port 节点服务器地址(域名或 IP),供「订阅和节点站点直连」与节点专用 DNS 使用。
	Server string
	Port   int
	// ShareURI 标准分享链接(ss://、vless:// 等);无法表示时为空。
	ShareURI string
}

// NodeSource 当前可用节点(internal/subscription 实现)。
type NodeSource interface {
	// Nodes 全部启用订阅里的有效节点,按订阅顺序与节点顺序。
	Nodes(ctx context.Context) ([]NodeDefinition, error)
}

// Prober 测速调度(internal/probe 实现)。所有测速共用一份并发额度、最小间隔与优先级。
type Prober interface {
	// Submit 异步受理测速,立即返回;结果经 Latest 与事件流获得。
	Submit(ctx context.Context, req model.ProbeRequest) (model.ProbeAccepted, error)
	// Probe 同步测一个节点或链(Scope 为 node / chain),按 req.Priority 排队。
	Probe(ctx context.Context, req model.ProbeRequest) (model.NodeProbe, error)
	// Latest 按节点 / 链的显示名取最近结果;正在测的返回 testing,没测过的返回 untested。
	Latest(names []string) map[string]model.NodeProbe
	Queue(ctx context.Context) (model.ProbeQueueStatus, error)
}

// ConnectivityChecker 网络检测(internal/probe 实现):直连一项用国内测速地址经内核的直连出站,代理一项用全局测速地址
// 经内核的默认出口;两项都走测速调度的 interactive 档。同参数的检测正在进行时并入它,结果复用约 60 秒。
type ConnectivityChecker interface {
	// Check 内核没在运行时不报错,两项如实标 kernel_not_running;req.Force 只跳过缓存。
	Check(ctx context.Context, req model.ConnectivityRequest) (model.ConnectivityReport, error)
}

// LogHistory 最近日志(实时态模块 internal/runtime 实现,诊断导出使用)。
type LogHistory interface {
	// RecentLogs 按时间从旧到新返回级别不低于 least 的最后 limit 条最近日志(内核与面板两种来源);
	// limit ≤ 0 时取缓冲里满足级别的全部。正文是原文,对外输出前由调用方去敏。
	RecentLogs(least model.LogLevel, limit int) []model.LogEntry
}

// Bus 事件总线(本包 NewBus 实现,main 登记)。Publish 不阻塞:订阅者缓冲满时丢弃该订阅者的这条事件。
type Bus interface {
	Publish(e model.Event)
	// Subscribe 返回事件通道与取消函数;取消后通道关闭。
	Subscribe(buffer int) (<-chan model.Event, func())
}
