package diagnose

import (
	"context"
	"net/netip"
	"slices"
	"strings"

	"wayfinder/internal/kconfig"
	"wayfinder/internal/model"
	"wayfinder/internal/ports"
	"wayfinder/internal/routing"
	"wayfinder/internal/settings"
)

// 本包新增的说明码(文案由前端映射)。
const (
	// NoteKernelFallback 内核正跑着直连兜底配置(正常配置没能起来):透明代理没有生效,局域网流量不进内核,
	// 推算按当前设置给出,要等正常配置起来才会这样走;参数 reason 为改用兜底的原因。
	NoteKernelFallback = "kernel_fallback"
	// NoteDNSQueried 规则页推算为了给出入口判定,经内核做了一次真实的直连 DNS 查询,DNS 一步的应答来自这次查询。
	NoteDNSQueried = "dns_queried"
	// NoteConnectionNotObserved 访问期间内核连接表里没有找到这次访问,但推算它应进内核(可能被拒绝,或内核没有登记);
	// 参数 rule / exit 为推算的规则与出口。
	NoteConnectionNotObserved = "connection_not_observed"
	// NotePredictionMismatch 内核实际选择的出口与按当前设置推算的不一致(设置可能尚未下发到内核);
	// 参数 predicted / actual 为两边的出口标签。
	NotePredictionMismatch = "prediction_mismatch"
	// NoteEntryNeedsAddress 规则页推算拿不到目标地址(关键字、代理 DNS 在远端查询、DNS 拒绝、直连 DNS 查询失败或
	// 内核不在跑),而透明代理入口要按地址判定:入口一步留空,规则与出口按进内核给出。
	NoteEntryNeedsAddress = "entry_needs_address"
	// NoteFakeIPAddress 规则页推算的目标是 FakeIP 地址:内核会把它换回当初查询的域名再按域名分流(没有记录时断开),
	// 推算不知道它对应哪个域名,只给入口一步。
	NoteFakeIPAddress = "fakeip_address"
	// NoteDNSHijacked 规则页推算命中劫持 DNS 的规则(发往 53 端口):查询由内核的 DNS 回答,不经出站,没有出口一步。
	NoteDNSHijacked = "dns_hijacked"
)

// maxChainDepth 展开出站链时最多走多少层(组套组)。
const maxChainDepth = 16

// fakeIPRanges 生效的 FakeIP 地址段,与 dns 包的生成一致:设置开启且透明代理不为 off 时才生效(没有透明代理时
// 假地址没人接),IPv6 段只在透明代理开了 IPv6 时生效。
func fakeIPRanges(doc *settings.Document) []netip.Prefix {
	f := doc.DNS.FakeIP
	if !f.Enabled || doc.TProxy.Mode == model.TProxyOff {
		return nil
	}
	ranges := []string{f.Inet4Range}
	if doc.TProxy.IPv6 {
		ranges = append(ranges, f.Inet6Range)
	}
	var out []netip.Prefix
	for _, r := range ranges {
		if p, err := netip.ParsePrefix(strings.TrimSpace(r)); err == nil {
			out = append(out, p.Masked())
		}
	}
	return out
}

