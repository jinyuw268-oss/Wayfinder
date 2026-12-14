package format

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing/common/json/badoption"
	"go.yaml.in/yaml/v3"
)

// ymap 按写入顺序排列键的 YAML 映射(输出确定)。
type ymap struct{ n *yaml.Node }

func newYMap() ymap { return ymap{&yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}} }

func ystr(s string) *yaml.Node { return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: s} }

func yint(i int) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: strconv.Itoa(i)}
}

func ybool(b bool) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: strconv.FormatBool(b)}
}

func yseq(items ...*yaml.Node) *yaml.Node {
	return &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Content: items}
}

func ystrs(v []string) *yaml.Node {
	n := yseq()
	for _, s := range v {
		n.Content = append(n.Content, ystr(s))
	}
	return n
}

func (m ymap) put(k string, v *yaml.Node) { m.n.Content = append(m.n.Content, ystr(k), v) }

// str 非空才写。
func (m ymap) str(k, v string) {
	if v != "" {
		m.put(k, ystr(v))
	}
}

func (m ymap) num(k string, v int) {
	if v != 0 {
		m.put(k, yint(v))
	}
}

// on 为真才写。
func (m ymap) on(k string, v bool) {
	if v {
		m.put(k, ybool(true))
	}
}

func (m ymap) list(k string, v []string) {
	if len(v) > 0 {
		m.put(k, ystrs(v))
	}
}

func (m ymap) sub(k string, v ymap) {
	if len(v.n.Content) > 0 {
		m.put(k, v.n)
	}
}

// clashBuiltins Clash / Mihomo 内置的出站名。
var clashBuiltins = []string{"DIRECT", "REJECT", "REJECT-DROP", "PASS", "COMPATIBLE", "GLOBAL"}

// clashFallbackGroup 名字里一个能用的字都不剩时的组名。
const clashFallbackGroup = "节点选择"

// clashGroupName 由 name 得出能写进 Clash 配置的组名:规则按英文逗号分隔字段,逗号换成全角逗号;
// 换行等控制字符换成空格;再去掉两端空白,为空时用 clashFallbackGroup。
func clashGroupName(name string) string {
	name = strings.TrimSpace(strings.Map(func(r rune) rune {
		switch {
		case r == ',':
			return '，'
		case unicode.IsControl(r):
			return ' '
		}
		return r
	}, name))
	if name == "" {
		return clashFallbackGroup
	}
	return name
}

