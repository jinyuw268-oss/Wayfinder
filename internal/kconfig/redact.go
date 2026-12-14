package kconfig

import (
	"context"
	"net/netip"
	"net/url"
	"strings"

	C "github.com/sagernet/sing-box/constant"
	"golang.org/x/net/idna"

	"wayfinder/internal/ports"
	"wayfinder/internal/settings"
)

// 去敏(预览与诊断导出用),在编码后的 JSON 上把非空值换成 settings.Redacted。键名比较不区分大小写:上游 auth.User
// 没有 JSON 标签,socks / http / mixed 入站的用户写成 Username / Password。
//
//   - experimental.clash_api.secret;
//   - 节点类出站(direct、block、selector、urltest、dns 以外的类型)与全部 endpoint,任意层级里:凭据键
//     (credentialKeys)、server、整体换掉的键(nodeOpaqueKeys:path、service_name、plugin_opts)、TLS 服务器名与
//     传输层主机名(nodeNameKeys:server_name、host)、自定义请求头的每个取值(headerKeys:headers、extra_headers;
//     头名保留,ws 的 Host 头随之换掉);tag、type、detour 不按键名换;
//   - WireGuard 的 endpoint 与出站:另换对端公钥(wireGuardKeys:peers[].public_key,旧式写法的 peer_public_key),
//     公钥认得出用户的 WireGuard 服务器;
//   - 整份配置任意位置的 reality 对象(tls 里的):服务器公钥与 short_id(realityKeys),同样认得出用户的服务器;
//   - 入站(共享网络等):任意层级里的凭据键;
//   - 整份配置任意位置的按终端匹配的键(terminalKeys:终端 MAC 与主机名),与诊断导出的兜底清洗一致;
//   - 整份配置里等于地址表中任一项的字符串(比较方式见 addressKey)。地址表:节点类出站与 endpoint 的服务器地址
//     (顶层的 server、WireGuard 的 peers[].address),加上 redactHosts 给的订阅主机与节点来源里的节点地址;回环与
//     未指定地址不进表。分流设置的「订阅和节点站点直连」把这些地址写进 route.rule_set 的内联规则集(domain /
//     ip_cidr)、dns.rules 的 domain 与入口旁路的 ip_cidr;节点的 tls.server_name、传输层的 host 也常与地址相同。
//     标签与引用同样按取值换:节点名就是地址时,名字和引用它的地方一起换掉。
//
// 地址表没有命中的 DNS 服务器(地址、路径、请求头)与规则集地址不动。键名都取自上游 v1.14.1 option 类型里实际存在的
// 字段。字符串换成 Redacted,字符串数组逐项换,对象逐层处理(如 hysteria2 的 obfs 对象只换其中的 password);
// 空值与其他类型不动。

// credentialKeys 凭据键(小写)。来源(上游 option 包):
// password(shadowsocks / trojan / hysteria2 / tuic / anytls / shadowtls / socks / http / naive / ssh / openvpn /
// openconnect 及各入站用户)、uuid(vmess / vless / tuic)、username 与 user(socks / http / naive / openvpn /
// openconnect / ssh)、auth 与 auth_str(hysteria)、obfs(hysteria 的字符串形式)、token(hysteria2 realm、
// openconnect)、auth_key(tailscale)、secret / pin / cookie(openconnect)、psk 与 userkey(snell)、private_key /
// private_key_passphrase(ssh、wireguard、reality 入站)、pre_shared_key(wireguard)、short_id(reality)、
// key / client_key / client_key_password / mca_key / mca_key_password / static_key(TLS、openvpn、openconnect)、
// mesh_psk(derp)、account_key / mac_key / api_token / zone_token / access_key_id / access_key_secret /
// security_token / origin_ca_key(ACME 与证书)。
var credentialKeys = map[string]bool{
	"password": true, "uuid": true, "username": true, "user": true,
	"auth": true, "auth_str": true, "obfs": true, "token": true, "auth_key": true,
	"secret": true, "pin": true, "cookie": true, "psk": true, "userkey": true,
	"private_key": true, "private_key_passphrase": true, "pre_shared_key": true, "short_id": true,
	"key": true, "client_key": true, "client_key_password": true, "mca_key": true, "mca_key_password": true,
	"static_key": true, "mesh_psk": true,
	"account_key": true, "mac_key": true, "api_token": true, "zone_token": true,
	"access_key_id": true, "access_key_secret": true, "security_token": true, "origin_ca_key": true,
}

// nodeOpaqueKeys 节点类出站与 endpoint 里整体换成 Redacted 的键(小写),服务商常把令牌放在这里:
// path(v2ray 传输 http / ws / httpupgrade 的路径、http 出站的路径)、service_name(gRPC 传输,请求路径就是
// "/<service_name>/Tun")、plugin_opts(shadowsocks 的插件参数)。
var nodeOpaqueKeys = map[string]bool{"path": true, "service_name": true, "plugin_opts": true}

