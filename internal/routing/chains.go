package routing

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"slices"

	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/option"
	singjson "github.com/sagernet/sing/common/json"
	"github.com/sagernet/sing/service"

	"wayfinder/internal/kconfig"
	"wayfinder/internal/model"
	"wayfinder/internal/ports"
	"wayfinder/internal/settings"
)

// chainsContributor kconfig.StageChains:每条链生成出站。第一跳直接引用它现有的标签;之后每一跳复制该节点的出站定义,
// 把 detour 指向上一跳:最后一跳以链名为标签,中间跳点用本链专用的标签「<链名> · <跳序号>」。
// 停用的链、跳点失效(节点已删、不是节点、是 endpoint、成环)的链生成同名的 block 出站:引用它的流量被断开,
// 不会错走别的出口,整份配置也照样能加载。
type chainsContributor struct{}

func (chainsContributor) Name() string         { return "routing.chains" }
func (chainsContributor) Stage() kconfig.Stage { return kconfig.StageChains }

func (chainsContributor) Contribute(ctx context.Context, in *kconfig.Input, cfg *kconfig.Config) error {
	doc := in.Settings
	if len(doc.Chains) == 0 {
		return nil
	}
	// 停用的链也以链名生成出站,所以总要拿节点名核对重名;节点来源不可用时如实报错(整份配置本来也离不开节点)。
	nodes, err := in.Nodes(ctx)
	if err != nil {
		return err
	}
	taken := map[string]bool{}
	byID := map[string]*ports.NodeDefinition{}
	for i := range nodes {
		byID[nodes[i].Node.ID] = &nodes[i]
		taken[nodes[i].Node.Name] = true
	}
	for _, g := range doc.Groups {
		taken[g.Name] = true
	}
	for _, c := range doc.Chains {
		// 链名就是出站标签,重名会让内核拒绝整份配置;保存时已校验,这里只会因节点改名撞上。
		if taken[c.Name] || kconfig.IsReservedName(c.Name) {
			return model.Errorf(model.CodeConflict, "链式代理「%s」与节点、节点组、其他链或保留名重名，无法生成配置", c.Name)
		}
		taken[c.Name] = true
	}
	octx := withNodeRegistry(ctx)
	for _, c := range doc.Chains {
		obs, reason, err := chainOutbounds(ctx, octx, in, c, byID, taken)
		if err != nil {
			return err
		}
		if reason != "" {
			if c.Enabled {
				slog.Default().Warn("routing: chain cannot be built, its traffic is blocked", "chain", c.Name, "reason", reason)
			}
			obs = []option.Outbound{{Type: C.TypeBlock, Tag: c.Name, Options: &option.StubOptions{}}}
		}
		cfg.Options.Outbounds = append(cfg.Options.Outbounds, obs...)
	}
	return nil
}

// chainOutbounds 一条链的出站(按拨号顺序);reason 非空表示这条链只能按拒绝处理。
func chainOutbounds(ctx, octx context.Context, in *kconfig.Input, c model.Chain, byID map[string]*ports.NodeDefinition,
	taken map[string]bool) (obs []option.Outbound, reason string, err error) {
	switch {
	case !c.Enabled:
		return nil, "disabled", nil
	case len(c.Hops) < 2:
		return nil, "fewer than 2 hops", nil
	case chainInCycle(in.Settings, c.ID):
		return nil, "dependency cycle", nil
	}
	prev, err := kconfig.TagOf(ctx, in, c.Hops[0])
	var me *model.Error
	if errors.As(err, &me) && me.Code == model.CodeBadRequest {
		return nil, "first hop no longer exists", nil
	}
	if err != nil {
		return nil, "", err
	}
	for i := 1; i < len(c.Hops); i++ {
		h := c.Hops[i]
		def := byID[h.ID]
		switch {
		case h.Kind != model.RefNode:
			return nil, fmt.Sprintf("hop %d is not a node", i+1), nil
		case def == nil:
			return nil, fmt.Sprintf("node of hop %d no longer exists", i+1), nil
		case def.Endpoint:
			return nil, fmt.Sprintf("hop %d is an endpoint and cannot dial through another hop", i+1), nil
		}
		tag := c.Name
		if i < len(c.Hops)-1 {
			tag = hopTag(c.Name, i+1, taken)
		}
		ob, err := hopOutbound(octx, def, tag, prev)
		if err != nil {
			return nil, fmt.Sprintf("hop %d: %v", i+1, err), nil
		}
		obs = append(obs, ob)
		prev = tag
	}
	return obs, "", nil
}

// hopTag 中间跳点的标签:「<链名> · <跳序号>」,已被占用时加「 (2)」「 (3)」…
func hopTag(chain string, n int, taken map[string]bool) string {
	base := fmt.Sprintf("%s · %d", chain, n)
	tag := base
	for k := 2; taken[tag]; k++ {
		tag = fmt.Sprintf("%s (%d)", base, k)
	}
	taken[tag] = true
	return tag
}

