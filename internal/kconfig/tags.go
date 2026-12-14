package kconfig

import (
	"context"
	"slices"
	"strings"

	"wayfinder/internal/model"
)

// 保留标签。节点、节点组、链式代理以显示名为出站标签,显示名不得与这些保留标签相同,
// 也不得以保留前缀开头;校验由给对象命名的功能包(订阅与节点组、链式代理、共享网络)在保存时完成。
const (
	TagDirect = "direct" // 直连出站(StageBase)
	TagReject = "reject" // 拒绝出站(StageBase)

	TagDNSDirect = "dns-direct" // 直连 DNS(StageDNS)
	TagDNSProxy  = "dns-proxy"  // 代理 DNS(StageDNS)
	TagDNSFakeIP = "dns-fakeip" // FakeIP(StageDNS)
	TagDNSNode   = "dns-node"   // 节点服务器专用 DNS(StageDNS)

	TagInboundTun   = "tun-in"   // 透明代理入口(StageInbounds)
	TagInboundDNS   = "dns-in"   // DNS 入站,供 dnsmasq 转发(StageInbounds)
	TagInboundLocal = "local-in" // 回环混合入站,面板经内核发起诊断与拉取(StageInbounds)

	// PrefixDNSAlt 同类 DNS 的备用上游:如 "dns-direct__alt1"。
	PrefixDNSAlt = "__alt"
	// PrefixShared 共享网络入站标签前缀(StageInbounds),如 "share-家里"。
	PrefixShared = "share-"
	// PrefixLocalRuleSet 面板生成的本地规则集标签前缀(StageRoute)。
	PrefixLocalRuleSet = "local-"
)

// reservedTags 小写形式;"global" 是内核管理接口合成的全局组名。
var reservedTags = []string{
	TagDirect, TagReject, TagDNSDirect, TagDNSProxy, TagDNSFakeIP, TagDNSNode,
	TagInboundTun, TagInboundDNS, TagInboundLocal, "global",
}

var reservedPrefixes = []string{"dns-", PrefixShared, PrefixLocalRuleSet}

// IsReservedName 报告一个显示名是否与保留标签或保留前缀冲突(大小写不敏感)。
func IsReservedName(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	if slices.Contains(reservedTags, lower) {
		return true
	}
	for _, p := range reservedPrefixes {
		if strings.HasPrefix(lower, p) {
			return true
		}
	}
	return false
}

// TagOf 把引用换算成内核标签:直连 / 拒绝为保留标签,组与链取设置里的显示名,节点经 NodeSource 取显示名。
// 引用的对象不存在时返回 bad_request,便于保存时提示「引用的对象已删除」。
func TagOf(ctx context.Context, in *Input, ref model.MemberRef) (string, error) {
	switch ref.Kind {
	case model.RefDirect:
		return TagDirect, nil
	case model.RefReject:
		return TagReject, nil
	case model.RefGroup:
		for _, g := range in.Settings.Groups {
			if g.ID == ref.ID {
				return g.Name, nil
			}
		}
	case model.RefChain:
		for _, c := range in.Settings.Chains {
			if c.ID == ref.ID {
				return c.Name, nil
			}
		}
	case model.RefNode:
		nodes, err := in.Nodes(ctx)
		if err != nil {
			return "", err
		}
		for _, n := range nodes {
			if n.Node.ID == ref.ID {
				return n.Node.Name, nil
			}
		}
	}
	return "", model.Errorf(model.CodeBadRequest, "引用的%s不存在：%s", refKindName(ref.Kind), ref.ID)
}

func refKindName(k model.RefKind) string {
	switch k {
	case model.RefNode:
		return "节点"
	case model.RefGroup:
		return "节点组"
	case model.RefChain:
		return "链式代理"
	default:
		return "对象"
	}
}