func inRanges(a netip.Addr, ranges []netip.Prefix) bool {
	for _, p := range ranges {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

// directExit 入口旁路的出口:不进内核,直接出去。
func directExit() model.ExitStep {
	return model.ExitStep{
		Exit:     model.ExitRef{Kind: model.RefDirect},
		ExitName: kconfig.TagDirect,
		Chain:    []string{kconfig.TagDirect},
	}
}

func ruleStep(d routing.Decision) *model.RuleStep {
	return &model.RuleStep{Source: d.Source, EntryID: d.EntryID, EntryName: d.EntryName, Rule: d.Rule}
}

// hijacksDNS 推算结论是劫持 DNS:这类动作规则不经出站,既没有出口标签,也不是拒绝。
func hijacksDNS(d routing.Decision) bool { return d.ExitTag == "" && !d.Reject }

// decisionTag 推算结论的出口标签;被拒绝时为拒绝出站。
func decisionTag(d routing.Decision) string {
	if d.Reject {
		return kconfig.TagReject
	}
	return d.ExitTag
}

func decisionExit(d routing.Decision) model.ExitStep {
	if d.Reject {
		return model.ExitStep{Exit: model.ExitRef{Kind: model.RefReject}, ExitName: kconfig.TagReject}
	}
	return model.ExitStep{Exit: d.Exit, ExitName: d.ExitTag}
}

// chainOf 从出口标签起按内核当前的选择(Clash.Proxies 的 Now)逐级展开到最终节点;内核不在跑时只给出口本身。
func chainOf(ctx context.Context, snap *snapshot, tag string, ns *notes) ([]string, error) {
	if tag == "" {
		return nil, nil
	}
	if !snap.up {
		return []string{tag}, nil
	}
	proxies, err := snap.clash.Proxies(ctx)
	if err != nil {
		if kernelDown(err) {
			ns.add(model.NoteKernelStopped, nil)
			return []string{tag}, nil
		}
		return nil, err
	}
	return expandChain(proxies, tag), nil
}

func expandChain(proxies map[string]ports.ClashProxy, tag string) []string {
	chain := []string{tag}
	seen := map[string]bool{tag: true}
	for len(chain) < maxChainDepth {
		p, ok := proxies[chain[len(chain)-1]]
		if !ok || p.Now == "" || seen[p.Now] {
			break
		}
		seen[p.Now] = true
		chain = append(chain, p.Now)
	}
	return chain
}

// refForTag 把内核出站标签换回出口引用:直连 / 拒绝为保留标签,组与链按设置里的显示名,
// 其余标签按 kconfig 的标签约定都是节点的显示名(取不到节点列表时只给种类,不给 id)。
func refForTag(ctx context.Context, in *kconfig.Input, tag string) model.ExitRef {
	switch tag {
	case kconfig.TagDirect:
		return model.ExitRef{Kind: model.RefDirect}
	case kconfig.TagReject:
		return model.ExitRef{Kind: model.RefReject}
	}
	for _, g := range in.Settings.Groups {
		if g.Name == tag {
			return model.ExitRef{Kind: model.RefGroup, ID: g.ID}
		}
	}
	for _, c := range in.Settings.Chains {
		if c.Name == tag {
			return model.ExitRef{Kind: model.RefChain, ID: c.ID}
		}
	}
	ref := model.ExitRef{Kind: model.RefNode}
	if nodes, err := in.Nodes(ctx); err == nil {
		for _, n := range nodes {
			if n.Node.Name == tag {
				ref.ID = n.Node.ID
				break
			}
		}
	}
	return ref
}

// kernelPath 按内核连接表里的这条连接给出规则与出口:规则文字与出站链取内核原样;
// 出口与推算一致时沿用推算的条目归属,不一致时加 NotePredictionMismatch。
func kernelPath(ctx context.Context, in *kconfig.Input, c ports.ClashConnection, pred routing.Decision, ns *notes) (model.RuleStep, model.ExitStep) {
	chain := slices.Clone(c.Chains)
	slices.Reverse(chain)
	predicted := decisionTag(pred)
	if len(chain) == 0 {
		chain = []string{predicted}
	}
	actual := chain[0]
	agree := actual == predicted
	if !agree {
		ns.add(NotePredictionMismatch, map[string]string{"predicted": predicted, "actual": actual})
	}
	rule := model.RuleStep{Rule: c.Rule}
	switch {
	case c.Rule == "" || c.Rule == "final":
		rule.Source = model.RuleFromFallback
	case agree && pred.Source != model.RuleFromFallback:
		rule.Source, rule.EntryID, rule.EntryName = pred.Source, pred.EntryID, pred.EntryName
	default:
		rule.Source = model.RuleFromTarget
	}
	exit := model.ExitStep{ExitName: actual, Chain: chain}
	if agree {
		exit.Exit = decisionExit(pred).Exit
	} else {
		exit.Exit = refForTag(ctx, in, actual)
	}
	return rule, exit
}
