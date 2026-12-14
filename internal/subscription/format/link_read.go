package format

import (
	"encoding/json"
	"net/netip"
	"strconv"
	"strings"

	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/option"

	"wayfinder/internal/model"
)

// readURIList 读节点链接列表:每行一条,空行与以 # 或 // 开头的注释行跳过。
// 至少有一行是节点链接(含不支持的协议)才算认出;否则整段报错。
func readURIList(text string) (Result, error) {
	res := Result{Kind: KindURIList}
	recognized, candidates := 0, 0
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line[0] == '#' || strings.HasPrefix(line, "//") || isMetaLine(line) {
			continue
		}
		candidates++
		item, ok := readLink(line)
		if ok {
			recognized++
		}
		res.Items = append(res.Items, item)
	}
	switch {
	case recognized > 0:
		return res, nil
	case candidates == 0:
		return Result{}, errEmpty
	default:
		return Result{}, errUnknown
	}
}

// isMetaLine 订阅里的说明行,如 "STATUS=…"、"REMARKS=…"(键为大写字母与下划线,后跟 '=')。
func isMetaLine(line string) bool {
	i := 0
	for i < len(line) && (line[i] >= 'A' && line[i] <= 'Z' || line[i] == '_') {
		i++
	}
	return i > 0 && i < len(line) && line[i] == '='
}

// readLink 读一条链接;第二个返回值表示这一行是否像节点链接(普通网址与非链接文本不算)。
func readLink(line string) (Item, bool) {
	scheme, ok := linkScheme(line)
	if !ok {
		return Item{Reason: "不是节点链接"}, false
	}
	var (
		e    *Entry
		name string
		err  error
	)
	switch scheme {
	case "ss":
		e, name, err = readSSLink(line)
	case "vmess":
		e, name, err = readVMessLink(line)
	case "vless":
		e, name, err = readVLESSLink(line)
	case "trojan":
		e, name, err = readTrojanLink(line)
	case "hysteria":
		e, name, err = readHysteriaLink(line)
	case "hysteria2", "hy2":
		e, name, err = readHysteria2Link(line)
	case "tuic":
		e, name, err = readTUICLink(line)
	case "anytls":
		e, name, err = readAnyTLSLink(line)
	case "wireguard", "wg":
		e, name, err = readWireGuardLink(line)
	case "socks", "socks5", "socks5h":
		e, name, err = readSOCKSLink(line)
	case "http", "https":
		e, name, err = readHTTPLink(line)
		if err == errNotNode {
			return Item{Type: scheme, Reason: "不是节点链接（普通网址）"}, false
		}
	case "ssh":
		e, name, err = readSSHLink(line)
	default:
		_, name = cutName(line[len(scheme)+3:])
		return Item{Type: scheme, Name: name, Reason: "不支持的协议 " + token(scheme)}, true
	}
	if err == nil {
		err = checkEntry(e)
	}
	if err != nil {
		if e != nil && name == "" {
			name = e.Name
		}
		return Item{Type: scheme, Name: name, Reason: reasonText(err)}, true
	}
	return Item{Entry: e, Name: e.Name, Type: scheme}, true
}

var errNotNode = reason("不是节点链接")

// linkServer 取链接里的服务器与端口;端口缺省时用 defPort(为 0 表示必填)。
func linkServer(lp linkParts, defPort uint16) (string, uint16, error) {
	host := strings.TrimSpace(lp.host)
	if host == "" {
		return "", 0, reason("缺少服务器地址")
	}
	if !validHost(host) {
		return "", 0, reason("服务器地址无效")
	}
	if lp.port == "" {
		if defPort == 0 {
			return "", 0, reason("缺少端口")
		}
		return host, defPort, nil
	}
	port, ok := parsePort(lp.port)
	if !ok {
		return "", 0, reason("端口无效")
	}
	return host, port, nil
}

// ---- Shadowsocks(SIP002 与旧式整段 base64)----------------------------------

