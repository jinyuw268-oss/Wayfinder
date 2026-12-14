package format

import (
	"encoding/base64"
	"encoding/json"
	"net/netip"
	"strconv"
	"strings"
	"unicode/utf8"

	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/option"
)

// shareURI 是 ShareURI 的实现。链接带不了的调优参数(多路复用、端口跳跃间隔、QUIC 窗口等)不写;
// 链接表示不了、写出来对方也连不上的节点(未知插件、多个 WireGuard 对端、带私钥的 SSH 等)返回 false。
func shareURI(e *Entry, name string) (string, bool) {
	if e == nil || e.Options == nil {
		return "", false
	}
	name = strings.TrimSpace(name)
	if name == "" {
		name = strings.TrimSpace(displayName(Named{Entry: e}))
	}
	if name == "" {
		name = defaultName(e.Type, e.Server, e.Port)
	}
	switch o := e.Options.(type) {
	case *option.ShadowsocksOutboundOptions:
		return ssURI(o, name)
	case *option.VMessOutboundOptions:
		return vmessURI(o, name)
	case *option.VLESSOutboundOptions:
		return vlessURI(o, name)
	case *option.TrojanOutboundOptions:
		return trojanURI(o, name)
	case *option.HysteriaOutboundOptions:
		return hysteriaURI(o, name)
	case *option.Hysteria2OutboundOptions:
		return hysteria2URI(o, name)
	case *option.TUICOutboundOptions:
		return tuicURI(o, name)
	case *option.AnyTLSOutboundOptions:
		return anytlsURI(o, name)
	case *option.WireGuardEndpointOptions:
		return wireguardURI(o, name)
	case *option.SOCKSOutboundOptions:
		return socksURI(o, name)
	case *option.HTTPOutboundOptions:
		return httpURI(o, name)
	case *option.SSHOutboundOptions:
		return sshURI(o, name)
	}
	return "", false
}

func okServer(server string, port uint16) bool { return validHost(server) && port != 0 }

// link 拼成 scheme://userinfo@host:port[sep query]#name。
func link(scheme, userinfo, server string, port uint16, sep string, q *queryBuilder, name string) string {
	var b strings.Builder
	b.WriteString(scheme)
	b.WriteString("://")
	if userinfo != "" {
		b.WriteString(userinfo)
		b.WriteByte('@')
	}
	b.WriteString(hostPort(server, port))
	if q != nil && q.b.Len() > 0 {
		b.WriteString(sep)
		b.WriteString(q.String())
	}
	b.WriteByte('#')
	b.WriteString(escape(name))
	return b.String()
}

func ssURI(o *option.ShadowsocksOutboundOptions, name string) (string, bool) {
	if !okServer(o.Server, o.ServerPort) || !ssMethods[o.Method] {
		return "", false
	}
	var user string
	if ss2022KeyLen[o.Method] > 0 {
		// SIP002:AEAD-2022 的 userinfo 不用 base64,方法与密码分别百分号编码。
		user = escape(o.Method) + ":" + escape(o.Password)
	} else {
		user = base64.RawURLEncoding.EncodeToString([]byte(o.Method + ":" + o.Password))
	}
	var q *queryBuilder
	if o.Plugin != "" {
		p, err := readSSPlugin(o.Plugin, o.PluginOptions)
		if err != nil || o.Plugin != p.name {
			return "", false
		}
		v := p.name
		if opts := p.options(); opts != "" {
			v += ";" + opts
		}
		q = &queryBuilder{}
		q.add("plugin", v)
	}
	return link("ss", user, o.Server, o.ServerPort, "/?", q, name), true
}

// vmessShare v2rayN 分享链接的 JSON(字段顺序固定)。
type vmessShare struct {
	V    string `json:"v"`
	PS   string `json:"ps"`
	Add  string `json:"add"`
	Port string `json:"port"`
	ID   string `json:"id"`
	Aid  string `json:"aid"`
	Scy  string `json:"scy"`
	Net  string `json:"net"`
	Type string `json:"type"`
	Host string `json:"host"`
	Path string `json:"path"`
	TLS  string `json:"tls"`
	SNI  string `json:"sni"`
	ALPN string `json:"alpn"`
	FP   string `json:"fp"`
	// Insecure 不校验证书时为 "1"(v2rayN 的字段之外的扩展,读取方不认识会忽略)。
	Insecure string `json:"insecure,omitempty"`
}

