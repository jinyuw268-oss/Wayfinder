package format

import (
	"encoding/base64"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing/common/json/badoption"
	"go.yaml.in/yaml/v3"

	"wayfinder/internal/model"
)

// Clash / Mihomo YAML 按 yaml.Node 读取:标量一律取原文(Value),
// 避免 0123、1e5、yes 之类的密码或名字被当成数字或布尔值改写。

var yamlLineRE = regexp.MustCompile(`line (\d+)`)

var errClashTooComplex = errors.New("Clash 配置过于复杂（别名或合并键展开过多）")

// parseYAML 读成节点树;第三方库在异常输入上的 panic 也按格式错误处理。
func parseYAML(text string) (doc *yaml.Node, err error) {
	defer func() {
		if recover() != nil {
			doc, err = nil, errors.New("yaml")
		}
	}()
	var n yaml.Node
	if err := yaml.Unmarshal([]byte(text), &n); err != nil {
		return nil, err
	}
	return &n, nil
}

func readClash(text string) (Result, error) {
	root, err := parseYAML(text)
	if err != nil {
		if m := yamlLineRE.FindStringSubmatch(err.Error()); m != nil {
			return Result{}, fmt.Errorf("内容是 Clash 配置但 YAML 格式有误（第 %s 行附近）", m[1])
		}
		return Result{}, errors.New("内容是 Clash 配置但 YAML 格式有误")
	}
	if root.Kind == yaml.DocumentNode && len(root.Content) > 0 {
		root = root.Content[0]
	}
	// 别名与合并键会让同一段内容被反复展开,用与内容长度成正比的工作量预算保证线性时间。
	doc := &yamlDoc{budget: 4*len(text) + 1<<16}
	top := doc.mapping(root)
	if !top.ok() {
		return Result{}, errors.New("Clash 配置的顶层不是键值表")
	}
	res := Result{Kind: KindClash}
	proxies := top.node("proxies")
	if proxies == nil || proxies.Kind == yaml.ScalarNode && proxies.Tag == "!!null" {
		return res, nil
	}
	if proxies.Kind != yaml.SequenceNode {
		return Result{}, errors.New("Clash 配置里的 proxies 不是列表")
	}
	for _, n := range proxies.Content {
		if !doc.spend(1) {
			break
		}
		m := doc.mapping(n)
		if !m.ok() {
			res.Items = append(res.Items, Item{Reason: "节点格式有误"})
			continue
		}
		rawType := m.str("type")
		typ := strings.ToLower(rawType)
		name := cleanName(m.str("name"))
		switch typ {
		case "direct", "dns", "reject", "reject-drop", "pass", "compatible":
			continue
		}
		e, err := readClashProxy(typ, name, m)
		if err == nil {
			err = checkEntry(e)
		}
		if err != nil {
			res.Items = append(res.Items, Item{Name: name, Type: rawType, Reason: reasonText(err)})
			continue
		}
		res.Items = append(res.Items, Item{Entry: e, Name: e.Name, Type: rawType})
	}
	if doc.exhausted {
		return Result{}, errClashTooComplex
	}
	return res, nil
}

// ---- yaml.Node 取值 ----------------------------------------------------------

// yamlDoc 一次读取共用的状态。
type yamlDoc struct {
	budget    int
	exhausted bool
}

// spend 消耗工作量预算;用完后一切取值都按空处理,读取结束时整段报错。
func (d *yamlDoc) spend(n int) bool {
	if d.exhausted {
		return false
	}
	d.budget -= n
	if d.budget < 0 {
		d.exhausted = true
		return false
	}
	return true
}

// ymapping 一个映射节点的键表。零值表示没有这个映射。
type ymapping struct {
	doc  *yamlDoc
	keys map[string]*yaml.Node
}

func (m ymapping) ok() bool { return m.keys != nil }

func (m ymapping) node(key string) *yaml.Node { return m.keys[key] }

// resolve 跟随别名(最多 16 层)。
func resolve(n *yaml.Node) *yaml.Node {
	for i := 0; n != nil && n.Kind == yaml.AliasNode && i < 16; i++ {
		n = n.Alias
	}
	if n != nil && n.Kind == yaml.AliasNode {
		return nil
	}
	return n
}

