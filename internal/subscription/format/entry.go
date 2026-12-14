package format

import (
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"unicode"

	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing/common/json/badoption"

	"wayfinder/internal/model"
)

// reason 条目不能用的原因(中文,面向用户)。只由本包按固定措辞生成,不含密码、密钥、UUID 与地址。
type reason string

func (r reason) Error() string { return string(r) }

// reasonText 取条目原因;不是本包生成的错误只给笼统说法,避免把外部错误里的原文带出去。
func reasonText(err error) string {
	var r reason
	if errors.As(err, &r) {
		return string(r)
	}
	return "格式有误"
}

// token 回显内容里的短标识(协议名、传输方式、插件名等);过长或不像标识的值不回显。
func token(s string) string {
	s = strings.TrimSpace(s)
	if s == "" || len(s) > 24 {
		return "（无效值）"
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !('a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || strings.IndexByte("-_.+/", c) >= 0) {
			return "（无效值）"
		}
	}
	return s
}

// cleanName 规范节点名:控制字符换成空格,去两端空白。
func cleanName(s string) string {
	if strings.IndexFunc(s, unicode.IsControl) >= 0 {
		s = strings.Map(func(r rune) rune {
			if unicode.IsControl(r) {
				return ' '
			}
			return r
		}, s)
	}
	return strings.TrimSpace(s)
}

// newEntry 组装 Entry 并补齐 Server / Port / UDP;名字为空时生成「<协议> <服务器>:<端口>」。
func newEntry(name string, typ model.NodeType, opts any) *Entry {
	e := &Entry{Name: cleanName(name), Type: typ, Options: opts, Endpoint: typ == model.NodeWireGuard}
	fillAddress(e)
	if e.Name == "" {
		e.Name = defaultName(typ, e.Server, e.Port)
	}
	return e
}

func fillAddress(e *Entry) {
	switch o := e.Options.(type) {
	case option.ServerOptionsWrapper:
		s := o.TakeServerOptions()
		e.Server, e.Port = s.Server, int(s.ServerPort)
	case *option.WireGuardEndpointOptions:
		if len(o.Peers) > 0 {
			e.Server, e.Port = o.Peers[0].Address, int(o.Peers[0].Port)
		}
	}
	e.UDP = udpOf(e.Options)
}

func defaultName(typ model.NodeType, server string, port int) string {
	if server == "" {
		return string(typ)
	}
	return string(typ) + " " + net.JoinHostPort(server, strconv.Itoa(port))
}

func hasUDP(n option.NetworkList) bool {
	if n == "" {
		return true
	}
	for _, x := range n.Build() {
		if x == "udp" {
			return true
		}
	}
	return false
}

// udpOf 节点能否转发 UDP:有 network 字段的看 network,anytls / wireguard 为真,http / ssh / shadowtls 为假。
func udpOf(opts any) bool {
	switch o := opts.(type) {
	case *option.ShadowsocksOutboundOptions:
		return hasUDP(o.Network)
	case *option.VMessOutboundOptions:
		return hasUDP(o.Network)
	case *option.VLESSOutboundOptions:
		return hasUDP(o.Network)
	case *option.TrojanOutboundOptions:
		return hasUDP(o.Network)
	case *option.HysteriaOutboundOptions:
		return hasUDP(o.Network)
	case *option.Hysteria2OutboundOptions:
		return hasUDP(o.Network)
	case *option.TUICOutboundOptions:
		return hasUDP(o.Network)
	case *option.SOCKSOutboundOptions:
		return hasUDP(o.Network) && !strings.HasPrefix(o.Version, "4")
	case *option.AnyTLSOutboundOptions, *option.WireGuardEndpointOptions:
		return true
	}
	return false
}

// tcpOnly 只走 TCP 的 network 取值(Clash 里显式 udp: false)。
const tcpOnly = option.NetworkList("tcp")

// validHost 服务器是合法的域名或 IP(IPv6 不带方括号与 zone)。
func validHost(s string) bool {
	if s == "" || len(s) > 253 {
		return false
	}
	if strings.IndexByte(s, ':') >= 0 {
		a, err := netip.ParseAddr(s)
		return err == nil && a.Is6() && a.Zone() == ""
	}
	for _, r := range s {
		if r <= ' ' || r == '\uFFFD' || unicode.IsSpace(r) || unicode.IsControl(r) ||
			strings.ContainsRune("/\\?#@[]<>\"'`{}|^%,;=+!$&*()~", r) {
			return false
		}
	}
	return true
}