// nodeNameKeys 节点类出站与 endpoint 里的 TLS 服务器名与传输层主机名(小写),取值换成 Redacted:它们常是节点的
// 真实域名,server 写的是 IP 或 CDN 地址时地址表抹不到。server_name(tls 里的,以及 openvpn / openconnect 出站的)、
// host(v2ray 传输 http 的主机列表、httpupgrade 的主机);ws 的主机名写在 headers 的 Host 里,见 headerKeys。
var nodeNameKeys = map[string]bool{"server_name": true, "host": true}

// headerKeys 节点类出站与 endpoint 里的自定义请求头(小写):头名保留,每个取值换成 Redacted。
// headers(v2ray 传输 http / ws / httpupgrade、http 出站)、extra_headers(naive)。
var headerKeys = map[string]bool{"headers": true, "extra_headers": true}

// terminalKeys 按终端匹配的键(小写),整份配置任意位置的取值换成 Redacted(字符串数组逐项):路由与 DNS 规则的
// source_mac_address、source_hostname,tun 入站的 include_mac_address、exclude_mac_address 与强制进内核的
// force_mac_address。按 IP 匹配的 source_ip_cidr 与 tun 入站的 force_source_address 保留,看终端分流要用。
var terminalKeys = map[string]bool{
	"source_mac_address": true, "source_hostname": true, "include_mac_address": true, "exclude_mac_address": true,
	"force_mac_address": true,
}

// wireGuardKeys WireGuard 的 endpoint 与出站里换成 Redacted 的对端公钥键(小写):peers[].public_key,
// 以及旧式 wireguard 出站的 peer_public_key。
var wireGuardKeys = map[string]bool{"public_key": true, "peer_public_key": true}

// realityKeys reality 对象里换成 Redacted 的键(小写):出站的服务器公钥 public_key,与 short_id(出站是字符串,
// 入站是字符串数组,逐项换)。short_id 在节点类出站与入站里也按凭据键换;这里连同别处(如 DNS 服务器的 tls)一起换。
var realityKeys = map[string]bool{"public_key": true, "short_id": true}

// redactConfig 就地去敏;hosts 是配置之外也要算进地址表的地址(见 redactHosts)。
func redactConfig(doc map[string]any, hosts []string) {
	addrs := addressTable{}
	for _, h := range hosts {
		addrs.add(h)
	}
	var nodes []map[string]any
	for _, o := range objectsAt(doc["outbounds"]) {
		if nodeType(stringAt(o["type"])) {
			nodes = append(nodes, o)
		}
	}
	nodes = append(nodes, objectsAt(doc["endpoints"])...)
	// 先登记地址,再按键名去敏:按键名去敏会换掉 server。
	for _, n := range nodes {
		addrs.addNode(n)
	}
	if api := objectAt(objectAt(doc["experimental"])["clash_api"]); api != nil {
		if s := stringAt(api["secret"]); s != "" {
			api["secret"] = settings.Redacted
		}
	}
	for _, n := range nodes {
		scrub(n, true)
		if strings.EqualFold(stringAt(n["type"]), C.TypeWireGuard) {
			maskKeys(n, wireGuardKeys)
		}
	}
	for _, in := range objectsAt(doc["inbounds"]) {
		scrub(in, false)
	}
	maskKeys(doc, terminalKeys)
	maskReality(doc)
	maskAddresses(doc, addrs)
}

// maskReality 把 v 里任意层级、键名(不分大小写)为 reality 的对象中 realityKeys 的取值换掉(见 maskKeys)。
// 上游的 reality 对象只在 tls 选项里。
func maskReality(v any) {
	switch x := v.(type) {
	case map[string]any:
		for k, val := range x {
			if r, ok := val.(map[string]any); ok && strings.EqualFold(k, "reality") {
				maskKeys(r, realityKeys)
				continue
			}
			maskReality(val)
		}
	case []any:
		for _, it := range x {
			maskReality(it)
		}
	}
}

// maskKeys 把 v 里任意层级、键名(不分大小写)在 keys 中的取值按 mask 换掉;其余对象逐层、数组逐项往下找。
func maskKeys(v any, keys map[string]bool) {
	switch x := v.(type) {
	case map[string]any:
		for k, val := range x {
			if keys[strings.ToLower(k)] {
				x[k] = mask(val, false)
				continue
			}
			maskKeys(val, keys)
		}
	case []any:
		for _, it := range x {
			maskKeys(it, keys)
		}
	}
}