func readSSLink(line string) (*Entry, string, error) {
	rest := line[len("ss://"):]
	rest, name := cutName(rest)
	rest, query := cutQuery(rest)
	var method, password, hostport string
	if at := strings.LastIndexByte(rest, '@'); at >= 0 {
		user := rest[:at]
		hostport = strings.TrimSuffix(rest[at+1:], "/")
		if m, p, plain := strings.Cut(user, ":"); plain {
			method, password = unescape(m, false), unescape(p, false)
		} else if u := unescape(user, false); strings.Contains(u, ":") {
			method, password, _ = strings.Cut(u, ":")
		} else {
			dec, ok := decodeBase64Text(u)
			if !ok {
				return nil, name, reason("Shadowsocks 链接格式有误")
			}
			var found bool
			if method, password, found = strings.Cut(dec, ":"); !found {
				return nil, name, reason("Shadowsocks 链接格式有误")
			}
		}
	} else {
		// 旧式整段 base64:标准字母表里的 '/' 可能出现在末尾,先按原样解码,不行再去掉末尾的 '/'。
		dec, ok := decodeBase64Text(unescape(rest, false))
		if !ok {
			dec, ok = decodeBase64Text(unescape(strings.TrimSuffix(rest, "/"), false))
		}
		if !ok {
			return nil, name, reason("Shadowsocks 链接格式有误")
		}
		at := strings.LastIndexByte(dec, '@')
		if at < 0 {
			return nil, name, reason("Shadowsocks 链接格式有误")
		}
		var found bool
		if method, password, found = strings.Cut(dec[:at], ":"); !found {
			return nil, name, reason("Shadowsocks 链接格式有误")
		}
		hostport = strings.TrimSpace(dec[at+1:])
	}
	if j := strings.IndexByte(hostport, '/'); j >= 0 {
		hostport = hostport[:j]
	}
	host, port, err := splitHostPort(hostport)
	if err != nil {
		return nil, name, err
	}
	server, sport, err := linkServer(linkParts{host: host, port: port}, 0)
	if err != nil {
		return nil, name, err
	}
	opts := &option.ShadowsocksOutboundOptions{
		ServerOptions: option.ServerOptions{Server: server, ServerPort: sport},
		Method:        normalizeSSMethod(method),
		Password:      password,
	}
	if raw := query.get("plugin"); raw != "" {
		pname, popts, _ := strings.Cut(raw, ";")
		p, err := readSSPlugin(pname, popts)
		if err != nil {
			return nil, name, err
		}
		opts.Plugin, opts.PluginOptions = p.name, p.options()
	}
	return newEntry(name, model.NodeShadowsocks, opts), name, nil
}

// ---- VMess(v2rayN 的 base64 JSON,或 uuid@host:port 写法)----------------------

func readVMessLink(line string) (*Entry, string, error) {
	payload, fragName := cutName(line[len("vmess://"):])
	if dec, ok := decodeBase64Text(strings.TrimSpace(payload)); ok && strings.HasPrefix(strings.TrimSpace(dec), "{") {
		return readVMessJSON(dec, fragName)
	}
	lp, err := splitLink(line)
	if err != nil {
		return nil, fragName, reason("VMess 链接格式有误")
	}
	server, port, err := linkServer(lp, 0)
	if err != nil {
		return nil, lp.name, err
	}
	q := lp.query
	opts := &option.VMessOutboundOptions{
		ServerOptions: option.ServerOptions{Server: server, ServerPort: port},
		UUID:          lp.user(),
		Security:      strings.ToLower(q.get("encryption")),
	}
	if opts.Security == "" {
		opts.Security = "auto"
	}
	if aid := q.get("aid", "alterid"); aid != "" {
		n, err := strconv.Atoi(aid)
		if err != nil {
			return nil, lp.name, reason("alterId 无效")
		}
		opts.AlterId = n
	}
	if opts.TLS, opts.Transport, err = xrayLinkSecurity(q, "none"); err != nil {
		return nil, lp.name, err
	}
	return newEntry(lp.name, model.NodeVMess, opts), lp.name, nil
}

