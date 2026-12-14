package format

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"

	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/option"
	singjson "github.com/sagernet/sing/common/json"

	"wayfinder/internal/model"
)

// readKernel 读内核 JSON 的 outbounds 与 endpoints;非节点类型(direct、block、selector、urltest、dns)跳过。
func readKernel(top map[string]json.RawMessage) (Result, error) {
	ctx := Context(context.Background())
	res := Result{Kind: KindSingBox}
	for _, part := range []struct {
		key      string
		endpoint bool
	}{{"outbounds", false}, {"endpoints", true}} {
		raw, ok := top[part.key]
		if !ok || string(raw) == "null" {
			continue
		}
		var list []json.RawMessage
		if err := json.Unmarshal(raw, &list); err != nil {
			return Result{}, fmt.Errorf("内核配置里的 %s 不是列表", part.key)
		}
		for _, one := range list {
			if item, keep := readKernelItem(ctx, one, part.endpoint); keep {
				res.Items = append(res.Items, item)
			}
		}
	}
	return res, nil
}

func readKernelItem(ctx context.Context, raw json.RawMessage, endpoint bool) (Item, bool) {
	var head struct {
		Type string `json:"type"`
		Tag  string `json:"tag"`
	}
	if err := json.Unmarshal(raw, &head); err != nil {
		return Item{Reason: "出站格式有误"}, true
	}
	item := Item{Name: cleanName(head.Tag), Type: head.Type}
	if !endpoint {
		switch head.Type {
		case C.TypeDirect, C.TypeBlock, C.TypeSelector, C.TypeURLTest, C.TypeDNS:
			return Item{}, false
		case C.TypeWireGuard:
			item.Reason = "WireGuard 应写在 endpoints 里（旧式 wireguard 出站已不支持）"
			return item, true
		case C.TypeShadowTLS:
			// shadowtls 只替别的节点完成 TLS 握手(由那个节点经 detour 引用),自己不能转发流量。
			item.Reason = "ShadowTLS 只能作为其他节点的前置出站（detour），不能单独转发流量"
			return item, true
		}
	}
	if !IsNodeType(head.Type) || endpoint != (head.Type == C.TypeWireGuard) {
		item.Reason = "不支持的类型 " + token(head.Type)
		return item, true
	}
	e, err := decodeKernel(ctx, raw, endpoint)
	if err != nil {
		item.Reason = kernelReason(err)
		return item, true
	}
	if err := sanitizeKernel(e); err != nil {
		item.Reason = reasonText(err)
		return item, true
	}
	e.Name = cleanName(e.Name)
	fillAddress(e)
	if e.Name == "" {
		e.Name = defaultName(e.Type, e.Server, e.Port)
	}
	if err := checkEntry(e); err != nil {
		item.Reason = reasonText(err)
		return item, true
	}
	item.Entry, item.Name = e, e.Name
	return item, true
}

var (
	kernelUnknownFieldRE = regexp.MustCompile(`unknown field "([A-Za-z0-9_\-]{1,40})"`)
	kernelUnexpectedRE   = regexp.MustCompile(`unexpected key: ([A-Za-z0-9_\-]{1,40})`)
	kernelFieldTypeRE    = regexp.MustCompile(`Go struct field ([A-Za-z0-9_.\-]{1,80}) of type`)
)

// kernelReason 上游读入错误的摘要:只给出字段名,不带字段取值(上游的部分错误信息会原样带出取值)。
func kernelReason(err error) string {
	s := err.Error()
	if m := kernelUnknownFieldRE.FindStringSubmatch(s); m != nil {
		return "内核配置有误：不认识的字段 " + m[1]
	}
	if m := kernelUnexpectedRE.FindStringSubmatch(s); m != nil {
		return "内核配置有误：不认识的字段 " + m[1]
	}
	if m := kernelFieldTypeRE.FindStringSubmatch(s); m != nil {
		return "内核配置有误：字段 " + m[1] + " 的类型不对"
	}
	return "内核配置有误：有字段的取值不对"
}

