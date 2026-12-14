package outbound

import (
	"context"
	"log/slog"
	"time"

	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/option"
	singjson "github.com/sagernet/sing/common/json"
	"github.com/sagernet/sing/common/json/badoption"

	"wayfinder/internal/kconfig"
	"wayfinder/internal/model"
	"wayfinder/internal/ports"
	"wayfinder/internal/settings"
	"wayfinder/internal/subscription/format"
)

// ContributorName 本包在内核配置里那一段的名字(kconfig.StageOutbounds)。
const ContributorName = "outbound.nodes-groups"

func init() {
	kconfig.Register(contributor{})
}

type contributor struct{}

func (contributor) Name() string { return ContributorName }

func (contributor) Stage() kconfig.Stage { return kconfig.StageOutbounds }

// Contribute 写出节点(出站与 endpoint)与节点组;规则见包文档。
func (contributor) Contribute(ctx context.Context, in *kconfig.Input, cfg *kconfig.Config) error {
	defs, err := in.Nodes(ctx)
	if err != nil {
		return err
	}
	// 标签不得与保留的直连 / 拒绝出站或前面阶段已写出的出站、endpoint 重复。
	w := &writer{in: in, cfg: cfg, seen: map[string]bool{kconfig.TagDirect: true, kconfig.TagReject: true}}
	for _, ob := range cfg.Options.Outbounds {
		w.seen[ob.Tag] = true
	}
	for _, ep := range cfg.Options.Endpoints {
		w.seen[ep.Tag] = true
	}
	nodes, err := w.nodes(ctx, in.Settings, defs)
	if err != nil {
		return err
	}
	c := newCatalog(in.Settings, nodes)
	order, err := c.groupOrder()
	if err != nil {
		return err
	}
	for _, g := range order {
		if err := w.group(c, g); err != nil {
			return err
		}
	}
	return nil
}

type writer struct {
	in   *kconfig.Input
	cfg  *kconfig.Config
	seen map[string]bool
}

// claim 登记一个出站标签;本段内重复时返回 bad_request。
func (w *writer) claim(tag string) error {
	if w.seen[tag] {
		return model.Errorf(model.CodeBadRequest, "内核出站标签重复：「%s」", tag)
	}
	w.seen[tag] = true
	return nil
}

// nodes 写出节点,返回实际写出的节点定义(读不回的跳过)。
func (w *writer) nodes(ctx context.Context, doc *settings.Document, defs []ports.NodeDefinition) ([]ports.NodeDefinition, error) {
	resolver := nodeDNSSubscriptions(doc)
	rctx := format.Context(ctx)
	kept := make([]ports.NodeDefinition, 0, len(defs))
	for _, d := range defs {
		tag := d.Node.Name
		if d.Endpoint {
			var ep option.Endpoint
			if err := singjson.UnmarshalContext(rctx, d.Outbound, &ep); err != nil {
				skipNode(d)
				continue
			}
			if err := w.claim(tag); err != nil {
				return nil, err
			}
			ep.Tag = tag
			if resolver[d.Node.SubscriptionID] {
				useNodeResolver(ep.Options)
			}
			w.cfg.Options.Endpoints = append(w.cfg.Options.Endpoints, ep)
		} else {
			var ob option.Outbound
			if err := singjson.UnmarshalContext(rctx, d.Outbound, &ob); err != nil {
				skipNode(d)
				continue
			}
			if err := w.claim(tag); err != nil {
				return nil, err
			}
			ob.Tag = tag
			if resolver[d.Node.SubscriptionID] {
				useNodeResolver(ob.Options)
			}
			w.cfg.Options.Outbounds = append(w.cfg.Options.Outbounds, ob)
		}
		kept = append(kept, d)
	}
	return kept, nil
}

// skipNode 记下读不回的节点;只写 id 与协议,不写定义原文(含凭据)。
func skipNode(d ports.NodeDefinition) {
	slog.Warn("outbound: node definition unreadable, skipped", "node", d.Node.ID, "type", d.Node.Type)
}