func checkServer(server string, port uint16) error {
	if server == "" {
		return reason("缺少服务器地址")
	}
	if !validHost(server) {
		return reason("服务器地址无效")
	}
	if port == 0 {
		return reason("缺少端口或端口无效")
	}
	return nil
}

// ---- 取值表 ------------------------------------------------------------------

var ssMethods = map[string]bool{
	"none": true, "aes-128-gcm": true, "aes-192-gcm": true, "aes-256-gcm": true,
	"chacha20-ietf-poly1305": true, "xchacha20-ietf-poly1305": true,
	"2022-blake3-aes-128-gcm": true, "2022-blake3-aes-256-gcm": true, "2022-blake3-chacha20-poly1305": true,
	"aes-128-ctr": true, "aes-192-ctr": true, "aes-256-ctr": true,
	"aes-128-cfb": true, "aes-192-cfb": true, "aes-256-cfb": true,
	"rc4-md5": true, "chacha20-ietf": true, "xchacha20": true,
}

// ssMethodAlias 常见的别名写法。
var ssMethodAlias = map[string]string{
	"chacha20-poly1305":  "chacha20-ietf-poly1305",
	"xchacha20-poly1305": "xchacha20-ietf-poly1305",
}

var ss2022KeyLen = map[string]int{
	"2022-blake3-aes-128-gcm":       16,
	"2022-blake3-aes-256-gcm":       32,
	"2022-blake3-chacha20-poly1305": 32,
}

func normalizeSSMethod(m string) string {
	m = strings.ToLower(strings.TrimSpace(m))
	if a, ok := ssMethodAlias[m]; ok {
		return a
	}
	return m
}

var vmessSecurities = map[string]bool{
	"": true, "auto": true, "none": true, "zero": true, "aes-128-cfb": true, "aes-128-gcm": true, "chacha20-poly1305": true,
}

const flowVision = "xtls-rprx-vision"

// utlsNames 内核认的 uTLS 指纹名(分享链接与 Clash 的写法大小写不一,统一小写)。
var utlsNames = map[string]bool{
	"chrome": true, "chrome_psk": true, "chrome_psk_shuffle": true, "chrome_padding_psk_shuffle": true,
	"chrome_pq": true, "chrome_pq_psk": true, "firefox": true, "edge": true, "safari": true,
	"360": true, "qq": true, "ios": true, "android": true, "random": true, "randomized": true,
}

// fingerprint 规范化 uTLS 指纹名;内核不认识的写法返回空串(不启用 uTLS)。
func fingerprint(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if utlsNames[s] {
		return s
	}
	return ""
}

// splitList 把逗号分隔的列表拆开(去空白与空项)。
func splitList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// ---- TLS 与传输 --------------------------------------------------------------

// tlsSpec 各格式读出的 TLS 参数,统一换算成内核选项。
type tlsSpec struct {
	sni        string
	insecure   bool
	alpn       []string
	fp         string
	disableSNI bool
	reality    bool
	publicKey  string
	shortID    string
}

// options 换算成内核 TLS 选项;quic 为真时(hysteria / tuic 等)不启用 uTLS 与 Reality。
func (t tlsSpec) options(quic bool) (*option.OutboundTLSOptions, error) {
	o := &option.OutboundTLSOptions{
		Enabled:    true,
		ServerName: strings.TrimSpace(t.sni),
		Insecure:   t.insecure,
		DisableSNI: t.disableSNI,
	}
	if len(t.alpn) > 0 {
		o.ALPN = t.alpn
	}
	fp := fingerprint(t.fp)
	if t.reality {
		if quic {
			return nil, reason("QUIC 协议不支持 Reality")
		}
		key, ok := realityKey(t.publicKey)
		if !ok {
			return nil, reason("Reality 公钥格式有误")
		}
		sid := strings.ToLower(strings.TrimSpace(t.shortID))
		if !validShortID(sid) {
			return nil, reason("Reality short id 格式有误")
		}
		if fp == "" {
			fp = "chrome"
		}
		o.Reality = &option.OutboundRealityOptions{Enabled: true, PublicKey: key, ShortID: sid}
	}
	if fp != "" && !quic {
		o.UTLS = &option.OutboundUTLSOptions{Enabled: true, Fingerprint: fp}
	}
	return o, nil
}

