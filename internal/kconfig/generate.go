package kconfig

// 其他包的分段须知(生成器按 Contributors() 的顺序调用各段,编码后整体校验标签唯一与引用可达,见 validate.go):
//
//   - 直连与拒绝出站由 kernel.base 放在出站列表最前面,标签为 TagDirect("direct")与 TagReject("reject");
//     内核管理接口(/proxies 等)里它们的名字也是 direct / reject。组成员、规则与 route.final 引用它们时用这两个常量。
//   - 目标内核是上游 1.14 系。计划在 1.14.0 移除的弃用写法会让 1.14 内核直接退出:DNS 规则的 outbound 匹配条件
//     (改用 domain_resolver)、拨号字段里的 domain_strategy(改用 domain_resolver 的 strategy)、DNS 服务器不止一台时
//     出站要连域名却既没写 domain_resolver 也没有 route.default_domain_resolver(finalize 会补默认值)。
//     已删除的旧写法加载时就报错:没有 type 的旧式 DNS 服务器与 dns.fakeip(1.14 删除);dns 出站、入站上的 sniff /
//     sniff_override_destination / domain_strategy 等旧字段、直连出站的 override_address / override_port(1.13 删除)。
//     计划 1.16 移除的(远程规则集的 download_detour、DNS 的 independent_cache、cache_file 的 store_rdrc 等)
//     目前多数只警告,有的与新写法混用时已报错;都不要新写。
//   - 规则集的文件名(本地的 path、远程的 url)以 .srs(binary)或 .json(source)结尾,否则写明 format:
//     上游按扩展名推定格式,推定不出又没写 format 时报 missing format。
//   - tun 网卡名与规则集标签前缀只用本项目的命名(规则集前缀见 tags.go),不得沿用参考产品配置里的旧名。
//   - kernel.finalize 只补空着的项:route.final(direct)、auto_redirect 所需的 auto_route、纯 tun(开了 auto_route、
//     没开 auto_redirect)时的 route.auto_detect_interface、dns.final(不会是 fakeip)、route.default_domain_resolver、
//     地址是域名而不经代理的 DNS 服务器的 domain_resolver;依据见 stage_finalize.go。

import (
	"context"
	"errors"
	"log/slog"

	"wayfinder/internal/model"
	"wayfinder/internal/ports"
	"wayfinder/internal/settings"
)

func init() {
	Register(stageBase{})
	Register(stageExperimental{})
	Register(stageFinalize{})
}

// CapabilitySource 返回目标内核具备的扩展能力(由进程管理按探测结果提供)。
type CapabilitySource func(ctx context.Context) ([]model.KernelCapability, error)

// Generator 由设置生成内核 config.json:按 Contributors() 的顺序逐段生成,编码后整体校验(validate.go),
// 需要时去敏(redact.go)。同样的设置与能力得到逐字节相同的输出。
type Generator struct {
	paths ports.Paths
	caps  CapabilitySource
}

var _ ports.ConfigGenerator = (*Generator)(nil)

// NewGenerator 返回生成器;caps 为空时按目标内核没有任何扩展能力生成。
func NewGenerator(paths ports.Paths, caps CapabilitySource) *Generator {
	return &Generator{paths: paths, caps: caps}
}

// Generate 经 settings.Store 读当前设置快照,按目标内核能力生成配置。能力取不到时记一条警告,
// 按没有任何扩展能力生成:这样的配置任何内核都能加载。
func (g *Generator) Generate(ctx context.Context, opts ports.GenerateOptions) ([]byte, error) {
	store, err := ports.Use[settings.Store](ctx)
	if err != nil {
		return nil, err
	}
	doc, err := store.Load(ctx)
	if err != nil {
		return nil, internalError(ctx, "读取设置失败", err)
	}
	var caps []model.KernelCapability
	if g.caps != nil {
		if caps, err = g.caps(ctx); err != nil {
			slog.WarnContext(ctx, "kernel capabilities unavailable, generating config without extensions", "err", err)
			caps = nil
		}
	}
	return g.GenerateWith(ctx, doc, caps, opts)
}