// decodeKernel 按上游类型读入一条出站或 endpoint;Name 取标签原文。
// 上游读取代码在异常输入上的 panic 按格式错误处理。
func decodeKernel(ctx context.Context, raw json.RawMessage, endpoint bool) (e *Entry, err error) {
	defer func() {
		if recover() != nil {
			e, err = nil, errors.New("decode")
		}
	}()
	var (
		typ, tag string
		opts     any
	)
	if endpoint {
		var ep option.Endpoint
		if err := singjson.UnmarshalContext(ctx, raw, &ep); err != nil {
			return nil, err
		}
		typ, tag, opts = ep.Type, ep.Tag, ep.Options
	} else {
		var ob option.Outbound
		if err := singjson.UnmarshalContext(ctx, raw, &ob); err != nil {
			return nil, err
		}
		typ, tag, opts = ob.Type, ob.Tag, ob.Options
	}
	if !IsNodeType(typ) {
		return nil, reason("不是节点类型 " + token(typ))
	}
	return &Entry{Name: tag, Type: model.NodeType(typ), Options: opts, Endpoint: endpoint}, nil
}

// sanitizeKernel 去掉只属于原设备的设置并把取值规范成各读取方共用的形态:
// 拨号选项(绑定网卡、路由标记、DNS 查询设置等)清空,TLS 引擎回到默认,WireGuard 不用系统网卡;
// 依赖其他出站或引用本机文件的节点报告为不能用。
func sanitizeKernel(e *Entry) error {
	if w, ok := e.Options.(option.DialerOptionsWrapper); ok {
		if w.TakeDialerOptions().Detour != "" {
			return reason("节点依赖其他出站（detour），暂不支持")
		}
		w.ReplaceDialerOptions(option.DialerOptions{})
	}
	if w, ok := e.Options.(option.OutboundTLSOptionsWrapper); ok {
		if t := w.TakeOutboundTLSOptions(); t != nil {
			if t.CertificatePath != "" || t.ClientCertificatePath != "" || t.ClientKeyPath != "" || t.ECH != nil && t.ECH.ConfigPath != "" {
				return reason("节点引用了本机文件（证书或密钥路径），无法导入")
			}
			t.Engine = ""
			if r := t.Reality; r != nil && r.Enabled {
				if key, ok := realityKey(r.PublicKey); ok {
					r.PublicKey = key
				}
				r.ShortID = strings.ToLower(r.ShortID)
			}
		}
	}
	switch o := e.Options.(type) {
	case *option.ShadowsocksOutboundOptions:
		o.Method = normalizeSSMethod(o.Method)
		o.Network = normalizeNetwork(o.Network)
		normalizeUoT(o.UDPOverTCP)
		if o.Plugin != "" {
			p, err := readSSPlugin(o.Plugin, o.PluginOptions)
			if err != nil {
				return err
			}
			o.Plugin, o.PluginOptions = p.name, p.options()
		}
	case *option.VMessOutboundOptions:
		o.Network = normalizeNetwork(o.Network)
		if o.Security == "" {
			o.Security = "auto"
		}
	case *option.VLESSOutboundOptions:
		o.Network = normalizeNetwork(o.Network)
	case *option.TrojanOutboundOptions:
		o.Network = normalizeNetwork(o.Network)
	case *option.HysteriaOutboundOptions:
		o.Network = normalizeNetwork(o.Network)
		o.ServerPort = hopMainPort(o.ServerPort, o.ServerPorts)
	case *option.Hysteria2OutboundOptions:
		o.Network = normalizeNetwork(o.Network)
		o.ServerPort = hopMainPort(o.ServerPort, o.ServerPorts)
	case *option.TUICOutboundOptions:
		o.Network = normalizeNetwork(o.Network)
	case *option.SOCKSOutboundOptions:
		o.Network = normalizeNetwork(o.Network)
		normalizeUoT(o.UDPOverTCP)
	case *option.SSHOutboundOptions:
		if o.PrivateKeyPath != "" {
			return reason("节点引用了本机文件（私钥路径），无法导入")
		}
	case *option.WireGuardEndpointOptions:
		o.System, o.Name, o.ListenPort = false, "", 0
		if k, ok := wgKey(o.PrivateKey); ok {
			o.PrivateKey = k
		}
		for i := range o.Peers {
			p := &o.Peers[i]
			if k, ok := wgKey(p.PublicKey); ok {
				p.PublicKey = k
			}
			if k, ok := wgKey(p.PreSharedKey); ok {
				p.PreSharedKey = k
			}
		}
	}
	return nil
}

