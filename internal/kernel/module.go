package kernel

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"time"

	"wayfinder/internal/kconfig"
	"wayfinder/internal/model"
	"wayfinder/internal/ports"
)

// 开机自启时等其他模块登记接口:最多等 bootWait,每隔 bootPoll 试一次能否生成配置。
const (
	bootWait = time.Minute
	bootPoll = time.Second
)

// 配置生成器与热替换规划在 internal/kconfig 实现,经 seams.go 的接口交给进程管理。
var (
	_ configBuilder   = (*kconfig.Generator)(nil)
	_ outboundPlanner = kconfig.PlanOutbounds
)

func init() {
	var km *kernelModule
	ports.RegisterModule(ports.Module{
		Name:  "kernel",
		Order: ports.OrderKernel,
		Start: func(ctx context.Context, env *ports.Env) error {
			started, err := startKernelModule(ctx, env, managerOptions{})
			if err != nil {
				return err
			}
			km = started
			return nil
		},
		Stop: func(ctx context.Context) error {
			if km == nil {
				return nil
			}
			return km.stop(ctx)
		},
	})
}

// kernelModule 模块 "kernel" 的组件。
type kernelModule struct {
	m   *Manager
	gen *kconfig.Generator
	log *slog.Logger
}

// startKernelModule 组装配置生成器、管理接口客户端、进程管理与下发,登记 ports.Clash、ports.KernelController、
// ports.Applier、ports.ConfigGenerator;补齐内核设置里空着的项;开机自启打开时在后台拉起内核。
// o 只供测试换掉启动器、冲突检测等;Paths、Hub、Logger、Planner 由这里填,Builder 为空时用配置生成器。
func startKernelModule(ctx context.Context, env *ports.Env, o managerOptions) (*kernelModule, error) {
	km := &kernelModule{log: env.Logger}
	if km.log == nil {
		km.log = slog.Default()
	}
	paths := absPaths(env.Paths)
	km.gen = kconfig.NewGenerator(paths, func(context.Context) ([]model.KernelCapability, error) {
		if km.m == nil {
			return nil, nil
		}
		return km.m.previewCaps(), nil
	})
	o.Paths, o.Hub, o.Logger, o.Planner = paths, env.Hub, km.log, kconfig.PlanOutbounds
	if o.Builder == nil {
		o.Builder = km.gen
	}
	if o.NewClient == nil {
		o.NewClient = func(endpoint func() (ClashEndpoint, error)) clashAPI { return NewClashClient(endpoint) }
	}
	m, err := newManager(o)
	if err != nil {
		return nil, err
	}
	km.m = m
	ports.Provide[ports.Clash](env.Hub, m.clashClient())
	ports.Provide[ports.KernelController](env.Hub, m)
	ports.Provide[ports.Applier](env.Hub, m.applier)
	ports.Provide[ports.ConfigGenerator](env.Hub, km.gen)
	m.run()

	doc, lerr := m.loadDoc(ctx)
	if lerr != nil {
		km.log.Warn("kernel settings unavailable; kernel autostart skipped", "err", lerr.Message)
		return km, nil
	}
	if _, changed := completeKernelSettings(doc.Kernel); changed {
		if doc, lerr = m.repairKernelSettings(ctx); lerr != nil {
			km.log.Warn("kernel settings not completed; kernel autostart skipped", "err", lerr.Message)
			return km, nil
		}
	}
	if doc.Kernel.Autostart {
		go km.boot(m.bg)
	}
	return km, nil
}

// boot 按开机自启拉起内核。其他模块(节点、分流等)在本模块之后才登记各自的接口,所以先等到配置能生成;
// 最多等 bootWait,之后照常启动,让失败原因记进内核状态。
func (km *kernelModule) boot(ctx context.Context) {
	deadline := time.Now().Add(bootWait)
	for {
		_, err := km.gen.Generate(ctx, ports.GenerateOptions{Redact: true})
		var me *model.Error
		if err == nil || !errors.As(err, &me) || me.Code != model.CodeUnavailable || time.Now().After(deadline) {
			break
		}
		if sleepOrDone(ctx, bootPoll) != nil {
			return
		}
	}
	op, err := km.m.Do(ctx, model.ActionStart)
	switch {
	case err != nil:
		km.log.Warn("kernel autostart refused", "err", reasonOf(err))
	case !op.OK:
		reason := ""
		if op.Error != nil {
			reason = op.Error.Message
		}
		km.log.Warn("kernel autostart failed", "fallback", op.FallbackToDirect, "err", reason)
	default:
		km.log.Info("kernel started at boot")
	}
}

// stop 面板退出:不再自动重启,停内核并确认退出;不改开机自启。
func (km *kernelModule) stop(ctx context.Context) error {
	return km.m.shutdown(ctx)
}

// absPaths 运行目录一律换成绝对路径:内核以 -D 切换工作目录,配置里的相对路径会落到别处。
func absPaths(p ports.Paths) ports.Paths {
	for _, s := range []*string{&p.DataDir, &p.RunDir, &p.KernelBin, &p.KernelDir, &p.RuleSetDir} {
		if *s == "" {
			continue
		}
		if abs, err := filepath.Abs(*s); err == nil {
			*s = abs
		}
	}
	return p
}