func vmessURI(o *option.VMessOutboundOptions, name string) (string, bool) {
	if !okServer(o.Server, o.ServerPort) {
		return "", false
	}
	s := vmessShare{
		V: "2", PS: name, Add: o.Server, Port: strconv.Itoa(int(o.ServerPort)),
		ID: o.UUID, Aid: strconv.Itoa(o.AlterId), Scy: o.Security, Net: "tcp", Type: "none",
	}
	if s.Scy == "" {
		s.Scy = "auto"
	}
	if t := o.TLS; t != nil && t.Enabled {
		if t.Reality != nil && t.Reality.Enabled {
			return "", false
		}
		s.TLS, s.SNI, s.ALPN = "tls", t.ServerName, strings.Join(t.ALPN, ",")
		if t.UTLS != nil && t.UTLS.Enabled {
			s.FP = t.UTLS.Fingerprint
		}
		if t.Insecure {
			s.Insecure = "1"
		}
	}
	if tr := o.Transport; tr != nil {
		switch tr.Type {
		case C.V2RayTransportTypeWebsocket:
			s.Net, s.Host, s.Path = "ws", headerValue(tr.WebsocketOptions.Headers, "Host"), wsLinkPath(tr.WebsocketOptions)
		case C.V2RayTransportTypeHTTP:
			s.Net, s.Host, s.Path = "h2", strings.Join(tr.HTTPOptions.Host, ","), tr.HTTPOptions.Path
		case C.V2RayTransportTypeGRPC:
			s.Net, s.Path, s.Type = "grpc", tr.GRPCOptions.ServiceName, "gun"
		case C.V2RayTransportTypeHTTPUpgrade:
			s.Net, s.Host, s.Path = "httpupgrade", tr.HTTPUpgradeOptions.Host, tr.HTTPUpgradeOptions.Path
		case C.V2RayTransportTypeQUIC:
			s.Net = "quic"
		default:
			return "", false
		}
	}
	raw, err := json.Marshal(s)
	if err != nil {
		return "", false
	}
	return "vmess://" + base64.StdEncoding.EncodeToString(raw), true
}

// wsLinkPath ws 路径;Xray 风格的 early data(Sec-WebSocket-Protocol)写成路径里的 ?ed=N。
func wsLinkPath(ws option.V2RayWebsocketOptions) string {
	if ws.MaxEarlyData > 0 && strings.EqualFold(ws.EarlyDataHeaderName, earlyDataHeader) {
		return joinEarlyData(ws.Path, ws.MaxEarlyData)
	}
	return ws.Path
}

// xrayParams 写 Xray 分享链接的 security 与传输参数(vless、trojan 共用)。
func xrayParams(q *queryBuilder, t *option.OutboundTLSOptions, tr *option.V2RayTransportOptions) bool {
	if t == nil || !t.Enabled {
		q.add("security", "none")
	} else {
		reality := t.Reality != nil && t.Reality.Enabled
		if reality {
			q.add("security", "reality")
		} else {
			q.add("security", "tls")
		}
		q.add("sni", t.ServerName)
		q.add("alpn", strings.Join(t.ALPN, ","))
		if t.UTLS != nil && t.UTLS.Enabled {
			q.add("fp", t.UTLS.Fingerprint)
		}
		if reality {
			q.add("pbk", t.Reality.PublicKey)
			q.add("sid", t.Reality.ShortID)
		}
		q.flag("allowInsecure", t.Insecure)
	}
	if tr == nil {
		q.add("type", "tcp")
		return true
	}
	switch tr.Type {
	case C.V2RayTransportTypeWebsocket:
		q.add("type", "ws")
		q.add("host", headerValue(tr.WebsocketOptions.Headers, "Host"))
		q.add("path", wsLinkPath(tr.WebsocketOptions))
	case C.V2RayTransportTypeGRPC:
		q.add("type", "grpc")
		q.add("serviceName", tr.GRPCOptions.ServiceName)
	case C.V2RayTransportTypeHTTP:
		q.add("type", "http")
		q.add("host", strings.Join(tr.HTTPOptions.Host, ","))
		q.add("path", tr.HTTPOptions.Path)
	case C.V2RayTransportTypeHTTPUpgrade:
		q.add("type", "httpupgrade")
		q.add("host", tr.HTTPUpgradeOptions.Host)
		q.add("path", tr.HTTPUpgradeOptions.Path)
	case C.V2RayTransportTypeQUIC:
		q.add("type", "quic")
	default:
		return false
	}
	return true
}