func readVMessJSON(dec, fragName string) (*Entry, string, error) {
	var m map[string]any
	if err := json.Unmarshal([]byte(dec), &m); err != nil {
		return nil, fragName, reason("VMess 链接内容有误")
	}
	get := func(k string) string {
		switch v := m[k].(type) {
		case string:
			return strings.TrimSpace(v)
		case float64:
			return strconv.FormatFloat(v, 'f', -1, 64)
		case bool:
			return strconv.FormatBool(v)
		}
		return ""
	}
	name := get("ps")
	if name == "" {
		name = fragName
	}
	port, ok := parsePort(get("port"))
	if !ok {
		return nil, name, reason("端口无效")
	}
	server := strings.Trim(get("add"), "[]")
	if err := checkServer(server, port); err != nil {
		return nil, name, err
	}
	opts := &option.VMessOutboundOptions{
		ServerOptions: option.ServerOptions{Server: server, ServerPort: port},
		UUID:          get("id"),
		Security:      strings.ToLower(get("scy")),
	}
	if opts.Security == "" {
		opts.Security = "auto"
	}
	if aid := get("aid"); aid != "" {
		n, err := strconv.Atoi(aid)
		if err != nil {
			return nil, name, reason("alterId 无效")
		}
		opts.AlterId = n
	}
	host, path, header := get("host"), get("path"), strings.ToLower(get("type"))
	var ts transportSpec
	switch network := strings.ToLower(get("net")); network {
	case "", "tcp", "raw":
		if header == "http" {
			return nil, name, reason("不支持带 HTTP 伪装的 TCP 传输")
		}
	case "ws", "websocket":
		ts = transportSpec{kind: C.V2RayTransportTypeWebsocket, host: host, path: path}
	case "h2", "http":
		ts = transportSpec{kind: C.V2RayTransportTypeHTTP, host: host, path: path}
	case "grpc":
		if header == "multi" {
			return nil, name, reason("不支持 gRPC 的 multi 模式")
		}
		ts = transportSpec{kind: C.V2RayTransportTypeGRPC, serviceName: path}
	case "httpupgrade":
		ts = transportSpec{kind: C.V2RayTransportTypeHTTPUpgrade, host: host, path: path}
	case "quic":
		if s := strings.ToLower(host); s != "" && s != "none" || header != "" && header != "none" {
			return nil, name, reason("不支持带加密或伪装的 QUIC 传输")
		}
		ts = transportSpec{kind: C.V2RayTransportTypeQUIC}
	default:
		return nil, name, reason("不支持的传输方式 " + token(network))
	}
	opts.Transport = ts.options()
	switch security := strings.ToLower(get("tls")); security {
	case "", "none":
	case "tls":
		t, err := tlsSpec{
			sni:      get("sni"),
			alpn:     splitList(get("alpn")),
			fp:       get("fp"),
			insecure: truthy(get("insecure")) || truthy(get("allowInsecure")) || truthy(get("skip-cert-verify")),
		}.options(false)
		if err != nil {
			return nil, name, err
		}
		opts.TLS = t
	default:
		return nil, name, reason("不支持的安全层 " + token(security))
	}
	return newEntry(name, model.NodeVMess, opts), name, nil
}

// xrayLinkSecurity 读 Xray 分享链接的 security / type 等参数(vless、trojan 与 uuid@host 写法的 vmess 共用)。
func xrayLinkSecurity(q params, defSecurity string) (*option.OutboundTLSOptions, *option.V2RayTransportOptions, error) {
	var tlsOpts *option.OutboundTLSOptions
	security := strings.ToLower(q.get("security"))
	if security == "" {
		security = defSecurity
	}
	spec := tlsSpec{
		sni:      q.get("sni", "peer"),
		alpn:     splitList(q.get("alpn")),
		fp:       q.get("fp"),
		insecure: q.flag("allowinsecure", "insecure"),
	}
	switch security {
	case "none":
	case "tls":
		t, err := spec.options(false)
		if err != nil {
			return nil, nil, err
		}
		tlsOpts = t
	case "reality":
		spec.reality, spec.publicKey, spec.shortID = true, q.get("pbk", "publickey"), q.get("sid", "shortid")
		t, err := spec.options(false)
		if err != nil {
			return nil, nil, err
		}
		tlsOpts = t
	default:
		return nil, nil, reason("不支持的安全层 " + token(security))
	}
	header := strings.ToLower(q.get("headertype"))
	host, path := q.get("host"), q.get("path")
	var ts transportSpec
	switch network := strings.ToLower(q.get("type")); network {
	case "", "tcp", "raw":
		if header == "http" {
			return nil, nil, reason("不支持带 HTTP 伪装的 TCP 传输")
		}
	case "ws", "websocket":
		ts = transportSpec{kind: C.V2RayTransportTypeWebsocket, host: host, path: path}
		if n, err := strconv.ParseUint(q.get("ed"), 10, 32); err == nil && n > 0 {
			ts.earlyData, ts.earlyHeader = uint32(n), earlyDataHeader
		}
	case "grpc", "gun":
		if strings.EqualFold(q.get("mode"), "multi") {
			return nil, nil, reason("不支持 gRPC 的 multi 模式")
		}
		ts = transportSpec{kind: C.V2RayTransportTypeGRPC, serviceName: q.get("servicename")}
	case "http", "h2":
		ts = transportSpec{kind: C.V2RayTransportTypeHTTP, host: host, path: path}
	case "httpupgrade":
		ts = transportSpec{kind: C.V2RayTransportTypeHTTPUpgrade, host: host, path: path}
	case "quic":
		if s := strings.ToLower(q.get("quicsecurity")); s != "" && s != "none" || header != "" && header != "none" {
			return nil, nil, reason("不支持带加密或伪装的 QUIC 传输")
		}
		ts = transportSpec{kind: C.V2RayTransportTypeQUIC}
	default:
		return nil, nil, reason("不支持的传输方式 " + token(network))
	}
	return tlsOpts, ts.options(), nil
}