// mapping 把映射节点转成键表;支持 <<: 合并键(显式写出的键优先,多个来源时靠前的优先)。
func (d *yamlDoc) mapping(n *yaml.Node) ymapping { return d.mappingDepth(n, 0) }

func (d *yamlDoc) mappingDepth(n *yaml.Node, depth int) ymapping {
	n = resolve(n)
	if n == nil || n.Kind != yaml.MappingNode || depth > 8 || !d.spend(len(n.Content)/2+1) {
		return ymapping{doc: d}
	}
	keys := make(map[string]*yaml.Node, len(n.Content)/2)
	var merges []*yaml.Node
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], resolve(n.Content[i+1])
		if k.Kind != yaml.ScalarNode || v == nil {
			continue
		}
		if k.Value == "<<" && k.Tag == "!!merge" {
			merges = append(merges, v)
			continue
		}
		if _, dup := keys[k.Value]; !dup {
			keys[k.Value] = v
		}
	}
	for _, mg := range merges {
		sources := []*yaml.Node{mg}
		if mg.Kind == yaml.SequenceNode {
			sources = mg.Content
		}
		if !d.spend(len(sources)) {
			break
		}
		for _, src := range sources {
			for k, v := range d.mappingDepth(src, depth+1).keys {
				if _, ok := keys[k]; !ok {
					keys[k] = v
				}
			}
		}
	}
	return ymapping{doc: d, keys: keys}
}

// str 依次取第一个非空的标量原文(去两端空白)。
func (m ymapping) str(keys ...string) string {
	for _, k := range keys {
		if n := m.keys[k]; n != nil && n.Kind == yaml.ScalarNode && n.Tag != "!!null" {
			if v := strings.TrimSpace(n.Value); v != "" {
				return v
			}
		}
	}
	return ""
}

// raw 取标量原文(不去空白,用于密码)。
func (m ymapping) raw(key string) string {
	if n := m.keys[key]; n != nil && n.Kind == yaml.ScalarNode && n.Tag != "!!null" {
		return n.Value
	}
	return ""
}

// boolean 读布尔值;第二个返回值表示是否写了。
func (m ymapping) boolean(key string) (bool, bool) {
	switch strings.ToLower(m.str(key)) {
	case "true", "yes", "on", "1":
		return true, true
	case "false", "no", "off", "0":
		return false, true
	}
	return false, false
}

func (m ymapping) flag(key string) bool {
	v, _ := m.boolean(key)
	return v
}

// num 读非负整数;没写为 0,写了但不是整数时报错。
func (m ymapping) num(key string) (int, error) {
	s := m.str(key)
	if s == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 {
		return 0, reason(key + " 不是有效的数字")
	}
	return n, nil
}

// list 读字符串列表(也接受逗号分隔的单个字符串)。
func (m ymapping) list(key string) []string {
	n := m.keys[key]
	if n == nil {
		return nil
	}
	if n.Kind == yaml.ScalarNode {
		if n.Tag == "!!null" {
			return nil
		}
		return splitList(n.Value)
	}
	if n.Kind != yaml.SequenceNode || m.doc == nil || !m.doc.spend(len(n.Content)) {
		return nil
	}
	var out []string
	for _, c := range n.Content {
		if c = resolve(c); c != nil && c.Kind == yaml.ScalarNode {
			if v := strings.TrimSpace(c.Value); v != "" {
				out = append(out, v)
			}
		}
	}
	return out
}

func (m ymapping) sub(key string) ymapping {
	if m.doc == nil {
		return ymapping{}
	}
	return m.doc.mapping(m.keys[key])
}

// strings 把子映射读成字符串表(请求头等)。
func (m ymapping) strings() map[string]string {
	if len(m.keys) == 0 {
		return nil
	}
	out := map[string]string{}
	for k, n := range m.keys {
		if n.Kind == yaml.ScalarNode {
			out[k] = strings.TrimSpace(n.Value)
		} else if n.Kind == yaml.SequenceNode && len(n.Content) > 0 {
			if c := resolve(n.Content[0]); c != nil && c.Kind == yaml.ScalarNode {
				out[k] = strings.TrimSpace(c.Value)
			}
		}
	}
	return out
}