// realityKey 把 Reality 公钥规范成内核要求的无填充 URL 安全 base64(32 字节)。
func realityKey(s string) (string, bool) {
	b, ok := decodeBase64Bytes(strings.TrimSpace(s))
	if !ok || len(b) != 32 {
		return "", false
	}
	return base64.RawURLEncoding.EncodeToString(b), true
}

func validShortID(s string) bool {
	if len(s) > 16 || len(s)%2 != 0 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

// wgKey 把 WireGuard 密钥规范成标准 base64(32 字节);查询参数里的 '+' 被读成空格时先换回来。
func wgKey(s string) (string, bool) {
	b, ok := decodeBase64Bytes(strings.ReplaceAll(strings.TrimSpace(s), " ", "+"))
	if !ok || len(b) != 32 {
		return "", false
	}
	return base64.StdEncoding.EncodeToString(b), true
}

// transportSpec 各格式读出的 V2Ray 传输参数。kind 已换算为内核类型名或空串(不用传输层)。
type transportSpec struct {
	kind        string
	host        string
	path        string
	serviceName string
	headers     map[string]string
	earlyData   uint32
	earlyHeader string
}

func (t transportSpec) options() *option.V2RayTransportOptions {
	switch t.kind {
	case C.V2RayTransportTypeWebsocket:
		path, ed := splitEarlyData(t.path)
		ws := option.V2RayWebsocketOptions{Path: path, Headers: headerMap(t.host, t.headers)}
		switch {
		case t.earlyData > 0:
			ws.MaxEarlyData, ws.EarlyDataHeaderName = t.earlyData, t.earlyHeader
		case ed > 0:
			ws.MaxEarlyData, ws.EarlyDataHeaderName = ed, earlyDataHeader
		}
		return &option.V2RayTransportOptions{Type: t.kind, WebsocketOptions: ws}
	case C.V2RayTransportTypeGRPC:
		return &option.V2RayTransportOptions{Type: t.kind, GRPCOptions: option.V2RayGRPCOptions{ServiceName: t.serviceName}}
	case C.V2RayTransportTypeHTTP:
		return &option.V2RayTransportOptions{Type: t.kind, HTTPOptions: option.V2RayHTTPOptions{
			Host: splitList(t.host), Path: t.path, Headers: headerMap("", t.headers),
		}}
	case C.V2RayTransportTypeHTTPUpgrade:
		return &option.V2RayTransportOptions{Type: t.kind, HTTPUpgradeOptions: option.V2RayHTTPUpgradeOptions{
			Host: strings.TrimSpace(t.host), Path: t.path, Headers: headerMap("", t.headers),
		}}
	case C.V2RayTransportTypeQUIC:
		return &option.V2RayTransportOptions{Type: t.kind}
	}
	return nil
}

// earlyDataHeader Xray 风格的 ws early data 走的请求头。
const earlyDataHeader = "Sec-WebSocket-Protocol"

// splitEarlyData 从 ws 路径里取出 Xray 风格的 ?ed=N,其余参数留在路径里。
func splitEarlyData(p string) (string, uint32) {
	i := strings.IndexByte(p, '?')
	if i < 0 {
		return p, 0
	}
	base, q := p[:i], p[i+1:]
	var kept []string
	var ed uint32
	for _, part := range strings.Split(q, "&") {
		if k, v, _ := strings.Cut(part, "="); k == "ed" && ed == 0 {
			if n, err := strconv.ParseUint(v, 10, 32); err == nil && n > 0 {
				ed = uint32(n)
				continue
			}
		}
		if part != "" {
			kept = append(kept, part)
		}
	}
	if len(kept) > 0 {
		base += "?" + strings.Join(kept, "&")
	}
	return base, ed
}

// joinEarlyData 把 Xray 风格的 early data 写回路径。
func joinEarlyData(path string, ed uint32) string {
	if ed == 0 {
		return path
	}
	sep := "?"
	if strings.IndexByte(path, '?') >= 0 {
		sep = "&"
	}
	return path + sep + "ed=" + strconv.FormatUint(uint64(ed), 10)
}

// headerMap 组装请求头:host 非空时写 Host,extra 里的 Host 以 host 为准。
func headerMap(host string, extra map[string]string) badoption.HTTPHeader {
	h := badoption.HTTPHeader{}
	for k, v := range extra {
		if k = strings.TrimSpace(k); k != "" && !strings.EqualFold(k, "host") {
			h[k] = badoption.Listable[string]{v}
		}
	}
	if host = strings.TrimSpace(host); host != "" {
		h["Host"] = badoption.Listable[string]{host}
	}
	if len(h) == 0 {
		return nil
	}
	return h
}

// headerValue 取请求头(名字不分大小写)的第一个值;同一个头有几种大小写写法时取原样匹配的,
// 否则按名字排序取第一个,保证结果确定。
func headerValue(h badoption.HTTPHeader, name string) string {
	if v := h[name]; len(v) > 0 {
		return v[0]
	}
	var keys []string
	for k, v := range h {
		if strings.EqualFold(k, name) && len(v) > 0 {
			keys = append(keys, k)
		}
	}
	if len(keys) == 0 {
		return ""
	}
	slices.Sort(keys)
	return h[keys[0]][0]
}

// ---- SIP003 插件 -------------------------------------------------------------

// sip003Arg 插件参数里的一项;值为 nil 表示只有键(如 "tls")。
type sip003Arg struct {
	key string
	val *string
}

// parseSIP003 读 "k=v;flag;k2=v2"(';'、'='、'\' 用反斜杠转义)。
func parseSIP003(s string) ([]sip003Arg, bool) {
	var out []sip003Arg
	for i := 0; i < len(s); {
		key, n, ok := sip003Token(s[i:], "=;")
		if !ok {
			return nil, false
		}
		i += n
		if key == "" {
			if i < len(s) && s[i] == ';' {
				i++
				continue
			}
			return nil, false
		}
		if i >= len(s) || s[i] == ';' {
			out = append(out, sip003Arg{key: key})
			i++
			continue
		}
		i++ // '='
		val, n, ok := sip003Token(s[i:], ";")
		if !ok {
			return nil, false
		}
		i += n + 1
		out = append(out, sip003Arg{key: key, val: &val})
	}
	return out, true
}

func sip003Token(s, stops string) (string, int, bool) {
	var b strings.Builder
	i := 0
	for ; i < len(s); i++ {
		c := s[i]
		if strings.IndexByte(stops, c) >= 0 {
			break
		}
		if c == '\\' {
			i++
			if i >= len(s) {
				return "", 0, false
			}
			c = s[i]
		}
		b.WriteByte(c)
	}
	return b.String(), i, true
}

func sip003Escape(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `;`, `\;`, `=`, `\=`)
	return r.Replace(s)
}