// ---- VLESS / Trojan ----------------------------------------------------------

func readVLESSLink(line string) (*Entry, string, error) {
	lp, err := splitLink(line)
	if err != nil {
		return nil, "", err
	}
	server, port, err := linkServer(lp, 0)
	if err != nil {
		return nil, lp.name, err
	}
	q := lp.query
	if enc := strings.ToLower(q.get("encryption")); enc != "" && enc != "none" {
		return nil, lp.name, reason("不支持 VLESS 加密（encryption 不是 none）")
	}
	opts := &option.VLESSOutboundOptions{
		ServerOptions: option.ServerOptions{Server: server, ServerPort: port},
		UUID:          lp.user(),
	}
	if opts.Flow, err = vlessFlow(q.get("flow")); err != nil {
		return nil, lp.name, err
	}
	if strings.EqualFold(q.get("packetencoding"), "packetaddr") {
		pe := "packetaddr"
		opts.PacketEncoding = &pe
	}
	if opts.TLS, opts.Transport, err = xrayLinkSecurity(q, "none"); err != nil {
		return nil, lp.name, err
	}
	return newEntry(lp.name, model.NodeVLESS, opts), lp.name, nil
}

// vlessFlow 只认 xtls-rprx-vision(udp443 变体只是客户端放行 UDP 443,内核按 vision 处理)。
func vlessFlow(s string) (string, error) {
	switch f := strings.ToLower(strings.TrimSpace(s)); f {
	case "", "none":
		return "", nil
	case flowVision, flowVision + "-udp443":
		return flowVision, nil
	default:
		return "", reason("不支持的流控 " + token(f))
	}
}

func readTrojanLink(line string) (*Entry, string, error) {
	lp, err := splitLink(line)
	if err != nil {
		return nil, "", err
	}
	server, port, err := linkServer(lp, 443)
	if err != nil {
		return nil, lp.name, err
	}
	q := lp.query
	if enc := strings.ToLower(q.get("encryption")); q.get("plugin") != "" || enc != "" && enc != "none" {
		return nil, lp.name, reason("不支持 Trojan-Go 的插件或加密层")
	}
	opts := &option.TrojanOutboundOptions{
		ServerOptions: option.ServerOptions{Server: server, ServerPort: port},
		Password:      lp.user(),
	}
	if opts.TLS, opts.Transport, err = xrayLinkSecurity(q, "tls"); err != nil {
		return nil, lp.name, err
	}
	return newEntry(lp.name, model.NodeTrojan, opts), lp.name, nil
}

// ---- Hysteria / Hysteria2 / TUIC / AnyTLS ------------------------------------