// hostHeader 取请求头里的 Host(名字不分大小写;有多种写法时按名字排序取第一个,保证结果确定)。
func hostHeader(h map[string]string) string {
	var keys []string
	for k := range h {
		if strings.EqualFold(k, "host") {
			keys = append(keys, k)
		}
	}
	if len(keys) == 0 {
		return ""
	}
	slices.Sort(keys)
	return h[keys[0]]
}

// ---- 各类型 ------------------------------------------------------------------

func clashServer(m ymapping) (option.ServerOptions, error) {
	server := strings.Trim(m.str("server"), "[]")
	if server == "" {
		return option.ServerOptions{}, reason("缺少服务器地址")
	}
	ps := m.str("port")
	if ps == "" {
		return option.ServerOptions{}, reason("缺少端口")
	}
	port, ok := parsePort(ps)
	if !ok {
		return option.ServerOptions{}, reason("端口无效")
	}
	if !validHost(server) {
		return option.ServerOptions{}, reason("服务器地址无效")
	}
	return option.ServerOptions{Server: server, ServerPort: port}, nil
}

// clashNetwork 显式写了 udp: false 时只走 TCP。
func clashNetwork(m ymapping) option.NetworkList {
	if v, ok := m.boolean("udp"); ok && !v {
		return tcpOnly
	}
	return ""
}

func clashTLS(m ymapping, sniKeys ...string) tlsSpec {
	t := tlsSpec{
		sni:      m.str(sniKeys...),
		insecure: m.flag("skip-cert-verify"),
		alpn:     m.list("alpn"),
		fp:       m.str("client-fingerprint"),
	}
	if r := m.sub("reality-opts"); r.ok() {
		t.reality, t.publicKey, t.shortID = true, r.str("public-key"), r.str("short-id")
	}
	return t
}

func clashTransport(m ymapping) (*option.V2RayTransportOptions, error) {
	switch network := strings.ToLower(m.str("network")); network {
	case "", "tcp":
		return nil, nil
	case "ws", "httpupgrade":
		o := m.sub("ws-opts")
		headers := o.sub("headers").strings()
		ts := transportSpec{kind: C.V2RayTransportTypeWebsocket, path: o.str("path"), host: hostHeader(headers), headers: headers}
		if network == "httpupgrade" || o.flag("v2ray-http-upgrade") {
			ts.kind = C.V2RayTransportTypeHTTPUpgrade
		} else {
			ed, err := o.num("max-early-data")
			if err != nil {
				return nil, err
			}
			if ed > 0 {
				ts.earlyData, ts.earlyHeader = uint32(min(ed, 1<<30)), o.str("early-data-header-name")
			}
		}
		return ts.options(), nil
	case "h2":
		o := m.sub("h2-opts")
		return transportSpec{kind: C.V2RayTransportTypeHTTP, host: strings.Join(o.list("host"), ","), path: o.str("path")}.options(), nil
	case "grpc":
		o := m.sub("grpc-opts")
		return transportSpec{kind: C.V2RayTransportTypeGRPC, serviceName: o.str("grpc-service-name")}.options(), nil
	case "http":
		return nil, reason("不支持 HTTP 伪装传输（network: http）")
	default:
		return nil, reason("不支持的传输方式 " + token(network))
	}
}

func clashMux(m ymapping) (*option.OutboundMultiplexOptions, error) {
	s := m.sub("smux")
	if !s.ok() || !s.flag("enabled") {
		return nil, nil
	}
	mux := &option.OutboundMultiplexOptions{Enabled: true, Protocol: strings.ToLower(s.str("protocol")), Padding: s.flag("padding")}
	var err error
	if mux.MaxConnections, err = s.num("max-connections"); err != nil {
		return nil, err
	}
	if mux.MinStreams, err = s.num("min-streams"); err != nil {
		return nil, err
	}
	if mux.MaxStreams, err = s.num("max-streams"); err != nil {
		return nil, err
	}
	if b := s.sub("brutal-opts"); b.ok() && b.flag("enabled") {
		up, ok1 := parseMbps(b.str("up"))
		down, ok2 := parseMbps(b.str("down"))
		if !ok1 || !ok2 {
			return nil, reason("多路复用 brutal 缺少上下行带宽")
		}
		mux.Brutal = &option.BrutalOptions{Enabled: true, UpMbps: up, DownMbps: down}
	}
	return mux, nil
}

