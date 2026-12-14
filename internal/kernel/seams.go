package kernel

import (
	"context"

	"wayfinder/internal/kconfig"
	"wayfinder/internal/model"
	"wayfinder/internal/ports"
	"wayfinder/internal/settings"
)

// 本文件是本包三块实现之间的接缝:内核管理接口客户端(clash*.go)、配置生成(internal/kconfig 的生成器)
// 与进程管理(其余文件)。进程管理只经这里的接口使用另外两块,测试里可以换成假实现。

// ClashEndpoint 运行中内核的管理接口地址与密钥。
type ClashEndpoint struct {
	// Addr host:port,只在回环上,如 "127.0.0.1:9096"。
	Addr string
	// Secret Bearer 鉴权用的密钥。
	Secret string
}

// clashAPI 进程管理使用的管理接口客户端,由 ClashClient 实现。
type clashAPI interface {
	ports.Clash
	// ProbeCapabilities 实时探测内核能力,不读缓存。
	ProbeCapabilities(ctx context.Context) ([]model.KernelCapability, error)
	// SetCapabilities 写入能力集,供 Capabilities 与按能力降级的方法使用;传 nil 清空,下次 Capabilities 重新探测。
	SetCapabilities(caps []model.KernelCapability)
}

// configBuilder 进程管理使用的配置生成器,由 kconfig.Generator 实现。
type configBuilder interface {
	ports.ConfigGenerator
	// GenerateWithFiles 用给定的设置快照与目标内核能力生成配置,另给出配置引用的本地文件(检查与启动前写出)。
	GenerateWithFiles(ctx context.Context, doc *settings.Document, caps []model.KernelCapability, opts ports.GenerateOptions) ([]byte, []kconfig.File, error)
	// Fallback 生成直连兜底配置:不接管流量,保留 DNS 入站与管理接口,部署失败时使用。
	Fallback(ctx context.Context, doc *settings.Document) ([]byte, error)
}

// outboundPlanner 比较运行中的配置与新配置,由 kconfig.PlanOutbounds 实现:只有出站 / endpoint 变化时给出
// 热替换请求;其余部分有变化时 full 为 true;两份完全相同时 req 为空、full 为 false。
type outboundPlanner func(running, next []byte) (req ports.OutboundReplace, full bool, reason string, err error)