func sip003Get(args []sip003Arg, key string) (string, bool) {
	for _, a := range args {
		if a.key == key {
			if a.val == nil {
				return "1", true
			}
			return *a.val, true
		}
	}
	return "", false
}

// ssPlugin 插件的规范形态:obfs-local 写成 "obfs=<mode>[;obfs-host=<host>]",
// v2ray-plugin 写成 "[mode=quic;][tls;][host=<host>;][path=<path>;][mux=0]"。
type ssPlugin struct {
	name string // obfs-local / v2ray-plugin
	mode string // obfs: http / tls;v2ray-plugin: websocket / quic
	host string
	path string
	tls  bool
	// muxOff v2ray-plugin 关闭多路复用(内核默认开启)。
	muxOff bool
}

func (p ssPlugin) options() string {
	var parts []string
	switch p.name {
	case "obfs-local":
		parts = append(parts, "obfs="+p.mode)
		if p.host != "" {
			parts = append(parts, "obfs-host="+sip003Escape(p.host))
		}
	case "v2ray-plugin":
		if p.mode != "websocket" {
			parts = append(parts, "mode="+p.mode)
		}
		if p.tls {
			parts = append(parts, "tls")
		}
		if p.host != "" {
			parts = append(parts, "host="+sip003Escape(p.host))
		}
		if p.path != "" {
			parts = append(parts, "path="+sip003Escape(p.path))
		}
		if p.muxOff {
			parts = append(parts, "mux=0")
		}
	}
	return strings.Join(parts, ";")
}