// seconds 读整数(单位为 unit),也接受 "30s" 这样的时长写法。
func (m ymapping) seconds(key string, unit time.Duration) (badoption.Duration, error) {
	s := m.str(key)
	if s == "" {
		return 0, nil
	}
	if n, err := strconv.Atoi(s); err == nil && n >= 0 {
		if int64(n) > int64(24*time.Hour/unit) {
			return 0, reason(key + " 不是有效的时长")
		}
		return badoption.Duration(time.Duration(n) * unit), nil
	}
	d, err := time.ParseDuration(s)
	if err != nil || d < 0 {
		return 0, reason(key + " 不是有效的时长")
	}
	return badoption.Duration(d), nil
}

func readClashProxy(typ, name string, m ymapping) (*Entry, error) {
	switch typ {
	case "ss", "shadowsocks":
		return clashSS(name, m)
	case "vmess":
		return clashVMess(name, m)
	case "vless":
		return clashVLESS(name, m)
	case "trojan":
		return clashTrojan(name, m)
	case "hysteria":
		return clashHysteria(name, m)
	case "hysteria2", "hy2":
		return clashHysteria2(name, m)
	case "tuic":
		return clashTUIC(name, m)
	case "anytls":
		return clashAnyTLS(name, m)
	case "wireguard", "wg":
		return clashWireGuard(name, m)
	case "socks5", "socks":
		return clashSOCKS(name, m)
	case "http":
		return clashHTTP(name, m)
	case "ssh":
		return clashSSH(name, m)
	case "":
		return nil, reason("缺少节点类型")
	}
	return nil, reason("不支持的类型 " + token(typ))
}

func clashSS(name string, m ymapping) (*Entry, error) {
	so, err := clashServer(m)
	if err != nil {
		return nil, err
	}
	opts := &option.ShadowsocksOutboundOptions{
		ServerOptions: so,
		Method:        normalizeSSMethod(m.str("cipher")),
		Password:      m.raw("password"),
		Network:       clashNetwork(m),
	}
	switch plugin := strings.ToLower(m.str("plugin")); plugin {
	case "":
	case "obfs", "obfs-local", "simple-obfs":
		po := m.sub("plugin-opts")
		p := ssPlugin{name: "obfs-local", mode: strings.ToLower(po.str("mode")), host: po.str("host")}
		if p.mode == "" {
			p.mode = "http"
		}
		if p.mode != "http" && p.mode != "tls" {
			return nil, reason("不支持的 obfs 模式 " + token(p.mode))
		}
		opts.Plugin, opts.PluginOptions = p.name, p.options()
	case "v2ray-plugin":
		po := m.sub("plugin-opts")
		if po.flag("v2ray-http-upgrade") {
			return nil, reason("不支持 v2ray-plugin 的 HTTPUpgrade 模式")
		}
		p := ssPlugin{name: "v2ray-plugin", mode: strings.ToLower(po.str("mode")), host: po.str("host"), path: po.str("path"), tls: po.flag("tls")}
		if p.mode == "" {
			p.mode = "websocket"
		}
		if p.mode != "websocket" && p.mode != "quic" {
			return nil, reason("不支持的 v2ray-plugin 模式 " + token(p.mode))
		}
		// Clash 里 mux 缺省为关闭,内核缺省为开启。
		p.muxOff = !po.flag("mux")
		opts.Plugin, opts.PluginOptions = p.name, p.options()
	case "shadow-tls":
		return nil, reason("不支持 shadow-tls 插件（需要另一个出站配合）")
	default:
		return nil, reason("不支持的 Shadowsocks 插件 " + token(plugin))
	}
	if m.flag("udp-over-tcp") {
		v, err := m.num("udp-over-tcp-version")
		if err != nil {
			return nil, err
		}
		if v == 0 {
			v = 1 // Clash 缺省为第 1 版
		}
		if v != 1 && v != 2 {
			return nil, reason("udp-over-tcp-version 无效")
		}
		opts.UDPOverTCP = &option.UDPOverTCPOptions{Enabled: true, Version: uint8(v)}
		normalizeUoT(opts.UDPOverTCP)
	}
	if opts.Multiplex, err = clashMux(m); err != nil {
		return nil, err
	}
	return newEntry(name, model.NodeShadowsocks, opts), nil
}

