package format

import (
	"context"
	"slices"

	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing/service"
)

// 上游 option.Outbound / option.Endpoint 按类型读入 JSON 时(UnmarshalJSONContext)要从 context 里取选项登记表。
// 面板不链接内核的协议实现,这里只登记节点协议与面板自己生成的组类型(direct、block、selector、urltest)。

var outboundOptions = map[string]func() any{
	C.TypeDirect:      func() any { return new(option.DirectOutboundOptions) },
	C.TypeBlock:       func() any { return new(option.StubOptions) },
	C.TypeSelector:    func() any { return new(option.SelectorOutboundOptions) },
	C.TypeURLTest:     func() any { return new(option.URLTestOutboundOptions) },
	C.TypeShadowsocks: func() any { return new(option.ShadowsocksOutboundOptions) },
	C.TypeVMess:       func() any { return new(option.VMessOutboundOptions) },
	C.TypeVLESS:       func() any { return new(option.VLESSOutboundOptions) },
	C.TypeTrojan:      func() any { return new(option.TrojanOutboundOptions) },
	C.TypeHysteria:    func() any { return new(option.HysteriaOutboundOptions) },
	C.TypeHysteria2:   func() any { return new(option.Hysteria2OutboundOptions) },
	C.TypeTUIC:        func() any { return new(option.TUICOutboundOptions) },
	C.TypeAnyTLS:      func() any { return new(option.AnyTLSOutboundOptions) },
	C.TypeShadowTLS:   func() any { return new(option.ShadowTLSOutboundOptions) },
	C.TypeSOCKS:       func() any { return new(option.SOCKSOutboundOptions) },
	C.TypeHTTP:        func() any { return new(option.HTTPOutboundOptions) },
	C.TypeSSH:         func() any { return new(option.SSHOutboundOptions) },
}

var endpointOptions = map[string]func() any{
	C.TypeWireGuard: func() any { return new(option.WireGuardEndpointOptions) },
}

type optionsRegistry map[string]func() any

func (r optionsRegistry) OptionTypes() []string {
	out := make([]string, 0, len(r))
	for t := range r {
		out = append(out, t)
	}
	slices.Sort(out)
	return out
}

func (r optionsRegistry) CreateOptions(t string) (any, bool) {
	fn, ok := r[t]
	if !ok {
		return nil, false
	}
	return fn(), true
}

// Context 返回带出站与 endpoint 选项登记表的 context。ctx 里已有登记表时先复制一份再登记,
// 不改动调用方 context 里的登记。
func Context(ctx context.Context) context.Context {
	ctx = service.ExtendContext(ctx)
	ctx = service.ContextWith[option.OutboundOptionsRegistry](ctx, optionsRegistry(outboundOptions))
	ctx = service.ContextWith[option.EndpointOptionsRegistry](ctx, optionsRegistry(endpointOptions))
	return ctx
}

// IsNodeType 报告内核出站 / endpoint 类型是否是节点协议(组类型与 direct、block 不算)。
func IsNodeType(t string) bool {
	switch t {
	case C.TypeDirect, C.TypeBlock, C.TypeSelector, C.TypeURLTest:
		return false
	}
	_, out := outboundOptions[t]
	_, ep := endpointOptions[t]
	return out || ep
}