// readSSPlugin 读插件名与 SIP003 参数(SIP002 链接、SIP008、内核 JSON 共用)。
func readSSPlugin(name, opts string) (ssPlugin, error) {
	name = strings.ToLower(strings.TrimSpace(name))
	args, ok := parseSIP003(opts)
	if !ok {
		return ssPlugin{}, reason("Shadowsocks 插件参数格式有误")
	}
	switch name {
	case "obfs-local", "simple-obfs":
		p := ssPlugin{name: "obfs-local", mode: "http"}
		if m, ok := sip003Get(args, "obfs"); ok {
			p.mode = strings.ToLower(strings.TrimSpace(m))
		}
		if p.mode != "http" && p.mode != "tls" {
			return ssPlugin{}, reason("不支持的 obfs 模式 " + token(p.mode))
		}
		p.host, _ = sip003Get(args, "obfs-host")
		return p, nil
	case "v2ray-plugin":
		p := ssPlugin{name: "v2ray-plugin", mode: "websocket"}
		if m, ok := sip003Get(args, "mode"); ok {
			p.mode = strings.ToLower(strings.TrimSpace(m))
		}
		if p.mode != "websocket" && p.mode != "quic" {
			return ssPlugin{}, reason("不支持的 v2ray-plugin 模式 " + token(p.mode))
		}
		_, p.tls = sip003Get(args, "tls")
		p.host, _ = sip003Get(args, "host")
		p.path, _ = sip003Get(args, "path")
		if v, ok := sip003Get(args, "mux"); ok {
			n, err := strconv.Atoi(strings.TrimSpace(v))
			if err != nil || n < 0 {
				return ssPlugin{}, reason("v2ray-plugin 的 mux 参数有误")
			}
			p.muxOff = n == 0
		}
		return p, nil
	case "shadow-tls":
		return ssPlugin{}, reason("不支持 shadow-tls 插件（需要另一个出站配合）")
	}
	return ssPlugin{}, reason("不支持的 Shadowsocks 插件 " + token(name))
}

// ---- 统一校验 ----------------------------------------------------------------