func clashVMess(name string, m ymapping) (*Entry, error) {
	so, err := clashServer(m)
	if err != nil {
		return nil, err
	}
	aid, err := m.num("alterId")
	if err != nil {
		return nil, err
	}
	opts := &option.VMessOutboundOptions{
		ServerOptions:       so,
		UUID:                m.str("uuid"),
		Security:            strings.ToLower(m.str("cipher")),
		AlterId:             aid,
		GlobalPadding:       m.flag("global-padding"),
		AuthenticatedLength: m.flag("authenticated-length"),
		Network:             clashNetwork(m),
		PacketEncoding:      strings.ToLower(m.str("packet-encoding")),
	}
	if opts.Security == "" {
		opts.Security = "auto"
	}
	if m.flag("tls") {
		if opts.TLS, err = clashTLS(m, "servername", "sni").options(false); err != nil {
			return nil, err
		}
	}
	if opts.Transport, err = clashTransport(m); err != nil {
		return nil, err
	}
	if opts.Multiplex, err = clashMux(m); err != nil {
		return nil, err
	}
	return newEntry(name, model.NodeVMess, opts), nil
}

func clashVLESS(name string, m ymapping) (*Entry, error) {
	so, err := clashServer(m)
	if err != nil {
		return nil, err
	}
	if enc := strings.ToLower(m.str("encryption")); enc != "" && enc != "none" {
		return nil, reason("不支持 VLESS 加密（encryption 不是 none）")
	}
	opts := &option.VLESSOutboundOptions{ServerOptions: so, UUID: m.str("uuid"), Network: clashNetwork(m)}
	if opts.Flow, err = vlessFlow(m.str("flow")); err != nil {
		return nil, err
	}
	if strings.EqualFold(m.str("packet-encoding"), "packetaddr") || m.flag("packet-addr") {
		pe := "packetaddr"
		opts.PacketEncoding = &pe
	}
	if m.flag("tls") || m.sub("reality-opts").ok() {
		if opts.TLS, err = clashTLS(m, "servername", "sni").options(false); err != nil {
			return nil, err
		}
	}
	if opts.Transport, err = clashTransport(m); err != nil {
		return nil, err
	}
	if opts.Multiplex, err = clashMux(m); err != nil {
		return nil, err
	}
	return newEntry(name, model.NodeVLESS, opts), nil
}

func clashTrojan(name string, m ymapping) (*Entry, error) {
	so, err := clashServer(m)
	if err != nil {
		return nil, err
	}
	if m.sub("ss-opts").flag("enabled") {
		return nil, reason("不支持 Trojan-Go 的 Shadowsocks 加密层")
	}
	opts := &option.TrojanOutboundOptions{ServerOptions: so, Password: m.raw("password"), Network: clashNetwork(m)}
	if opts.TLS, err = clashTLS(m, "sni", "servername").options(false); err != nil {
		return nil, err
	}
	if opts.Transport, err = clashTransport(m); err != nil {
		return nil, err
	}
	if opts.Multiplex, err = clashMux(m); err != nil {
		return nil, err
	}
	return newEntry(name, model.NodeTrojan, opts), nil
}

func clashHopPorts(m ymapping) ([]string, error) {
	s := m.str("ports")
	if s == "" {
		return nil, nil
	}
	rs, ok := parsePortRanges(s)
	if !ok {
		return nil, reason("端口跳跃范围无效")
	}
	return kernelPorts(rs), nil
}

func clashHysteria(name string, m ymapping) (*Entry, error) {
	so, err := clashServer(m)
	if err != nil {
		return nil, err
	}
	if p := strings.ToLower(m.str("protocol", "obfs-protocol")); p != "" && p != "udp" {
		return nil, reason("不支持 Hysteria 的 " + token(p) + " 协议")
	}
	up, ok1 := parseMbps(m.str("up"))
	down, ok2 := parseMbps(m.str("down"))
	if !ok1 || !ok2 {
		return nil, reason("Hysteria 缺少上下行带宽")
	}
	opts := &option.HysteriaOutboundOptions{
		ServerOptions: so,
		UpMbps:        up,
		DownMbps:      down,
		Obfs:          m.raw("obfs"),
		AuthString:    m.raw("auth-str"),
	}
	if opts.AuthString == "" {
		opts.AuthString = m.raw("auth_str")
	}
	if a := m.str("auth"); a != "" && opts.AuthString == "" {
		b, err := base64.StdEncoding.DecodeString(a)
		if err != nil {
			return nil, reason("Hysteria 的 auth 不是有效的 base64")
		}
		opts.Auth = b
	}
	if opts.ServerPorts, err = clashHopPorts(m); err != nil {
		return nil, err
	}
	if opts.TLS, err = clashTLS(m, "sni", "servername").options(true); err != nil {
		return nil, err
	}
	return newEntry(name, model.NodeHysteria, opts), nil
}