func readHysteriaLink(line string) (*Entry, string, error) {
	lp, err := splitLink(line)
	if err != nil {
		return nil, "", err
	}
	server, port, err := linkServer(lp, 0)
	if err != nil {
		return nil, lp.name, err
	}
	q := lp.query
	if p := strings.ToLower(q.get("protocol")); p != "" && p != "udp" {
		return nil, lp.name, reason("不支持 Hysteria 的 " + token(p) + " 协议")
	}
	up, okUp := parseMbps(q.get("upmbps", "up"))
	down, okDown := parseMbps(q.get("downmbps", "down"))
	if !okUp || !okDown {
		return nil, lp.name, reason("Hysteria 缺少上下行带宽")
	}
	obfs := q.get("obfsparam")
	if o := q.get("obfs"); obfs == "" && o != "" && !strings.EqualFold(o, "xplus") {
		obfs = o
	}
	tlsOpts, err := tlsSpec{
		sni:      q.get("peer", "sni"),
		insecure: q.flag("insecure", "allowinsecure"),
		alpn:     splitList(q.get("alpn")),
	}.options(true)
	if err != nil {
		return nil, lp.name, err
	}
	opts := &option.HysteriaOutboundOptions{
		ServerOptions:               option.ServerOptions{Server: server, ServerPort: port},
		UpMbps:                      up,
		DownMbps:                    down,
		Obfs:                        obfs,
		AuthString:                  q.get("auth", "auth_str"),
		OutboundTLSOptionsContainer: option.OutboundTLSOptionsContainer{TLS: tlsOpts},
	}
	if mp := q.get("mport"); mp != "" {
		rs, ok := parsePortRanges(mp)
		if !ok {
			return nil, lp.name, reason("端口跳跃范围无效")
		}
		opts.ServerPorts = kernelPorts(rs)
	}
	return newEntry(lp.name, model.NodeHysteria, opts), lp.name, nil
}

func readHysteria2Link(line string) (*Entry, string, error) {
	lp, err := splitLink(line)
	if err != nil {
		return nil, "", err
	}
	q := lp.query
	var hop []portRange
	if strings.ContainsAny(lp.port, ",-") {
		rs, ok := parsePortRanges(lp.port)
		if !ok {
			return nil, lp.name, reason("端口无效")
		}
		hop = rs
		lp.port = strconv.Itoa(int(rs[0].from))
	}
	server, port, err := linkServer(lp, 443)
	if err != nil {
		return nil, lp.name, err
	}
	if mp := q.get("mport"); mp != "" {
		rs, ok := parsePortRanges(mp)
		if !ok {
			return nil, lp.name, reason("端口跳跃范围无效")
		}
		hop = append(hop, rs...)
	}
	password := lp.user()
	if password == "" {
		password = q.get("auth", "password")
	}
	tlsOpts, err := tlsSpec{
		sni:      q.get("sni", "peer"),
		insecure: q.flag("insecure", "allowinsecure"),
	}.options(true)
	if err != nil {
		return nil, lp.name, err
	}
	opts := &option.Hysteria2OutboundOptions{
		ServerOptions:               option.ServerOptions{Server: server, ServerPort: port},
		Password:                    password,
		OutboundTLSOptionsContainer: option.OutboundTLSOptionsContainer{TLS: tlsOpts},
	}
	if len(hop) > 0 {
		opts.ServerPorts = kernelPorts(hop)
	}
	switch obfs := strings.ToLower(q.get("obfs")); obfs {
	case "", "none":
	case C.Hysteria2ObfsTypeSalamander:
		opts.Obfs = &option.Hysteria2Obfs{Type: obfs, Password: q.get("obfs-password", "obfs_password", "obfspassword")}
	default:
		return nil, lp.name, reason("不支持的混淆方式 " + token(obfs))
	}
	return newEntry(lp.name, model.NodeHysteria2, opts), lp.name, nil
}