// redactHosts 配置之外也要算进地址表的地址:设置里订阅地址的主机名,与节点来源给出的节点服务器地址(读不回、没写成
// 出站的节点也在其中:分段照节点来源写进配置的地址都要换掉)。节点取不到时只用订阅地址:这时配置里不会有节点来源的数据
// (取节点出错的分段会让整次生成失败,到不了这里)。
func redactHosts(ctx context.Context, in *Input) []string {
	nodes, err := in.Nodes(ctx)
	if err != nil {
		nodes = nil
	}
	return addressHosts(in.Settings, nodes)
}

// addressHosts 设置里订阅地址的主机名与节点的服务器地址(redactHosts 与 NewAddressTable 共用);doc 可为 nil。
func addressHosts(doc *settings.Document, nodes []ports.NodeDefinition) []string {
	var hosts []string
	if doc != nil {
		for _, s := range doc.Subscriptions {
			for _, raw := range s.URLs {
				if u, err := url.Parse(strings.TrimSpace(raw)); err == nil {
					hosts = append(hosts, u.Hostname())
				}
			}
		}
	}
	for _, n := range nodes {
		hosts = append(hosts, n.Server)
	}
	return hosts
}

// AddressTable 节点服务器与订阅主机的地址表,比较方式与内核配置去敏相同(addressKey:IP 取规范写法,只含一个地址的
// IP 段按其中的地址算,域名不分大小写、不计末尾的点、非 ASCII 的按 Punycode)。诊断导出拿它做自己的兜底清洗与日志正文
// 去敏,不另写一套比较。零值是空表。
type AddressTable struct{ addrs addressTable }

// NewAddressTable 用设置里订阅地址的主机名与给定节点的服务器地址建表,来源与内核配置去敏相同(见 redactHosts);
// 回环、未指定地址与 localhost 不收。doc 可为 nil。
func NewAddressTable(doc *settings.Document, nodes []ports.NodeDefinition) AddressTable {
	t := AddressTable{addrs: addressTable{}}
	for _, h := range addressHosts(doc, nodes) {
		t.addrs.add(h)
	}
	return t
}

// Mask 把解出的 JSON 值里等于表中任一地址的字符串换成 settings.Redacted:对象逐层、数组逐项,键名不动。
func (t AddressTable) Mask(v any) any { return maskAddresses(v, t.addrs) }

// HasIP 报告 IP 地址 a 是否在表里,比较方式同 addressKey(IPv4 映射地址按 IPv4 算)。给不是从原文里找到的地址用,
// 如诊断导出从反查名换算出的地址。
func (t AddressTable) HasIP(a netip.Addr) bool { return t.addrs[a.Unmap().String()] }

// MaskText 把自由文本(日志正文等)里出现的表中地址换成 settings.Redacted,不区分 ASCII 大小写。按地址的比较形式去找:
// IP 的规范写法,域名的小写与 Punycode 写法;写法不同的(没压缩的 IPv6、原样的 Unicode 域名)找不到,要由调用方另按
// 原文比对。前后紧挨着字母、数字、- 或 _ 的不算,那是别的名字或地址的一部分(1.1.1.1 不会换掉 11.1.1.12 的一段);
// 紧挨着点的算,DNS 查询里的域名常带末尾的点。几处匹配重叠或相连时整段只放一个占位值。
func (t AddressTable) MaskText(s string) string {
	if len(t.addrs) == 0 || s == "" {
		return s
	}
	lower := lowerASCII(s)
	var hit []bool
	for key := range t.addrs {
		for from := 0; from < len(lower); {
			i := strings.Index(lower[from:], key)
			if i < 0 {
				break
			}
			i += from
			end := i + len(key)
			if !nameByte(lower, i-1) && !nameByte(lower, end) {
				if hit == nil {
					hit = make([]bool, len(s))
				}
				for j := i; j < end; j++ {
					hit[j] = true
				}
			}
			from = i + 1
		}
	}
	if hit == nil {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		j := i
		for j < len(s) && hit[j] == hit[i] {
			j++
		}
		if hit[i] {
			b.WriteString(settings.Redacted)
		} else {
			b.WriteString(s[i:j])
		}
		i = j
	}
	return b.String()
}

// lowerASCII 只把 ASCII 大写字母换成小写,字节长度不变,下标与原文一一对应。
func lowerASCII(s string) string {
	b := []byte(s)
	for i, c := range b {
		if 'A' <= c && c <= 'Z' {
			b[i] = c + ('a' - 'A')
		}
	}
	return string(b)
}

// nameByte 报告 s[i] 是否是名字里的字符(字母、数字、- 与 _);下标越界算否。
func nameByte(s string, i int) bool {
	if i < 0 || i >= len(s) {
		return false
	}
	c := s[i]
	return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || c == '-' || c == '_'
}