// GenerateWith 用给定的设置快照与目标内核能力生成配置。分段出错时保留原错误码,消息里带分段名。
func (g *Generator) GenerateWith(ctx context.Context, doc *settings.Document, caps []model.KernelCapability, opts ports.GenerateOptions) ([]byte, error) {
	return g.build(ctx, doc, caps, Contributors(), opts)
}

// GenerateWithFiles 同 GenerateWith,另给出配置引用的本地文件(FileProducers,与配置用同一份输入算出)。
// 只有内核管理用它并写出这些文件;预览与诊断导出经 Generate / GenerateWith,不产出也不写文件。
func (g *Generator) GenerateWithFiles(ctx context.Context, doc *settings.Document, caps []model.KernelCapability, opts ports.GenerateOptions) ([]byte, []File, error) {
	out, in, err := g.buildInput(ctx, doc, caps, Contributors(), opts)
	if err != nil {
		return nil, nil, err
	}
	var files []File
	for _, p := range FileProducers() {
		fs, err := p.Files(ctx, in)
		if err != nil {
			return nil, nil, stageError(ctx, p.Name(), err)
		}
		files = append(files, fs...)
	}
	return out, files, nil
}

// build 按给定的分段生成;测试经它加入测试专用分段。
func (g *Generator) build(ctx context.Context, doc *settings.Document, caps []model.KernelCapability, stages []Contributor, opts ports.GenerateOptions) ([]byte, error) {
	out, _, err := g.buildInput(ctx, doc, caps, stages, opts)
	return out, err
}

// buildInput 同 build,另返回这次用的输入(文件产出方接着用它,与配置是同一份节点快照)。
func (g *Generator) buildInput(ctx context.Context, doc *settings.Document, caps []model.KernelCapability, stages []Contributor, opts ports.GenerateOptions) ([]byte, *Input, error) {
	if doc == nil {
		return nil, nil, model.NewError(model.CodeInternal, "设置快照为空")
	}
	in := NewInput(doc, caps, g.paths)
	cfg := New()
	for _, c := range stages {
		if err := c.Contribute(ctx, in, cfg); err != nil {
			return nil, nil, stageError(ctx, c.Name(), err)
		}
	}
	var hosts []string
	if opts.Redact {
		hosts = redactHosts(ctx, in)
	}
	out, err := finish(ctx, cfg, opts.Redact, hosts)
	return out, in, err
}

// finish 编码、整体校验,需要时去敏(hosts 见 redactConfig)。
func finish(ctx context.Context, cfg *Config, redact bool, hosts []string) ([]byte, error) {
	out, err := Marshal(ctx, cfg)
	if err != nil {
		return nil, internalError(ctx, "编码内核配置失败", err)
	}
	doc, err := decodeJSON(out)
	if err != nil {
		return nil, internalError(ctx, "编码内核配置失败", err)
	}
	if err := validateConfig(doc); err != nil {
		return nil, err
	}
	if !redact {
		return out, nil
	}
	redactConfig(doc, hosts)
	if out, err = encodeJSON(doc); err != nil {
		return nil, internalError(ctx, "编码内核配置失败", err)
	}
	return out, nil
}

// stageError 分段出错:*model.Error 保留错误码与 detail,消息前加分段名;其余错误记日志后报 internal。
func stageError(ctx context.Context, stage string, err error) error {
	var me *model.Error
	if errors.As(err, &me) {
		return &model.Error{Code: me.Code, Message: "配置分段 " + stage + " 出错：" + me.Message, Detail: me.Detail}
	}
	slog.ErrorContext(ctx, "kernel config stage failed", "stage", stage, "err", err)
	return model.Errorf(model.CodeInternal, "配置分段 %s 出错（内部错误）", stage)
}

// internalError *model.Error 原样返回;其余错误记日志后报 internal,原文不带给调用方。
func internalError(ctx context.Context, msg string, err error) error {
	var me *model.Error
	if errors.As(err, &me) {
		return me
	}
	slog.ErrorContext(ctx, "kernel config generation failed", "step", msg, "err", err)
	return model.NewError(model.CodeInternal, msg)
}