// checkEntry 校验内核加载时会拒绝的取值,保证一个坏节点不会让整份内核配置加载失败。
func checkEntry(e *Entry) error {
	if e == nil || e.Options == nil {
		return reason("节点内容为空")
	}
	switch o := e.Options.(type) {
	case *option.ShadowsocksOutboundOptions:
		if err := checkServer(o.Server, o.ServerPort); err != nil {
			return err
		}
		if !ssMethods[o.Method] {
			// 不回显取值:链接里加密方式与密码相邻,写反时回显的会是密码。
			return reason("不支持的加密方式")
		}
		if n := ss2022KeyLen[o.Method]; n > 0 {
			if !valid2022Key(o.Method, o.Password, n) {
				return reason("Shadowsocks 2022 密钥格式有误")
			}
		} else if o.Method != "none" && o.Password == "" {
			return reason("缺少密码")
		}
		if o.Plugin != "" {
			if _, err := readSSPlugin(o.Plugin, o.PluginOptions); err != nil {
				return err
			}
			if o.Plugin != "obfs-local" && o.Plugin != "v2ray-plugin" {
				return reason("不支持的 Shadowsocks 插件 " + token(o.Plugin))
			}
		}
		return firstErr(checkUoT(o.UDPOverTCP), checkMux(o.Multiplex))
	case *option.VMessOutboundOptions:
		if err := checkServer(o.Server, o.ServerPort); err != nil {
			return err
		}
		if strings.TrimSpace(o.UUID) == "" {
			return reason("缺少 UUID")
		}
		if !vmessSecurities[o.Security] {
			return reason("不支持的 VMess 加密方式 " + token(o.Security))
		}
		if o.AlterId < 0 || o.AlterId > 65535 {
			return reason("alterId 无效")
		}
		if o.PacketEncoding != "" && o.PacketEncoding != "packetaddr" && o.PacketEncoding != "xudp" {
			return reason("不支持的 packet encoding " + token(o.PacketEncoding))
		}
		return firstErr(checkTLS(o.TLS, false), checkTransport(o.Transport), checkMux(o.Multiplex))
	case *option.VLESSOutboundOptions:
		if err := checkServer(o.Server, o.ServerPort); err != nil {
			return err
		}
		if strings.TrimSpace(o.UUID) == "" {
			return reason("缺少 UUID")
		}
		if o.Flow != "" && o.Flow != flowVision {
			return reason("不支持的流控 " + token(o.Flow))
		}
		if p := o.PacketEncoding; p != nil && *p != "" && *p != "packetaddr" && *p != "xudp" {
			return reason("不支持的 packet encoding " + token(*p))
		}
		return firstErr(checkTLS(o.TLS, false), checkTransport(o.Transport), checkMux(o.Multiplex))
	case *option.TrojanOutboundOptions:
		if err := checkServer(o.Server, o.ServerPort); err != nil {
			return err
		}
		if o.Password == "" {
			return reason("缺少密码")
		}
		return firstErr(checkTLS(o.TLS, false), checkTransport(o.Transport), checkMux(o.Multiplex))
	case *option.HysteriaOutboundOptions:
		if err := checkServer(o.Server, o.ServerPort); err != nil {
			return err
		}
		if _, ok := fromKernelPorts(o.ServerPorts); !ok {
			return reason("端口跳跃范围无效")
		}
		if o.UpMbps <= 0 && o.Up.Value() < 16384 || o.DownMbps <= 0 && o.Down.Value() < 16384 {
			return reason("Hysteria 缺少上下行带宽")
		}
		if o.UpMbps < 0 || o.DownMbps < 0 || mbpsOf(o.UpMbps, o.Up.Value()) > maxMbps || mbpsOf(o.DownMbps, o.Down.Value()) > maxMbps {
			return reason("带宽取值无效")
		}
		if o.HopInterval < 0 {
			return reason("端口跳跃间隔无效")
		}
		return checkTLSRequired(o.TLS, true)
	case *option.Hysteria2OutboundOptions:
		if o.Realm != nil {
			return reason("不支持 Hysteria Realm")
		}
		if err := checkServer(o.Server, o.ServerPort); err != nil {
			return err
		}
		if _, ok := fromKernelPorts(o.ServerPorts); !ok {
			return reason("端口跳跃范围无效")
		}
		if o.UpMbps < 0 || o.DownMbps < 0 || o.UpMbps > maxMbps || o.DownMbps > maxMbps {
			return reason("带宽取值无效")
		}
		if o.HopInterval < 0 || o.HopIntervalMax < 0 {
			return reason("端口跳跃间隔无效")
		}
		switch o.BBRProfile {
		case "", "standard", "conservative", "aggressive":
		default:
			return reason("不支持的 BBR 配置 " + token(o.BBRProfile))
		}
		if o.Obfs != nil {
			if o.Obfs.Type != C.Hysteria2ObfsTypeSalamander && o.Obfs.Type != C.Hysteria2ObfsTypeGecko {
				return reason("不支持的混淆方式 " + token(o.Obfs.Type))
			}
			if o.Obfs.Password == "" {
				return reason("缺少混淆密码")
			}
			if o.Obfs.Type == C.Hysteria2ObfsTypeGecko {
				// 内核的取值范围:未写时 512 / 1200,最小值大于 0、不大于最大值,最大值不超过 2048。
				lo, hi := o.Obfs.GeckoOptions.MinPacketSize, o.Obfs.GeckoOptions.MaxPacketSize
				if lo == 0 {
					lo = 512
				}
				if hi == 0 {
					hi = 1200
				}
				if lo <= 0 || lo > hi || hi > 2048 {
					return reason("gecko 混淆的包长范围无效")
				}
			}
		}
		return checkTLSRequired(o.TLS, true)
	case *option.TUICOutboundOptions:
		if err := checkServer(o.Server, o.ServerPort); err != nil {
			return err
		}
		if !validUUID(o.UUID) {
			return reason("TUIC 的 UUID 格式有误")
		}
		switch o.CongestionControl {
		case "", "cubic", "new_reno", "bbr":
		default:
			return reason("不支持的拥塞控制 " + token(o.CongestionControl))
		}
		switch o.UDPRelayMode {
		case "", "native", "quic":
		default:
			return reason("不支持的 UDP 转发模式 " + token(o.UDPRelayMode))
		}
		if o.UDPOverStream && o.UDPRelayMode != "" {
			return reason("udp_over_stream 与 udp_relay_mode 不能同时设置")
		}
		if o.Heartbeat < 0 {
			return reason("心跳间隔无效")
		}
		return checkTLSRequired(o.TLS, true)
	case *option.AnyTLSOutboundOptions:
		if err := checkServer(o.Server, o.ServerPort); err != nil {
			return err
		}
		if o.Password == "" {
			return reason("缺少密码")
		}
		if o.TCPFastOpen {
			return reason("AnyTLS 不支持 TCP Fast Open")
		}
		if o.IdleSessionCheckInterval < 0 || o.IdleSessionTimeout < 0 || o.MinIdleSession < 0 {
			return reason("AnyTLS 会话参数无效")
		}
		return checkTLSRequired(o.TLS, false)
	case *option.ShadowTLSOutboundOptions:
		if err := checkServer(o.Server, o.ServerPort); err != nil {
			return err
		}
		if o.Version < 0 || o.Version > 3 {
			return reason("ShadowTLS 版本无效")
		}
		return checkTLSRequired(o.TLS, false)
	case *option.SOCKSOutboundOptions:
		if err := checkServer(o.Server, o.ServerPort); err != nil {
			return err
		}
		switch o.Version {
		case "", "4", "4a", "5":
		default:
			return reason("SOCKS 版本无效")
		}
		return checkUoT(o.UDPOverTCP)
	case *option.HTTPOutboundOptions:
		if err := checkServer(o.Server, o.ServerPort); err != nil {
			return err
		}
		return checkTLS(o.TLS, false)
	case *option.SSHOutboundOptions:
		if err := checkServer(o.Server, o.ServerPort); err != nil {
			return err
		}
		if len(o.PrivateKey) > 0 {
			// 内核把各行用换行拼起来再当 PEM 读。
			if b, _ := pem.Decode([]byte(strings.Join(o.PrivateKey, "\n"))); b == nil {
				return reason("SSH 私钥格式有误")
			}
		}
		for _, k := range o.HostKey {
			f := strings.Fields(k)
			if len(f) < 2 {
				return reason("SSH 主机密钥格式有误")
			}
			if _, err := base64.StdEncoding.DecodeString(f[1]); err != nil {
				return reason("SSH 主机密钥格式有误")
			}
		}
		if o.Password == "" && len(o.PrivateKey) == 0 {
			return reason("SSH 缺少密码或私钥")
		}
		return nil
	case *option.WireGuardEndpointOptions:
		if _, ok := wgKey(o.PrivateKey); !ok {
			return reason("WireGuard 私钥格式有误")
		}
		if o.MTU > 65535 {
			return reason("WireGuard MTU 无效")
		}
		if len(o.Address) == 0 {
			return reason("WireGuard 缺少本机地址")
		}
		for _, a := range o.Address {
			if !a.IsValid() {
				return reason("WireGuard 本机地址无效")
			}
		}
		if len(o.Peers) == 0 {
			return reason("WireGuard 缺少对端")
		}
		for _, p := range o.Peers {
			for _, a := range p.AllowedIPs {
				if !a.IsValid() {
					return reason("WireGuard allowed ips 无效")
				}
			}
			if err := checkServer(p.Address, p.Port); err != nil {
				return err
			}
			if _, ok := wgKey(p.PublicKey); !ok {
				return reason("WireGuard 公钥格式有误")
			}
			if p.PreSharedKey != "" {
				if _, ok := wgKey(p.PreSharedKey); !ok {
					return reason("WireGuard 预共享密钥格式有误")
				}
			}
			if len(p.AllowedIPs) == 0 {
				return reason("WireGuard 缺少 allowed ips")
			}
			if len(p.Reserved) != 0 && len(p.Reserved) != 3 {
				return reason("WireGuard reserved 应为 3 个字节")
			}
		}
		return nil
	}
	return reason("不支持的节点类型")
}