func vlessURI(o *option.VLESSOutboundOptions, name string) (string, bool) {
	if !okServer(o.Server, o.ServerPort) {
		return "", false
	}
	q := &queryBuilder{}
	q.add("encryption", "none")
	q.add("flow", o.Flow)
	if p := o.PacketEncoding; p != nil && *p == "packetaddr" {
		q.add("packetEncoding", "packetaddr")
	}
	if !xrayParams(q, o.TLS, o.Transport) {
		return "", false
	}
	return link("vless", escape(o.UUID), o.Server, o.ServerPort, "?", q, name), true
}

func trojanURI(o *option.TrojanOutboundOptions, name string) (string, bool) {
	if !okServer(o.Server, o.ServerPort) {
		return "", false
	}
	q := &queryBuilder{}
	if !xrayParams(q, o.TLS, o.Transport) {
		return "", false
	}
	return link("trojan", escape(o.Password), o.Server, o.ServerPort, "?", q, name), true
}

func hysteriaURI(o *option.HysteriaOutboundOptions, name string) (string, bool) {
	up, down := mbpsOf(o.UpMbps, o.Up.Value()), mbpsOf(o.DownMbps, o.Down.Value())
	if !okServer(o.Server, o.ServerPort) || o.TLS == nil || up == 0 || down == 0 {
		return "", false
	}
	auth := o.AuthString
	if auth == "" && len(o.Auth) > 0 {
		if !utf8.Valid(o.Auth) {
			return "", false
		}
		auth = string(o.Auth)
	}
	q := &queryBuilder{}
	q.add("auth", auth)
	q.add("peer", o.TLS.ServerName)
	q.flag("insecure", o.TLS.Insecure)
	q.add("upmbps", strconv.Itoa(up))
	q.add("downmbps", strconv.Itoa(down))
	q.add("alpn", strings.Join(o.TLS.ALPN, ","))
	if o.Obfs != "" {
		q.add("obfs", "xplus")
		q.add("obfsParam", o.Obfs)
	}
	if len(o.ServerPorts) > 0 {
		rs, ok := fromKernelPorts(o.ServerPorts)
		if !ok {
			return "", false
		}
		q.add("mport", portList(rs))
	}
	return link("hysteria", "", o.Server, o.ServerPort, "?", q, name), true
}

func hysteria2URI(o *option.Hysteria2OutboundOptions, name string) (string, bool) {
	if !okServer(o.Server, o.ServerPort) || o.TLS == nil || o.Realm != nil {
		return "", false
	}
	q := &queryBuilder{}
	q.add("sni", o.TLS.ServerName)
	q.flag("insecure", o.TLS.Insecure)
	if o.Obfs != nil {
		if o.Obfs.Type != C.Hysteria2ObfsTypeSalamander {
			return "", false
		}
		q.add("obfs", o.Obfs.Type)
		q.add("obfs-password", o.Obfs.Password)
	}
	if len(o.ServerPorts) > 0 {
		rs, ok := fromKernelPorts(o.ServerPorts)
		if !ok {
			return "", false
		}
		q.add("mport", portList(rs))
	}
	user := ""
	if o.Password != "" {
		user = escape(o.Password)
	}
	return link("hysteria2", user, o.Server, o.ServerPort, "/?", q, name), true
}