// normalizeNetwork 上游 NetworkList 读入 ["tcp","udp"] 后存成 "tcp\nudp",原样写出时内核再读不回来;
// 两者都有等于缺省(空),只有一种时保留那一种。
func normalizeNetwork(n option.NetworkList) option.NetworkList {
	if n == "" {
		return ""
	}
	tcp, udp := false, false
	for _, x := range n.Build() {
		switch x {
		case "tcp":
			tcp = true
		case "udp":
			udp = true
		}
	}
	switch {
	case tcp && !udp:
		return "tcp"
	case udp && !tcp:
		return "udp"
	}
	return ""
}

// normalizeUoT UDP over TCP 第 2 版是内核缺省,写成 0(上游写出时把 0 与 2 都写成 true)。
func normalizeUoT(u *option.UDPOverTCPOptions) {
	if u != nil && u.Version == 2 {
		u.Version = 0
	}
}

// hopMainPort 设了端口跳跃而没写 server_port 时(内核此时忽略 server_port),取第一个跳跃端口作展示端口。
func hopMainPort(port uint16, hop []string) uint16 {
	if port != 0 || len(hop) == 0 {
		return port
	}
	if rs, ok := fromKernelPorts(hop); ok {
		return rs[0].from
	}
	return port
}

// fromOutbound 是 FromOutbound 的实现。
func fromOutbound(ctx context.Context, raw json.RawMessage, endpoint bool) (*Entry, error) {
	e, err := decodeKernel(Context(ctx), raw, endpoint)
	if err != nil {
		var r reason
		if errors.As(err, &r) {
			return nil, fmt.Errorf("format: %s", r)
		}
		return nil, fmt.Errorf("format: 读取节点失败：%s", kernelReason(err))
	}
	fillAddress(e)
	if e.Name == "" {
		e.Name = defaultName(e.Type, e.Server, e.Port)
	}
	return e, nil
}

// writeSingBox 是 WriteSingBox 的实现:节点按顺序分到 outbounds 与 endpoints,缩进两格;标签重复时后来者加后缀。
func writeSingBox(ctx context.Context, nodes []Named) ([]byte, int, error) {
	var outs, eps [][]byte
	names := newUniqueNames()
	for _, n := range nodes {
		if n.Entry == nil {
			continue
		}
		raw, err := Outbound(ctx, n.Entry, names.take(displayName(n)))
		if err != nil {
			return nil, 0, err
		}
		if n.Entry.Endpoint {
			eps = append(eps, raw)
		} else {
			outs = append(outs, raw)
		}
	}
	var b bytes.Buffer
	b.WriteString(`{"outbounds":[`)
	b.Write(bytes.Join(outs, []byte(",")))
	b.WriteString(`],"endpoints":[`)
	b.Write(bytes.Join(eps, []byte(",")))
	b.WriteString(`]}`)
	var out bytes.Buffer
	if err := json.Indent(&out, b.Bytes(), "", "  "); err != nil {
		return nil, 0, fmt.Errorf("format: 写出内核 JSON 失败：%w", err)
	}
	out.WriteByte('\n')
	return out.Bytes(), len(outs) + len(eps), nil
}

// displayName 写出时用的名字:Named.Name,为空时用 Entry.Name,再为空时生成。
func displayName(n Named) string {
	if strings.TrimSpace(n.Name) != "" {
		return n.Name
	}
	if n.Entry != nil {
		if s := strings.TrimSpace(n.Entry.Name); s != "" {
			return s
		}
		return defaultName(n.Entry.Type, n.Entry.Server, n.Entry.Port)
	}
	return ""
}

// uniqueNames 写出时保证名字不重复:重名(含预先占用的名字)的后来者加后缀「 2」「 3」…
// 每个名字记住下一个可用后缀,大量重名时仍是线性时间。
type uniqueNames struct {
	used map[string]bool
	next map[string]int
}

func newUniqueNames(reserved ...string) *uniqueNames {
	u := &uniqueNames{used: map[string]bool{}, next: map[string]int{}}
	for _, r := range reserved {
		u.used[r] = true
	}
	return u
}

func (u *uniqueNames) take(name string) string {
	out := name
	i := max(u.next[name], 2)
	for u.used[out] {
		out = fmt.Sprintf("%s %d", name, i)
		i++
	}
	u.next[name] = i
	u.used[out] = true
	return out
}