func clashHysteria2(name string, m ymapping) (*Entry, error) {
	so, err := clashServer(m)
	if err != nil {
		return nil, err
	}
	opts := &option.Hysteria2OutboundOptions{ServerOptions: so, Password: m.raw("password")}
	if opts.Password == "" {
		opts.Password = m.raw("auth")
	}
	if s := m.str("up"); s != "" {
		v, ok := parseMbps(s)
		if !ok {
			return nil, reason("up 不是有效的带宽")
		}
		opts.UpMbps = v
	}
	if s := m.str("down"); s != "" {
		v, ok := parseMbps(s)
		if !ok {
			return nil, reason("down 不是有效的带宽")
		}
		opts.DownMbps = v
	}
	switch obfs := strings.ToLower(m.str("obfs")); obfs {
	case "", "none":
	case C.Hysteria2ObfsTypeSalamander:
		opts.Obfs = &option.Hysteria2Obfs{Type: obfs, Password: m.raw("obfs-password")}
	default:
		return nil, reason("不支持的混淆方式 " + token(obfs))
	}
	if opts.ServerPorts, err = clashHopPorts(m); err != nil {
		return nil, err
	}
	if opts.HopInterval, err = m.seconds("hop-interval", time.Second); err != nil {
		return nil, err
	}
	if opts.TLS, err = clashTLS(m, "sni", "servername").options(true); err != nil {
		return nil, err
	}
	return newEntry(name, model.NodeHysteria2, opts), nil
}

func clashTUIC(name string, m ymapping) (*Entry, error) {
	if m.str("token") != "" {
		return nil, reason("不支持 TUIC v4（token 认证）")
	}
	so, err := clashServer(m)
	if err != nil {
		return nil, err
	}
	ts := clashTLS(m, "sni", "servername")
	ts.disableSNI = m.flag("disable-sni")
	if ip := strings.Trim(m.str("ip"), "[]"); ip != "" {
		if !validHost(ip) {
			return nil, reason("ip 不是有效的地址")
		}
		if ts.sni == "" {
			ts.sni = so.Server
		}
		so.Server = ip
	}
	opts := &option.TUICOutboundOptions{
		ServerOptions:     so,
		UUID:              m.str("uuid"),
		Password:          m.raw("password"),
		CongestionControl: strings.ToLower(m.str("congestion-controller")),
		UDPRelayMode:      strings.ToLower(m.str("udp-relay-mode")),
		UDPOverStream:     m.flag("udp-over-stream"),
		ZeroRTTHandshake:  m.flag("reduce-rtt"),
	}
	if opts.UDPOverStream {
		opts.UDPRelayMode = ""
	}
	if opts.Heartbeat, err = m.seconds("heartbeat-interval", time.Millisecond); err != nil {
		return nil, err
	}
	if opts.TLS, err = ts.options(true); err != nil {
		return nil, err
	}
	return newEntry(name, model.NodeTUIC, opts), nil
}

func clashAnyTLS(name string, m ymapping) (*Entry, error) {
	so, err := clashServer(m)
	if err != nil {
		return nil, err
	}
	opts := &option.AnyTLSOutboundOptions{ServerOptions: so, Password: m.raw("password")}
	if opts.IdleSessionCheckInterval, err = m.seconds("idle-session-check-interval", time.Second); err != nil {
		return nil, err
	}
	if opts.IdleSessionTimeout, err = m.seconds("idle-session-timeout", time.Second); err != nil {
		return nil, err
	}
	if opts.MinIdleSession, err = m.num("min-idle-session"); err != nil {
		return nil, err
	}
	if opts.TLS, err = clashTLS(m, "sni", "servername").options(false); err != nil {
		return nil, err
	}
	return newEntry(name, model.NodeAnyTLS, opts), nil
}