// writeClash 是 WriteClash 的实现。
func writeClash(nodes []Named, group string) ([]byte, int, error) {
	// 组名不能与 Clash 内置的出站名相同;节点名还不能与组名相同,也不能互相重复。
	taken := newUniqueNames(clashBuiltins...)
	group = taken.take(clashGroupName(group))
	proxies := yseq()
	var names []string
	for _, n := range nodes {
		if n.Entry == nil {
			continue
		}
		base := displayName(n)
		if _, ok := clashProxy(n.Entry, base); !ok {
			continue
		}
		name := taken.take(base)
		p, _ := clashProxy(n.Entry, name)
		proxies.Content = append(proxies.Content, p.n)
		names = append(names, name)
	}
	members := names
	if len(members) == 0 {
		members = []string{"DIRECT"} // 空组 Clash 不认,放直连保证配置能加载
	}
	g := newYMap()
	g.put("name", ystr(group))
	g.put("type", ystr("select"))
	g.put("proxies", ystrs(members))
	root := newYMap()
	root.put("proxies", proxies)
	root.put("proxy-groups", yseq(g.n))
	root.put("rules", ystrs([]string{"MATCH," + group}))
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(root.n); err != nil {
		return nil, 0, fmt.Errorf("format: 写出 Clash 配置失败：%w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, 0, fmt.Errorf("format: 写出 Clash 配置失败：%w", err)
	}
	return buf.Bytes(), len(names), nil
}

// clashProxy 一个节点的 Clash 写法:name / type / server / port 在前,其余键顺序固定;Clash 表示不了时返回 false。
func clashProxy(e *Entry, name string) (ymap, bool) {
	m := newYMap()
	head := func(typ, server string, port uint16) bool {
		if !okServer(server, port) {
			return false
		}
		m.put("name", ystr(name))
		m.put("type", ystr(typ))
		m.put("server", ystr(server))
		m.put("port", yint(int(port)))
		return true
	}
	switch o := e.Options.(type) {
	case *option.ShadowsocksOutboundOptions:
		if !head("ss", o.Server, o.ServerPort) || !ssMethods[o.Method] {
			return m, false
		}
		m.put("cipher", ystr(o.Method))
		m.put("password", ystr(o.Password))
		m.put("udp", ybool(hasUDP(o.Network)))
		if u := o.UDPOverTCP; u != nil && u.Enabled {
			v := int(u.Version)
			if v == 0 {
				v = 2 // 内核缺省为第 2 版
			}
			m.put("udp-over-tcp", ybool(true))
			m.put("udp-over-tcp-version", yint(v))
		}
		if o.Plugin != "" {
			p, err := readSSPlugin(o.Plugin, o.PluginOptions)
			if err != nil || o.Plugin != p.name {
				return m, false
			}
			po := newYMap()
			switch p.name {
			case "obfs-local":
				m.put("plugin", ystr("obfs"))
				po.put("mode", ystr(p.mode))
				po.str("host", p.host)
			case "v2ray-plugin":
				if p.mode != "websocket" {
					return m, false
				}
				m.put("plugin", ystr("v2ray-plugin"))
				po.put("mode", ystr(p.mode))
				po.on("tls", p.tls)
				po.str("host", p.host)
				po.str("path", p.path)
				po.put("mux", ybool(!p.muxOff))
			}
			m.put("plugin-opts", po.n)
		}
		clashWriteMux(m, o.Multiplex)
	case *option.VMessOutboundOptions:
		if !head("vmess", o.Server, o.ServerPort) {
			return m, false
		}
		m.put("uuid", ystr(o.UUID))
		m.put("alterId", yint(o.AlterId))
		sec := o.Security
		if sec == "" {
			sec = "auto"
		}
		m.put("cipher", ystr(sec))
		m.put("udp", ybool(hasUDP(o.Network)))
		if !clashWriteTLS(m, o.TLS, "servername", true, false) || !clashWriteTransport(m, o.Transport) {
			return m, false
		}
		m.str("packet-encoding", o.PacketEncoding)
		m.on("global-padding", o.GlobalPadding)
		m.on("authenticated-length", o.AuthenticatedLength)
		clashWriteMux(m, o.Multiplex)
	case *option.VLESSOutboundOptions:
		if !head("vless", o.Server, o.ServerPort) {
			return m, false
		}
		m.put("uuid", ystr(o.UUID))
		m.str("flow", o.Flow)
		m.put("udp", ybool(hasUDP(o.Network)))
		if !clashWriteTLS(m, o.TLS, "servername", true, true) || !clashWriteTransport(m, o.Transport) {
			return m, false
		}
		if p := o.PacketEncoding; p != nil && *p == "packetaddr" {
			m.put("packet-encoding", ystr("packetaddr"))
		}
		clashWriteMux(m, o.Multiplex)
	case *option.TrojanOutboundOptions:
		if o.TLS == nil || !o.TLS.Enabled || !head("trojan", o.Server, o.ServerPort) {
			return m, false
		}
		m.put("password", ystr(o.Password))
		m.put("udp", ybool(hasUDP(o.Network)))
		if !clashWriteTLS(m, o.TLS, "sni", false, true) || !clashWriteTransport(m, o.Transport) {
			return m, false
		}
		clashWriteMux(m, o.Multiplex)
	case *option.HysteriaOutboundOptions:
		up, down := mbpsOf(o.UpMbps, o.Up.Value()), mbpsOf(o.DownMbps, o.Down.Value())
		if o.TLS == nil || up == 0 || down == 0 || !head("hysteria", o.Server, o.ServerPort) || !clashWritePorts(m, o.ServerPorts) {
			return m, false
		}
		if o.AuthString != "" {
			m.put("auth-str", ystr(o.AuthString))
		} else if len(o.Auth) > 0 {
			m.put("auth", ystr(base64.StdEncoding.EncodeToString(o.Auth)))
		}
		m.str("obfs", o.Obfs)
		m.put("protocol", ystr("udp"))
		m.put("up", ystr(strconv.Itoa(up)+" Mbps"))
		m.put("down", ystr(strconv.Itoa(down)+" Mbps"))
		clashWriteTLS(m, o.TLS, "sni", false, false)
	case *option.Hysteria2OutboundOptions:
		if o.TLS == nil || o.Realm != nil || o.Obfs != nil && o.Obfs.Type != C.Hysteria2ObfsTypeSalamander ||
			!head("hysteria2", o.Server, o.ServerPort) || !clashWritePorts(m, o.ServerPorts) {
			return m, false
		}
		if o.HopInterval > 0 {
			m.put("hop-interval", yint(int(time.Duration(o.HopInterval)/time.Second)))
		}
		m.put("password", ystr(o.Password))
		if o.UpMbps > 0 {
			m.put("up", ystr(strconv.Itoa(o.UpMbps)+" Mbps"))
		}
		if o.DownMbps > 0 {
			m.put("down", ystr(strconv.Itoa(o.DownMbps)+" Mbps"))
		}
		if o.Obfs != nil {
			m.put("obfs", ystr(o.Obfs.Type))
			m.put("obfs-password", ystr(o.Obfs.Password))
		}
		clashWriteTLS(m, o.TLS, "sni", false, false)
	case *option.TUICOutboundOptions:
		if o.TLS == nil || !head("tuic", o.Server, o.ServerPort) {
			return m, false
		}
		m.put("uuid", ystr(o.UUID))
		m.put("password", ystr(o.Password))
		if o.Heartbeat > 0 {
			m.put("heartbeat-interval", yint(int(time.Duration(o.Heartbeat)/time.Millisecond)))
		}
		m.on("disable-sni", o.TLS.DisableSNI)
		m.on("reduce-rtt", o.ZeroRTTHandshake)
		m.str("udp-relay-mode", o.UDPRelayMode)
		m.str("congestion-controller", o.CongestionControl)
		m.on("udp-over-stream", o.UDPOverStream)
		clashWriteTLS(m, o.TLS, "sni", false, false)
	case *option.AnyTLSOutboundOptions:
		if o.TLS == nil || !head("anytls", o.Server, o.ServerPort) {
			return m, false
		}
		m.put("password", ystr(o.Password))
		m.put("udp", ybool(true))
		clashWriteTLS(m, o.TLS, "sni", false, false)
		if o.IdleSessionCheckInterval > 0 {
			m.put("idle-session-check-interval", yint(int(time.Duration(o.IdleSessionCheckInterval)/time.Second)))
		}
		if o.IdleSessionTimeout > 0 {
			m.put("idle-session-timeout", yint(int(time.Duration(o.IdleSessionTimeout)/time.Second)))
		}
		m.num("min-idle-session", o.MinIdleSession)
	case *option.WireGuardEndpointOptions:
		if len(o.Peers) != 1 {
			return m, false
		}
		p := o.Peers[0]
		var v4, v6 []netip.Prefix
		for _, a := range o.Address {
			if a.Addr().Is4() {
				v4 = append(v4, a)
			} else {
				v6 = append(v6, a)
			}
		}
		if len(v4) > 1 || len(v6) > 1 || !head("wireguard", p.Address, p.Port) {
			return m, false
		}
		if len(v4) == 1 {
			m.put("ip", ystr(prefixText(v4[0])))
		}
		if len(v6) == 1 {
			m.put("ipv6", ystr(prefixText(v6[0])))
		}
		m.put("private-key", ystr(o.PrivateKey))
		m.put("public-key", ystr(p.PublicKey))
		m.str("pre-shared-key", p.PreSharedKey)
		allowed := make([]string, len(p.AllowedIPs))
		for i, a := range p.AllowedIPs {
			allowed[i] = a.String()
		}
		m.list("allowed-ips", allowed)
		if len(p.Reserved) == 3 {
			m.put("reserved", yseq(yint(int(p.Reserved[0])), yint(int(p.Reserved[1])), yint(int(p.Reserved[2]))))
		}
		m.num("persistent-keepalive", int(p.PersistentKeepaliveInterval))
		m.num("mtu", int(o.MTU))
		m.put("udp", ybool(true))
	case *option.SOCKSOutboundOptions:
		if strings.HasPrefix(o.Version, "4") || !head("socks5", o.Server, o.ServerPort) {
			return m, false
		}
		m.str("username", o.Username)
		m.str("password", o.Password)
		m.put("udp", ybool(hasUDP(o.Network)))
	case *option.HTTPOutboundOptions:
		if o.Path != "" || !head("http", o.Server, o.ServerPort) {
			return m, false
		}
		m.str("username", o.Username)
		m.str("password", o.Password)
		if t := o.TLS; t != nil && t.Enabled {
			m.put("tls", ybool(true))
			m.str("sni", t.ServerName)
			m.on("skip-cert-verify", t.Insecure)
		}
		clashWriteHeaders(m, "headers", o.Headers)
	case *option.SSHOutboundOptions:
		if o.PrivateKeyPath != "" || !head("ssh", o.Server, o.ServerPort) {
			return m, false
		}
		m.put("username", ystr(o.User))
		m.str("password", o.Password)
		if len(o.PrivateKey) == 1 {
			m.put("private-key", ystr(o.PrivateKey[0]))
		} else if len(o.PrivateKey) > 1 {
			return m, false
		}
		m.str("private-key-passphrase", o.PrivateKeyPassphrase)
		m.list("host-key", o.HostKey)
		m.list("host-key-algorithms", o.HostKeyAlgorithms)
	default:
		return m, false
	}
	return m, true
}

// prefixText 整机地址前缀只写地址。
func prefixText(p netip.Prefix) string {
	if p.Bits() == p.Addr().BitLen() {
		return p.Addr().String()
	}
	return p.String()
}

func clashWritePorts(m ymap, hop []string) bool {
	if len(hop) == 0 {
		return true
	}
	rs, ok := fromKernelPorts(hop)
	if !ok {
		return false
	}
	m.put("ports", ystr(portList(rs)))
	return true
}

// clashWriteTLS 写 TLS 相关键:tlsKey 为真时先写 tls: true(vmess / vless 用);reality 为真时允许写 reality-opts。
func clashWriteTLS(m ymap, t *option.OutboundTLSOptions, sniKey string, tlsKey, reality bool) bool {
	if t == nil || !t.Enabled {
		return true
	}
	isReality := t.Reality != nil && t.Reality.Enabled
	if isReality && !reality {
		return false
	}
	if tlsKey {
		m.put("tls", ybool(true))
	}
	m.str(sniKey, t.ServerName)
	m.on("skip-cert-verify", t.Insecure)
	m.list("alpn", t.ALPN)
	if t.UTLS != nil && t.UTLS.Enabled && t.UTLS.Fingerprint != "" {
		m.put("client-fingerprint", ystr(t.UTLS.Fingerprint))
	}
	if isReality {
		r := newYMap()
		r.put("public-key", ystr(t.Reality.PublicKey))
		r.str("short-id", t.Reality.ShortID)
		m.put("reality-opts", r.n)
	}
	return true
}

func clashWriteTransport(m ymap, tr *option.V2RayTransportOptions) bool {
	if tr == nil {
		return true
	}
	switch tr.Type {
	case C.V2RayTransportTypeWebsocket:
		ws := tr.WebsocketOptions
		m.put("network", ystr("ws"))
		o := newYMap()
		o.str("path", ws.Path)
		clashWriteHeaders(o, "headers", ws.Headers)
		if ws.MaxEarlyData > 0 {
			o.put("max-early-data", yint(int(ws.MaxEarlyData)))
			o.str("early-data-header-name", ws.EarlyDataHeaderName)
		}
		m.put("ws-opts", o.n)
	case C.V2RayTransportTypeHTTPUpgrade:
		hu := tr.HTTPUpgradeOptions
		m.put("network", ystr("ws"))
		o := newYMap()
		o.str("path", hu.Path)
		h := badoption.HTTPHeader{}
		for k, v := range hu.Headers {
			h[k] = v
		}
		if hu.Host != "" {
			h["Host"] = badoption.Listable[string]{hu.Host}
		}
		clashWriteHeaders(o, "headers", h)
		o.put("v2ray-http-upgrade", ybool(true))
		m.put("ws-opts", o.n)
	case C.V2RayTransportTypeHTTP:
		m.put("network", ystr("h2"))
		o := newYMap()
		o.list("host", tr.HTTPOptions.Host)
		o.str("path", tr.HTTPOptions.Path)
		m.put("h2-opts", o.n)
	case C.V2RayTransportTypeGRPC:
		m.put("network", ystr("grpc"))
		o := newYMap()
		o.str("grpc-service-name", tr.GRPCOptions.ServiceName)
		m.put("grpc-opts", o.n)
	default:
		return false
	}
	return true
}

// clashWriteHeaders 请求头按名字排序写出,每个头只写第一个值。
func clashWriteHeaders(m ymap, key string, h badoption.HTTPHeader) {
	if len(h) == 0 {
		return
	}
	names := make([]string, 0, len(h))
	for k, v := range h {
		if len(v) > 0 {
			names = append(names, k)
		}
	}
	slices.Sort(names)
	o := newYMap()
	for _, k := range names {
		o.put(k, ystr(h[k][0]))
	}
	m.sub(key, o)
}

func clashWriteMux(m ymap, mux *option.OutboundMultiplexOptions) {
	if mux == nil || !mux.Enabled {
		return
	}
	s := newYMap()
	s.put("enabled", ybool(true))
	s.str("protocol", mux.Protocol)
	s.num("max-connections", mux.MaxConnections)
	s.num("min-streams", mux.MinStreams)
	s.num("max-streams", mux.MaxStreams)
	s.on("padding", mux.Padding)
	if b := mux.Brutal; b != nil && b.Enabled {
		bo := newYMap()
		bo.put("enabled", ybool(true))
		bo.put("up", ystr(strconv.Itoa(b.UpMbps)+" Mbps"))
		bo.put("down", ystr(strconv.Itoa(b.DownMbps)+" Mbps"))
		s.put("brutal-opts", bo.n)
	}
	m.put("smux", s.n)
}