// hopOutbound 复制节点的出站定义,换上标签并经 detour 指向上一跳;节点自己的拨号设置(如节点专用 DNS)原样保留。
func hopOutbound(ctx context.Context, def *ports.NodeDefinition, tag, detour string) (option.Outbound, error) {
	var ob option.Outbound
	if err := singjson.UnmarshalContext(ctx, def.Outbound, &ob); err != nil {
		return option.Outbound{}, fmt.Errorf("node outbound definition unreadable: %w", err)
	}
	w, ok := ob.Options.(option.DialerOptionsWrapper)
	if !ok {
		return option.Outbound{}, fmt.Errorf("outbound type %s cannot dial through another hop", ob.Type)
	}
	d := w.TakeDialerOptions()
	if d.Detour != "" {
		// 节点本身经辅助出站拨号(如 ShadowTLS):换掉它的 detour 会让节点连不上。
		return option.Outbound{}, fmt.Errorf("node already dials through %q", d.Detour)
	}
	d.Detour = detour
	w.ReplaceDialerOptions(d)
	normalizeNetworks(reflect.ValueOf(ob.Options))
	ob.Tag = tag
	return ob, nil
}

var networkListType = reflect.TypeFor[option.NetworkList]()

// normalizeNetworks 经 option 类型读回的 network 字段把 ["tcp","udp"] 存成 "tcp\nudp" 并原样写出,内核再读时报
// 未知网络;两种都有时写成空(内核按两者处理),只有一种时保留。
func normalizeNetworks(v reflect.Value) {
	if v.Kind() == reflect.Pointer {
		v = v.Elem()
	}
	if v.Kind() != reflect.Struct {
		return
	}
	for i := 0; i < v.NumField(); i++ {
		f, sf := v.Field(i), v.Type().Field(i)
		switch {
		case sf.Type == networkListType && f.CanSet():
			if len(option.NetworkList(f.String()).Build()) != 1 {
				f.SetString("")
			}
		case sf.Anonymous && sf.Type.Kind() == reflect.Struct:
			normalizeNetworks(f)
		}
	}
}

// nodeOptionTypes 节点出站类型 → 选项结构。WireGuard 是 endpoint,不能挂 detour,不在其中(只能当第一跳)。
var nodeOptionTypes = map[string]func() any{
	C.TypeShadowsocks: func() any { return &option.ShadowsocksOutboundOptions{} },
	C.TypeVMess:       func() any { return &option.VMessOutboundOptions{} },
	C.TypeVLESS:       func() any { return &option.VLESSOutboundOptions{} },
	C.TypeTrojan:      func() any { return &option.TrojanOutboundOptions{} },
	C.TypeHysteria:    func() any { return &option.HysteriaOutboundOptions{} },
	C.TypeHysteria2:   func() any { return &option.Hysteria2OutboundOptions{} },
	C.TypeTUIC:        func() any { return &option.TUICOutboundOptions{} },
	C.TypeAnyTLS:      func() any { return &option.AnyTLSOutboundOptions{} },
	C.TypeShadowTLS:   func() any { return &option.ShadowTLSOutboundOptions{} },
	C.TypeSOCKS:       func() any { return &option.SOCKSOutboundOptions{} },
	C.TypeHTTP:        func() any { return &option.HTTPOutboundOptions{} },
	C.TypeSSH:         func() any { return &option.SSHOutboundOptions{} },
}

// nodeRegistry 只含节点类型的出站选项登记表:把节点出站 JSON 读回 option.Outbound 时内核要求 context 里有它。
type nodeRegistry struct{}

func (nodeRegistry) OptionTypes() []string {
	out := make([]string, 0, len(nodeOptionTypes))
	for t := range nodeOptionTypes {
		out = append(out, t)
	}
	slices.Sort(out)
	return out
}

func (nodeRegistry) CreateOptions(t string) (any, bool) {
	f, ok := nodeOptionTypes[t]
	if !ok {
		return nil, false
	}
	return f(), true
}

// withNodeRegistry 返回带独立服务登记表(只放 nodeRegistry)的 context,不改上层 context 里的登记表。
func withNodeRegistry(ctx context.Context) context.Context {
	ctx = service.ContextWithRegistry(ctx, service.NewRegistry())
	return service.ContextWith[option.OutboundOptionsRegistry](ctx, nodeRegistry{})
}

// chainInCycle 报告链 id 是否处在依赖环里:链依赖它的第一跳(组或链),组依赖它静态成员里的组与链。
func chainInCycle(doc *settings.Document, id string) bool {
	start := model.MemberRef{Kind: model.RefChain, ID: id}
	seen := map[model.MemberRef]bool{}
	stack := refDeps(doc, start)
	for len(stack) > 0 {
		r := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if r == start {
			return true
		}
		if seen[r] {
			continue
		}
		seen[r] = true
		stack = append(stack, refDeps(doc, r)...)
	}
	return false
}

// refDeps 组或链直接依赖的组与链。
func refDeps(doc *settings.Document, r model.MemberRef) []model.MemberRef {
	var out []model.MemberRef
	add := func(refs []model.MemberRef) {
		for _, m := range refs {
			if m.Kind == model.RefGroup || m.Kind == model.RefChain {
				out = append(out, m)
			}
		}
	}
	switch r.Kind {
	case model.RefChain:
		for _, c := range doc.Chains {
			if c.ID == r.ID && len(c.Hops) > 0 {
				add(c.Hops[:1])
			}
		}
	case model.RefGroup:
		for _, g := range doc.Groups {
			if g.ID != r.ID {
				continue
			}
			add(g.Members.Refs)
			for _, l := range g.Lanes {
				add(l.Members.Refs)
			}
		}
	}
	return out
}