func clashWireGuard(name string, m ymapping) (*Entry, error) {
	if m.sub("amnezia-wg-option").ok() {
		return nil, reason("不支持 AmneziaWG 参数")
	}
	spec := wgSpec{privateKey: m.str("private-key"), mtu: m.str("mtu")}
	for _, k := range []string{"ip", "ipv6"} {
		if a := m.str(k); a != "" {
			spec.address = append(spec.address, a)
		}
	}
	peerOf := func(p ymapping) (wgPeerSpec, error) {
		ps := wgPeerSpec{
			server:       strings.Trim(p.str("server"), "[]"),
			publicKey:    p.str("public-key"),
			preSharedKey: p.str("pre-shared-key"),
			allowedIPs:   p.list("allowed-ips"),
			keepalive:    p.str("persistent-keepalive"),
		}
		port, ok := parsePort(p.str("port"))
		if !ok {
			return ps, reason("端口无效")
		}
		ps.port = port
		if n := p.node("reserved"); n != nil {
			if n.Kind == yaml.SequenceNode {
				ps.reservedList = p.list("reserved")
				if ps.reservedList == nil {
					ps.reservedList = []string{}
				}
			} else {
				ps.reserved = p.str("reserved")
			}
		}
		return ps, nil
	}
	if peers := m.node("peers"); peers != nil && peers.Kind == yaml.SequenceNode && len(peers.Content) > 0 {
		for _, pn := range peers.Content {
			pm := m.doc.mapping(pn)
			if !pm.ok() {
				return nil, reason("WireGuard 对端格式有误")
			}
			ps, err := peerOf(pm)
			if err != nil {
				return nil, err
			}
			spec.peers = append(spec.peers, ps)
		}
	} else {
		ps, err := peerOf(m)
		if err != nil {
			return nil, err
		}
		spec.peers = []wgPeerSpec{ps}
	}
	opts, err := wireGuardOptions(spec)
	if err != nil {
		return nil, err
	}
	return newEntry(name, model.NodeWireGuard, opts), nil
}

func clashSOCKS(name string, m ymapping) (*Entry, error) {
	so, err := clashServer(m)
	if err != nil {
		return nil, err
	}
	if m.flag("tls") {
		return nil, reason("不支持 SOCKS5 over TLS")
	}
	opts := &option.SOCKSOutboundOptions{
		ServerOptions: so,
		Username:      m.raw("username"),
		Password:      m.raw("password"),
		Network:       clashNetwork(m),
	}
	return newEntry(name, model.NodeSOCKS, opts), nil
}

func clashHTTP(name string, m ymapping) (*Entry, error) {
	so, err := clashServer(m)
	if err != nil {
		return nil, err
	}
	headers := m.sub("headers").strings()
	opts := &option.HTTPOutboundOptions{
		ServerOptions: so,
		Username:      m.raw("username"),
		Password:      m.raw("password"),
		Headers:       headerMap(hostHeader(headers), headers),
	}
	if m.flag("tls") {
		if opts.TLS, err = (tlsSpec{sni: m.str("sni", "servername"), insecure: m.flag("skip-cert-verify")}).options(false); err != nil {
			return nil, err
		}
	}
	return newEntry(name, model.NodeHTTP, opts), nil
}

func clashSSH(name string, m ymapping) (*Entry, error) {
	so, err := clashServer(m)
	if err != nil {
		return nil, err
	}
	opts := &option.SSHOutboundOptions{
		ServerOptions:        so,
		User:                 m.str("username"),
		Password:             m.raw("password"),
		PrivateKeyPassphrase: m.raw("private-key-passphrase"),
		HostKey:              m.list("host-key"),
		HostKeyAlgorithms:    m.list("host-key-algorithms"),
	}
	if opts.User == "" {
		opts.User = "root"
	}
	if k := strings.TrimSpace(m.raw("private-key")); k != "" {
		if !strings.HasPrefix(k, "-----BEGIN") {
			return nil, reason("不支持私钥文件路径，请直接写私钥内容")
		}
		opts.PrivateKey = []string{k}
	}
	return newEntry(name, model.NodeSSH, opts), nil
}