func readTUICLink(line string) (*Entry, string, error) {
	lp, err := splitLink(line)
	if err != nil {
		return nil, "", err
	}
	server, port, err := linkServer(lp, 0)
	if err != nil {
		return nil, lp.name, err
	}
	q := lp.query
	// v5 的 userinfo 是 uuid:password;只有一段(token)或标明 version=4 的是 v4。
	uuid, password, hasPass := lp.userPass()
	if !hasPass && q.any("password") {
		password, hasPass = q.get("password"), true
	}
	if q.get("version") == "4" || q.any("token") || !hasPass {
		return nil, lp.name, reason("不支持 TUIC v4（token 认证）")
	}
	tlsOpts, err := tlsSpec{
		sni:        q.get("sni", "peer"),
		insecure:   q.flag("allow_insecure", "allowinsecure", "insecure"),
		alpn:       splitList(q.get("alpn")),
		disableSNI: q.flag("disable_sni", "disable-sni"),
	}.options(true)
	if err != nil {
		return nil, lp.name, err
	}
	opts := &option.TUICOutboundOptions{
		ServerOptions:               option.ServerOptions{Server: server, ServerPort: port},
		UUID:                        strings.TrimSpace(uuid),
		Password:                    password,
		CongestionControl:           strings.ToLower(q.get("congestion_control", "congestion-control", "congestioncontrol")),
		UDPRelayMode:                strings.ToLower(q.get("udp_relay_mode", "udp-relay-mode", "udprelaymode")),
		ZeroRTTHandshake:            q.flag("reduce_rtt", "reduce-rtt", "zero_rtt_handshake"),
		OutboundTLSOptionsContainer: option.OutboundTLSOptionsContainer{TLS: tlsOpts},
	}
	return newEntry(lp.name, model.NodeTUIC, opts), lp.name, nil
}

func readAnyTLSLink(line string) (*Entry, string, error) {
	lp, err := splitLink(line)
	if err != nil {
		return nil, "", err
	}
	server, port, err := linkServer(lp, 443)
	if err != nil {
		return nil, lp.name, err
	}
	q := lp.query
	password := lp.user()
	if password == "" {
		password = q.get("password")
	}
	tlsOpts, err := tlsSpec{
		sni:      q.get("sni", "peer"),
		insecure: q.flag("insecure", "allowinsecure"),
		alpn:     splitList(q.get("alpn")),
		fp:       q.get("fp"),
	}.options(false)
	if err != nil {
		return nil, lp.name, err
	}
	opts := &option.AnyTLSOutboundOptions{
		ServerOptions:               option.ServerOptions{Server: server, ServerPort: port},
		Password:                    password,
		OutboundTLSOptionsContainer: option.OutboundTLSOptionsContainer{TLS: tlsOpts},
	}
	return newEntry(lp.name, model.NodeAnyTLS, opts), lp.name, nil
}

// ---- WireGuard ---------------------------------------------------------------

// amneziaKeys AmneziaWG 的扩展参数;内核不支持。
var amneziaKeys = []string{"jc", "jmin", "jmax", "s1", "s2", "s3", "s4", "h1", "h2", "h3", "h4", "i1", "i2", "i3", "i4", "i5"}

func readWireGuardLink(line string) (*Entry, string, error) {
	lp, err := splitLink(line)
	if err != nil {
		return nil, "", err
	}
	server, port, err := linkServer(lp, 0)
	if err != nil {
		return nil, lp.name, err
	}
	q := lp.query
	if q.any(amneziaKeys...) {
		return nil, lp.name, reason("不支持 AmneziaWG 参数")
	}
	private := lp.user()
	if private == "" {
		private = q.get("privatekey", "private_key", "secretkey")
	}
	opts, err := wireGuardOptions(wgSpec{
		privateKey: private,
		address:    splitList(q.get("address", "ip", "local_address")),
		mtu:        q.get("mtu"),
		peers: []wgPeerSpec{{
			server:       server,
			port:         port,
			publicKey:    q.get("publickey", "public_key", "peer_public_key"),
			preSharedKey: q.get("presharedkey", "pre_shared_key", "psk"),
			allowedIPs:   splitList(q.get("allowedips", "allowed_ips")),
			reserved:     q.get("reserved"),
			keepalive:    q.get("keepalive", "persistent_keepalive", "persistentkeepalive"),
		}},
	})
	if err != nil {
		return nil, lp.name, err
	}
	return newEntry(lp.name, model.NodeWireGuard, opts), lp.name, nil
}

// wgSpec 各格式读出的 WireGuard 参数(字符串形态),统一换算。
type wgSpec struct {
	privateKey string
	address    []string
	mtu        string
	peers      []wgPeerSpec
}

type wgPeerSpec struct {
	server       string
	port         uint16
	publicKey    string
	preSharedKey string
	allowedIPs   []string
	reserved     string
	reservedList []string
	keepalive    string
}