func firstErr(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

func checkTLSRequired(t *option.OutboundTLSOptions, quic bool) error {
	if t == nil || !t.Enabled {
		return reason("该协议必须启用 TLS")
	}
	return checkTLS(t, quic)
}

var tlsVersions = map[string]bool{"": true, "1.0": true, "1.1": true, "1.2": true, "1.3": true}

// tlsCipherSuites 内核按 Go 标准库的套件名查找(只认 tls.CipherSuites 里的)。
var tlsCipherSuites = func() map[string]bool {
	m := map[string]bool{}
	for _, s := range tls.CipherSuites() {
		m[s.Name] = true
	}
	return m
}()

func checkTLS(t *option.OutboundTLSOptions, quic bool) error {
	if t == nil || !t.Enabled {
		return nil
	}
	if !tlsVersions[t.MinVersion] || !tlsVersions[t.MaxVersion] {
		return reason("TLS 版本取值无效")
	}
	for _, s := range t.CipherSuites {
		if !tlsCipherSuites[s] {
			return reason("不支持的 TLS 加密套件 " + token(s))
		}
	}
	if len(t.Certificate) > 0 {
		if b, _ := pem.Decode([]byte(strings.Join(t.Certificate, "\n"))); b == nil || b.Type != "CERTIFICATE" {
			return reason("TLS 证书格式有误")
		}
		if len(t.CertificatePublicKeySHA256) > 0 {
			return reason("certificate 与 certificate_public_key_sha256 不能同时设置")
		}
	}
	if len(t.ClientCertificate) > 0 || len(t.ClientKey) > 0 {
		return reason("不支持 TLS 客户端证书")
	}
	if t.Spoof != "" || t.SpoofMethod != "" {
		return reason("不支持 TLS spoof")
	}
	if e := t.ECH; e != nil && e.Enabled {
		//nolint:staticcheck // 上游已移除的旧字段,写了内核会拒绝加载
		if e.PQSignatureSchemesEnabled || e.DynamicRecordSizingDisabled {
			return reason("ECH 含已移除的旧字段")
		}
		if len(e.Config) > 0 {
			if b, _ := pem.Decode([]byte(strings.Join(e.Config, "\n"))); b == nil {
				return reason("ECH 配置格式有误")
			}
		}
	}
	utls := t.UTLS != nil && t.UTLS.Enabled
	if utls {
		if quic {
			return reason("QUIC 协议不支持 uTLS")
		}
		if t.UTLS.Fingerprint != "" && !utlsNames[t.UTLS.Fingerprint] {
			return reason("不支持的 uTLS 指纹 " + token(t.UTLS.Fingerprint))
		}
	}
	if t.Reality != nil && t.Reality.Enabled {
		if quic {
			return reason("QUIC 协议不支持 Reality")
		}
		if !utls {
			return reason("Reality 需要 uTLS 指纹")
		}
		if b, err := base64.RawURLEncoding.DecodeString(t.Reality.PublicKey); err != nil || len(b) != 32 {
			return reason("Reality 公钥格式有误")
		}
		if !validShortID(t.Reality.ShortID) {
			return reason("Reality short id 格式有误")
		}
	}
	return nil
}

func checkTransport(t *option.V2RayTransportOptions) error {
	if t == nil {
		return nil
	}
	switch t.Type {
	case C.V2RayTransportTypeHTTP, C.V2RayTransportTypeWebsocket, C.V2RayTransportTypeQUIC,
		C.V2RayTransportTypeGRPC, C.V2RayTransportTypeHTTPUpgrade:
		return nil
	}
	return reason("不支持的传输方式 " + token(t.Type))
}

func checkUoT(u *option.UDPOverTCPOptions) error {
	if u != nil && u.Version > 2 {
		return reason("UDP over TCP 版本无效")
	}
	return nil
}

func checkMux(m *option.OutboundMultiplexOptions) error {
	if m == nil || !m.Enabled {
		return nil
	}
	switch m.Protocol {
	case "", "h2mux", "smux", "yamux":
	default:
		return reason("不支持的多路复用协议 " + token(m.Protocol))
	}
	if m.MaxConnections < 0 || m.MinStreams < 0 || m.MaxStreams < 0 {
		return reason("多路复用参数无效")
	}
	if b := m.Brutal; b != nil && b.Enabled && (b.UpMbps <= 0 || b.DownMbps <= 0 || b.UpMbps > maxMbps || b.DownMbps > maxMbps) {
		return reason("多路复用 brutal 缺少上下行带宽")
	}
	return nil
}

// maxMbps 带宽上限(Mbps,即 1 Tbps);超出的取值按无效处理。
const maxMbps = 1_000_000

func valid2022Key(method, password string, n int) bool {
	keys := strings.Split(password, ":")
	if method == "2022-blake3-chacha20-poly1305" && len(keys) > 1 {
		return false
	}
	for _, k := range keys {
		b, err := base64.StdEncoding.DecodeString(k)
		if err != nil || len(b) != n {
			return false
		}
	}
	return true
}

// validUUID 标准写法(8-4-4-4-12)或 32 位十六进制。
func validUUID(s string) bool {
	switch len(s) {
	case 36:
		for i := 0; i < 36; i++ {
			if i == 8 || i == 13 || i == 18 || i == 23 {
				if s[i] != '-' {
					return false
				}
			} else if !ishex(s[i]) {
				return false
			}
		}
		return true
	case 32:
		_, err := hex.DecodeString(s)
		return err == nil
	}
	return false
}
