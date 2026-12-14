package share

// 共享网络在内核配置里的一段:每个启用的共享网络一个入站,指定了出口的再加一条路由规则。

import (
	"context"
	"fmt"
	"net/netip"

	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing/common/auth"
	"github.com/sagernet/sing/common/json/badoption"

	"wayfinder/internal/kconfig"
	"wayfinder/internal/model"
	"wayfinder/internal/settings"
)

func init() {
	kconfig.Register(contributor{})
}

// contributor 配置分段 "share.inbounds"(kconfig.StageInbounds),不需要内核扩展能力。
type contributor struct{}

func (contributor) Name() string         { return "share.inbounds" }
func (contributor) Stage() kconfig.Stage { return kconfig.StageInbounds }

// Contribute 按保存顺序为每个可用的共享网络追加一个入站;exit 非空时在 route.rules 末尾追加「入站为该标签 →
// 出口」的规则(本阶段早于 routing 写分流规则的 kconfig.StageRoute,所以排在分流规则之前)。只追加,不删改别的分段写下的内容。
func (contributor) Contribute(ctx context.Context, in *kconfig.Input, cfg *kconfig.Config) error {
	for _, s := range usableServers(in.Settings) {
		tag := kconfig.PrefixShared + s.Name
		cfg.Options.Inbounds = append(cfg.Options.Inbounds, inboundOf(tag, s))
		if s.Exit == nil {
			continue // 按分流规则走
		}
		out, err := exitTag(ctx, in, tag, *s.Exit)
		if err != nil {
			return err
		}
		if cfg.Options.Route == nil {
			cfg.Options.Route = &option.RouteOptions{}
		}
		cfg.Options.Route.Rules = append(cfg.Options.Route.Rules, routeRule(tag, out))
	}
	return nil
}

// usableServers 本次要开的共享网络:按保存顺序取启用的,再做一遍字段、名称与端口的校验。备份恢复不校验
// 这一部分的语义,设置里可能有不合法或互相冲突的条目;它们跳过并记 warn 日志(先保存的优先),其余照常生成,
// 不让整份配置生成失败。
func usableServers(doc *settings.Document) []model.SharedServer {
	var out []model.SharedServer
	for _, s := range doc.SharedServers {
		if !s.Enabled {
			continue
		}
		err := checkFields(&s) // s 是副本:只改写它的名称与监听地址,不动设置快照
		if err == nil {
			err = nameConflict(out, s)
		}
		if err == nil {
			err = portConflict(doc.Kernel, out, s)
		}
		if err != nil {
			logger().Warn("shared server left out of the kernel config", "id", s.ID, "name", s.Name, "reason", err)
			continue
		}
		out = append(out, s)
	}
	return out
}

// exitTag 出口的出站标签。引用的节点组 / 链式代理 / 节点已不存在,或链式代理已停用(视同不存在,不依赖 routing
// 是否为停用的链生成出站)时改为拒绝(kconfig.TagReject)并记 warn 日志,不让流量落到意外的出口;
// 出口是节点而节点数据取不到时返回该错误,不自行编造。
func exitTag(ctx context.Context, in *kconfig.Input, inbound string, ref model.ExitRef) (string, error) {
	if ref.Kind == model.RefNode {
		if _, err := in.Nodes(ctx); err != nil {
			return "", fmt.Errorf("share: nodes for the exit of %s: %w", inbound, err)
		}
	}
	if ref.Kind == model.RefChain {
		if c, ok := findChain(in.Settings, ref.ID); ok && !c.Enabled {
			return rejectExit(inbound, ref, "disabled"), nil
		}
	}
	tag, err := kconfig.TagOf(ctx, in, ref)
	if err != nil {
		return rejectExit(inbound, ref, "missing"), nil
	}
	return tag, nil
}

// rejectExit 出口不能用时改指拒绝出站,并记 warn 日志;reason 为 missing(已不存在)或 disabled(已停用)。
func rejectExit(inbound string, ref model.ExitRef, reason string) string {
	logger().Warn("shared server exit missing or disabled; its traffic is rejected",
		"inbound", inbound, "kind", ref.Kind, "id", ref.ID, "reason", reason)
	return kconfig.TagReject
}

// inboundOf 用上游 option 类型构造一个共享网络的入站;s 已经 checkFields 校验并规整。
func inboundOf(tag string, s model.SharedServer) option.Inbound {
	addr, _ := listenAddr(s.Listen)
	listen := option.ListenOptions{Listen: addrOption(addr), ListenPort: uint16(s.Port)}
	switch s.Type {
	case model.SharedShadowsocks:
		return option.Inbound{Type: C.TypeShadowsocks, Tag: tag, Options: &option.ShadowsocksInboundOptions{
			ListenOptions: listen,
			Method:        s.Method,
			Password:      s.Users[0].Password,
		}}
	case model.SharedSOCKS:
		return option.Inbound{Type: C.TypeSOCKS, Tag: tag, Options: &option.SocksInboundOptions{
			ListenOptions: listen,
			Users:         authUsers(s.Users),
		}}
	}
	// http 与 mixed 用上游同一种选项(checkFields 已限定类型)。
	typ := C.TypeHTTP
	if s.Type == model.SharedMixed {
		typ = C.TypeMixed
	}
	return option.Inbound{Type: typ, Tag: tag, Options: &option.HTTPMixedInboundOptions{
		ListenOptions: listen,
		Users:         authUsers(s.Users),
	}}
}

func addrOption(a netip.Addr) *badoption.Addr {
	b := badoption.Addr(a)
	return &b
}

// authUsers socks / http / mixed 的用户;没有用户时为 nil(不鉴权)。
func authUsers(users []model.ServerUser) []auth.User {
	if len(users) == 0 {
		return nil
	}
	out := make([]auth.User, len(users))
	for i, u := range users {
		out[i] = auth.User{Username: u.Name, Password: u.Password}
	}
	return out
}

// routeRule 入站为 inbound 的流量全部走出站 outbound。
func routeRule(inbound, outbound string) option.Rule {
	return option.Rule{
		Type: C.RuleTypeDefault,
		DefaultOptions: option.DefaultRule{
			RawDefaultRule: option.RawDefaultRule{Inbound: badoption.Listable[string]{inbound}},
			RuleAction: option.RuleAction{
				Action:       C.RuleActionTypeRoute,
				RouteOptions: option.RouteActionOptions{Outbound: outbound},
			},
		},
	}
}