var defaultAllowedIPs = []string{"0.0.0.0/0", "::/0"}

func wireGuardOptions(s wgSpec) (*option.WireGuardEndpointOptions, error) {
	private, ok := wgKey(s.privateKey)
	if !ok {
		return nil, reason("WireGuard 私钥格式有误")
	}
	opts := &option.WireGuardEndpointOptions{PrivateKey: private}
	for _, a := range s.address {
		p, ok := parsePrefix(a)
		if !ok {
			return nil, reason("WireGuard 本机地址无效")
		}
		opts.Address = append(opts.Address, p)
	}
	if len(opts.Address) == 0 {
		return nil, reason("WireGuard 缺少本机地址")
	}
	if m := strings.TrimSpace(s.mtu); m != "" {
		n, err := strconv.ParseUint(m, 10, 16)
		if err != nil {
			return nil, reason("WireGuard MTU 无效")
		}
		opts.MTU = uint32(n)
	}
	for _, ps := range s.peers {
		if err := checkServer(ps.server, ps.port); err != nil {
			return nil, err
		}
		peer := option.WireGuardPeer{Address: ps.server, Port: ps.port}
		if peer.PublicKey, ok = wgKey(ps.publicKey); !ok {
			return nil, reason("WireGuard 公钥格式有误")
		}
		if strings.TrimSpace(ps.preSharedKey) != "" {
			if peer.PreSharedKey, ok = wgKey(ps.preSharedKey); !ok {
				return nil, reason("WireGuard 预共享密钥格式有误")
			}
		}
		allowed := ps.allowedIPs
		if len(allowed) == 0 {
			allowed = defaultAllowedIPs
		}
		for _, a := range allowed {
			p, ok := parsePrefix(a)
			if !ok {
				return nil, reason("WireGuard allowed ips 无效")
			}
			peer.AllowedIPs = append(peer.AllowedIPs, p)
		}
		var err error
		if ps.reservedList != nil {
			peer.Reserved, err = reservedBytes(ps.reservedList)
		} else if ps.reserved != "" {
			peer.Reserved, err = parseReserved(ps.reserved)
		}
		if err != nil {
			return nil, err
		}
		if k := strings.TrimSpace(ps.keepalive); k != "" {
			n, err := strconv.ParseUint(k, 10, 16)
			if err != nil {
				return nil, reason("WireGuard keepalive 无效")
			}
			peer.PersistentKeepaliveInterval = uint16(n)
		}
		opts.Peers = append(opts.Peers, peer)
	}
	return opts, nil
}

// parsePrefix 读地址或地址前缀;单个地址按 /32 或 /128。
func parsePrefix(s string) (netip.Prefix, bool) {
	s = strings.TrimSpace(s)
	if strings.IndexByte(s, '/') >= 0 {
		p, err := netip.ParsePrefix(s)
		return p, err == nil
	}
	a, err := netip.ParseAddr(strings.Trim(s, "[]"))
	if err != nil || a.Zone() != "" {
		return netip.Prefix{}, false
	}
	return netip.PrefixFrom(a, a.BitLen()), true
}

// parseReserved 读 "1,2,3" 或 base64 写法的 3 字节 reserved。
func parseReserved(s string) ([]uint8, error) {
	s = strings.TrimSpace(s)
	if strings.IndexByte(s, ',') >= 0 {
		return reservedBytes(strings.Split(s, ","))
	}
	if b, ok := decodeBase64Bytes(s); ok && len(b) == 3 {
		return b, nil
	}
	return nil, reason("WireGuard reserved 格式有误")
}

func reservedBytes(parts []string) ([]uint8, error) {
	if len(parts) != 3 {
		return nil, reason("WireGuard reserved 应为 3 个字节")
	}
	out := make([]uint8, 3)
	for i, p := range parts {
		n, err := strconv.ParseUint(strings.TrimSpace(p), 10, 8)
		if err != nil {
			return nil, reason("WireGuard reserved 格式有误")
		}
		out[i] = uint8(n)
	}
	return out, nil
}

// ---- SOCKS / HTTP / SSH ------------------------------------------------------