// nodeType 报告出站类型是否为节点(带服务器地址与凭据)。
func nodeType(t string) bool {
	switch t {
	case C.TypeDirect, C.TypeBlock, C.TypeSelector, C.TypeURLTest, C.TypeDNS:
		return false
	}
	return true
}

// addressTable 地址表:地址的比较形式(addressKey)的集合。
type addressTable map[string]bool

// add 登记一个地址。回环与未指定地址(127.0.0.1、::1、0.0.0.0、::、localhost)不登记:它们不指向哪台服务器,
// 换掉只会让监听地址之类的取值看不出来。
func (t addressTable) add(s string) {
	key, ok := addressKey(s)
	if !ok || key == "localhost" {
		return
	}
	if a, err := netip.ParseAddr(key); err == nil && (a.IsLoopback() || a.IsUnspecified()) {
		return
	}
	t[key] = true
}

// addNode 登记节点对象的服务器地址:顶层的 server 与 WireGuard 的 peers[].address。不取更深层的 server:
// 拨号选项 domain_resolver 里的 server 是 DNS 服务器的标签,不是地址。
func (t addressTable) addNode(o map[string]any) {
	for k, v := range o {
		if strings.EqualFold(k, "server") {
			t.add(stringAt(v))
		}
	}
	for _, p := range objectsAt(o["peers"]) {
		t.add(stringAt(p["address"]))
	}
}

// addressKey 地址的比较形式,与 routing 写规则时的换算一致:IP 取规范写法(IPv4 映射地址换回 IPv4),只含一个地址的
// IP 段(如 203.0.113.9/32)按其中的地址算;其余按域名转小写、去掉末尾的点、非 ASCII 换成 Punycode。
// 空串与含多个地址的 IP 段返回 false。
func addressKey(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", false
	}
	if a, err := netip.ParseAddr(s); err == nil {
		return a.Unmap().String(), true
	}
	if p, err := netip.ParsePrefix(s); err == nil {
		if !p.IsSingleIP() {
			return "", false
		}
		return p.Addr().Unmap().String(), true
	}
	s = strings.TrimSuffix(strings.ToLower(s), ".")
	if strings.ContainsFunc(s, func(r rune) bool { return r >= 0x80 }) {
		if a, err := idna.ToASCII(s); err == nil {
			s = a
		}
	}
	return s, s != ""
}

// maskAddresses 把 v 里等于地址表中任一项的字符串换成 Redacted:对象逐层、数组逐项处理,键名不动。
func maskAddresses(v any, addrs addressTable) any {
	switch x := v.(type) {
	case map[string]any:
		for k, val := range x {
			x[k] = maskAddresses(val, addrs)
		}
	case []any:
		for i, it := range x {
			x[i] = maskAddresses(it, addrs)
		}
	case string:
		if key, ok := addressKey(x); ok && addrs[key] {
			return settings.Redacted
		}
	}
	return v
}

// scrub 就地去敏一个对象(键名按小写比较);node 为 true 时还换掉 server、nodeOpaqueKeys、nodeNameKeys 与自定义请求头的取值。
func scrub(m map[string]any, node bool) {
	for k, v := range m {
		switch key := strings.ToLower(k); {
		case key == "tag" || key == "type" || key == "detour":
		case credentialKeys[key] || (node && (key == "server" || nodeOpaqueKeys[key] || nodeNameKeys[key])):
			m[k] = mask(v, node)
		case node && headerKeys[key]:
			m[k] = maskHeaders(v, node)
		default:
			m[k] = scrubValue(v, node)
		}
	}
}

// maskHeaders 请求头表(头名 → 字符串或字符串数组):头名保留,每个取值按 mask 处理;不是对象时按普通取值处理。
func maskHeaders(v any, node bool) any {
	h, ok := v.(map[string]any)
	if !ok {
		return scrubValue(v, node)
	}
	for name, val := range h {
		h[name] = mask(val, node)
	}
	return h
}

// mask 凭据键的取值:字符串换成 Redacted,字符串数组逐项换,对象逐层处理。
func mask(v any, node bool) any {
	switch x := v.(type) {
	case string:
		if x != "" {
			return settings.Redacted
		}
	case []any:
		for i, it := range x {
			if s, ok := it.(string); ok {
				if s != "" {
					x[i] = settings.Redacted
				}
				continue
			}
			x[i] = scrubValue(it, node)
		}
	case map[string]any:
		scrub(x, node)
	}
	return v
}

// scrubValue 普通取值:对象逐层、数组逐项按 scrub 处理,字符串不动(地址由 maskAddresses 统一换)。
func scrubValue(v any, node bool) any {
	switch x := v.(type) {
	case map[string]any:
		scrub(x, node)
	case []any:
		for i, it := range x {
			x[i] = scrubValue(it, node)
		}
	}
	return v
}