// nodeDNSSubscriptions 需要节点专用 DNS 的订阅:NodeDNS 为真且设置了节点专用 DNS 服务器。
func nodeDNSSubscriptions(doc *settings.Document) map[string]bool {
	if len(doc.DNS.NodeServers) == 0 {
		return nil
	}
	out := map[string]bool{}
	for _, s := range doc.Subscriptions {
		if s.NodeDNS {
			out[s.ID] = true
		}
	}
	return out
}

// useNodeResolver 让节点服务器域名经节点专用 DNS 查询;保留节点自带的其余查询选项。
func useNodeResolver(options any) {
	dw, ok := options.(option.DialerOptionsWrapper)
	if !ok {
		return
	}
	d := dw.TakeDialerOptions()
	r := option.DomainResolveOptions{}
	if d.DomainResolver != nil {
		r = *d.DomainResolver
	}
	r.Server = kconfig.TagDNSNode
	d.DomainResolver = &r
	dw.ReplaceDialerOptions(d)
}

func (w *writer) group(c *catalog, g *model.Group) error {
	probe := effectiveProbe(g, c.doc.Probe)
	switch g.Type {
	case model.GroupURLTest:
		ms, _, err := c.members(g.Name, g.Members)
		if err != nil {
			return err
		}
		return w.urltest(g.Name, tagsOf(ms), probe)
	case model.GroupSelector:
		ms, _, err := c.members(g.Name, g.Members)
		if err != nil {
			return err
		}
		return w.selector(g.Name, tagsOf(ms))
	case model.GroupFailover:
		shells := c.shells[g.ID]
		for i, lane := range g.Lanes {
			ms, _, err := c.members(g.Name, lane.Members)
			if err != nil {
				return err
			}
			if lane.Mode == model.LaneAuto {
				err = w.urltest(shells[i], tagsOf(ms), probe)
			} else {
				err = w.selector(shells[i], tagsOf(ms))
			}
			if err != nil {
				return err
			}
		}
		return w.selector(g.Name, shells)
	default:
		return model.Errorf(model.CodeBadRequest, "节点组「%s」的类型不合法", g.Name)
	}
}

// orDirect 一个成员都没有(没有成员引用,动态模式也没筛出节点,如全新安装还没有订阅)时放直连:
// 网络照常可用,配置也能加载。引用失效的成员不会走到这里,它们已换成断开的成员(见 catalog.resolve)。
func orDirect(tags []string) []string {
	if len(tags) == 0 {
		return []string{kconfig.TagDirect}
	}
	return tags
}

func (w *writer) urltest(tag string, members []string, p model.ProbeParams) error {
	if err := w.claim(tag); err != nil {
		return err
	}
	o := &option.URLTestOutboundOptions{
		Outbounds: orDirect(members),
		URL:       p.URL,
		Tolerance: uint16(min(max(p.ToleranceMs, 0), maxToleranceMs)),
	}
	if p.IntervalSec > 0 {
		iv := time.Duration(min(p.IntervalSec, maxIntervalSec)) * time.Second
		o.Interval = badoption.Duration(iv)
		if iv > C.DefaultURLTestIdleTimeout {
			o.IdleTimeout = badoption.Duration(iv)
		}
	}
	w.cfg.Options.Outbounds = append(w.cfg.Options.Outbounds, option.Outbound{Type: C.TypeURLTest, Tag: tag, Options: o})
	if p.AcceptStatus == "" || !w.in.Has(model.CapExpectedStatus) {
		return nil
	}
	accept, ok := normalizeAcceptStatus(p.AcceptStatus)
	if !ok || accept == "" {
		slog.Warn("outbound: accept status not understood, expected_status omitted", "outbound", tag)
		return nil
	}
	w.cfg.Extend(kconfig.Extension{
		Capability: model.CapExpectedStatus,
		Kind:       kconfig.TargetOutbound,
		Tag:        tag,
		Path:       []string{"expected_status"},
		Value:      accept,
	})
	return nil
}

func (w *writer) selector(tag string, members []string) error {
	if err := w.claim(tag); err != nil {
		return err
	}
	o := &option.SelectorOutboundOptions{Outbounds: orDirect(members)}
	w.cfg.Options.Outbounds = append(w.cfg.Options.Outbounds, option.Outbound{Type: C.TypeSelector, Tag: tag, Options: o})
	return nil
}