func readSOCKSLink(line string) (*Entry, string, error) {
	lp, err := splitLink(line)
	if err != nil {
		return nil, "", err
	}
	server, port, err := linkServer(lp, 1080)
	if err != nil {
		return nil, lp.name, err
	}
	opts := &option.SOCKSOutboundOptions{ServerOptions: option.ServerOptions{Server: server, ServerPort: port}}
	if lp.hasUser {
		if strings.IndexByte(lp.rawUser, ':') >= 0 {
			opts.Username, opts.Password, _ = lp.userPass()
		} else if dec, ok := decodeBase64Text(lp.user()); ok && strings.Contains(dec, ":") {
			opts.Username, opts.Password, _ = strings.Cut(dec, ":")
		} else {
			opts.Username = lp.user()
		}
	}
	return newEntry(lp.name, model.NodeSOCKS, opts), lp.name, nil
}

// readHTTPLink http / https 链接只有带用户名密码或 #名字、且没有路径(或路径只是 /)时才算节点。
func readHTTPLink(line string) (*Entry, string, error) {
	lp, err := splitLink(line)
	if err != nil || !(lp.hasUser || lp.name != "") || lp.path != "" && lp.path != "/" ||
		strings.IndexByte(lp.rawUser, '/') >= 0 {
		return nil, "", errNotNode
	}
	secure := lp.scheme == "https"
	defPort := uint16(80)
	if secure {
		defPort = 443
	}
	server, port, err := linkServer(lp, defPort)
	if err != nil {
		return nil, lp.name, err
	}
	opts := &option.HTTPOutboundOptions{ServerOptions: option.ServerOptions{Server: server, ServerPort: port}}
	if lp.hasUser {
		opts.Username, opts.Password, _ = lp.userPass()
	}
	if secure {
		t, err := tlsSpec{sni: lp.query.get("sni", "peer"), insecure: lp.query.flag("insecure", "allowinsecure")}.options(false)
		if err != nil {
			return nil, lp.name, err
		}
		opts.TLS = t
	}
	return newEntry(lp.name, model.NodeHTTP, opts), lp.name, nil
}

func readSSHLink(line string) (*Entry, string, error) {
	lp, err := splitLink(line)
	if err != nil {
		return nil, "", err
	}
	server, port, err := linkServer(lp, 22)
	if err != nil {
		return nil, lp.name, err
	}
	user, pass, _ := lp.userPass()
	if user == "" {
		return nil, lp.name, reason("SSH 缺少用户名")
	}
	opts := &option.SSHOutboundOptions{
		ServerOptions: option.ServerOptions{Server: server, ServerPort: port},
		User:          user,
		Password:      pass,
	}
	return newEntry(lp.name, model.NodeSSH, opts), lp.name, nil
}

// ---- 带宽 --------------------------------------------------------------------

// parseMbps 读带宽:纯数字按 Mbps;也认 "100 Mbps"、"1 Gbps"、"10 MBps"(B 为字节)等写法。
func parseMbps(s string) (int, bool) {
	s = strings.TrimSpace(s)
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i == 0 || i > 9 {
		return 0, false
	}
	n, _ := strconv.Atoi(s[:i])
	if n <= 0 {
		return 0, false
	}
	unit := strings.TrimSpace(s[i:])
	if unit == "" {
		return n, true
	}
	scale := 1.0
	switch unit[0] {
	case 'k', 'K':
		scale, unit = 1e-3, unit[1:]
	case 'm', 'M':
		unit = unit[1:]
	case 'g', 'G':
		scale, unit = 1e3, unit[1:]
	case 't', 'T':
		scale, unit = 1e6, unit[1:]
	default:
		scale = 1e-6
	}
	switch unit {
	case "", "b", "bps", "bit", "bit/s", "b/s":
	case "B", "Bps", "B/s":
		scale *= 8
	default:
		return 0, false
	}
	v := float64(n) * scale
	if v > maxMbps {
		return 0, false
	}
	m := int(v)
	if float64(m) < v {
		m++
	}
	return max(m, 1), true
}

// mbpsOf 内核 hysteria 带宽(up_mbps 或 up)换算成 Mbps。
func mbpsOf(mbps int, bytesPerSecond uint64) int {
	if mbps > 0 {
		return mbps
	}
	if bytesPerSecond == 0 {
		return 0
	}
	v := (bytesPerSecond*8 + 999999) / 1000000
	return int(max(v, 1))
}