func tuicURI(o *option.TUICOutboundOptions, name string) (string, bool) {
	if !okServer(o.Server, o.ServerPort) || o.TLS == nil {
		return "", false
	}
	q := &queryBuilder{}
	q.add("sni", o.TLS.ServerName)
	q.add("alpn", strings.Join(o.TLS.ALPN, ","))
	q.add("congestion_control", o.CongestionControl)
	q.add("udp_relay_mode", o.UDPRelayMode)
	q.flag("allow_insecure", o.TLS.Insecure)
	q.flag("disable_sni", o.TLS.DisableSNI)
	q.flag("reduce_rtt", o.ZeroRTTHandshake)
	return link("tuic", escape(o.UUID)+":"+escape(o.Password), o.Server, o.ServerPort, "?", q, name), true
}

func anytlsURI(o *option.AnyTLSOutboundOptions, name string) (string, bool) {
	if !okServer(o.Server, o.ServerPort) || o.TLS == nil || o.TLS.Reality != nil && o.TLS.Reality.Enabled {
		return "", false
	}
	q := &queryBuilder{}
	q.add("sni", o.TLS.ServerName)
	q.flag("insecure", o.TLS.Insecure)
	q.add("alpn", strings.Join(o.TLS.ALPN, ","))
	if o.TLS.UTLS != nil && o.TLS.UTLS.Enabled {
		q.add("fp", o.TLS.UTLS.Fingerprint)
	}
	return link("anytls", escape(o.Password), o.Server, o.ServerPort, "/?", q, name), true
}

func prefixList(ps []netip.Prefix) string {
	parts := make([]string, len(ps))
	for i, p := range ps {
		parts[i] = p.String()
	}
	return strings.Join(parts, ",")
}

func wireguardURI(o *option.WireGuardEndpointOptions, name string) (string, bool) {
	if len(o.Peers) != 1 {
		return "", false
	}
	p := o.Peers[0]
	if !okServer(p.Address, p.Port) {
		return "", false
	}
	q := &queryBuilder{}
	q.add("publickey", p.PublicKey)
	q.add("presharedkey", p.PreSharedKey)
	q.add("address", prefixList(o.Address))
	if o.MTU > 0 {
		q.add("mtu", strconv.FormatUint(uint64(o.MTU), 10))
	}
	if len(p.Reserved) == 3 {
		q.add("reserved", strconv.Itoa(int(p.Reserved[0]))+","+strconv.Itoa(int(p.Reserved[1]))+","+strconv.Itoa(int(p.Reserved[2])))
	}
	if allowed := prefixList(p.AllowedIPs); allowed != strings.Join(defaultAllowedIPs, ",") {
		q.add("allowedips", allowed)
	}
	if p.PersistentKeepaliveInterval > 0 {
		q.add("keepalive", strconv.Itoa(int(p.PersistentKeepaliveInterval)))
	}
	return link("wireguard", escape(o.PrivateKey), p.Address, p.Port, "?", q, name), true
}

func userinfo(user, pass string) string {
	if user == "" && pass == "" {
		return ""
	}
	return escape(user) + ":" + escape(pass)
}

func socksURI(o *option.SOCKSOutboundOptions, name string) (string, bool) {
	if !okServer(o.Server, o.ServerPort) || strings.HasPrefix(o.Version, "4") {
		return "", false
	}
	return link("socks5", userinfo(o.Username, o.Password), o.Server, o.ServerPort, "?", nil, name), true
}

func httpURI(o *option.HTTPOutboundOptions, name string) (string, bool) {
	if !okServer(o.Server, o.ServerPort) || o.Path != "" || len(o.Headers) > 0 {
		return "", false
	}
	scheme := "http"
	q := &queryBuilder{}
	if t := o.TLS; t != nil && t.Enabled {
		if t.Reality != nil && t.Reality.Enabled {
			return "", false
		}
		scheme = "https"
		q.add("sni", t.ServerName)
		q.flag("insecure", t.Insecure)
	}
	return link(scheme, userinfo(o.Username, o.Password), o.Server, o.ServerPort, "?", q, name), true
}

func sshURI(o *option.SSHOutboundOptions, name string) (string, bool) {
	if !okServer(o.Server, o.ServerPort) || o.User == "" || o.Password == "" ||
		len(o.PrivateKey) > 0 || o.PrivateKeyPath != "" || len(o.HostKey) > 0 {
		return "", false
	}
	return link("ssh", userinfo(o.User, o.Password), o.Server, o.ServerPort, "?", nil, name), true
}
