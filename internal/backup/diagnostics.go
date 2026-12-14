package backup

import (
	"bytes"
	"context"
	stdjson "encoding/json"
	"maps"
	"net/http"
	"net/netip"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"wayfinder/internal/apiregistry"
	"wayfinder/internal/buildinfo"
	"wayfinder/internal/kconfig"
	"wayfinder/internal/model"
	"wayfinder/internal/ports"
	"wayfinder/internal/settings"
	"wayfinder/internal/timezone"
)

// 诊断导出里最近日志的最低级别与条数,取实时态「最近日志」接口(EpLogsRecent)的缺省值。
const (
	diagLogLevel = model.LogInfo
	diagLogLimit = 500
)

// minSecretLine 多行的敏感值(内联订阅内容一行一个节点链接)另按行收集时,行的最短长度(字节):
// 内联内容是 JSON / YAML 时,括号之类的短行不是敏感值,收进来会把日志里的同样字符一并抹去。
const minSecretLine = 8

// sensitiveKeys 内核配置里无论在哪一层都抹去字符串值的键(小写比较);值为字符串数组时逐项抹去,条数不变。
// 生成器按 Redact 选项本应抹去这些值,这里再兜底一层,防止漏网。字段名以上游 sing-box v1.14.1 的 option 包为准。
var sensitiveKeys = map[string]bool{
	// 用户名是凭据的一半:节点与共享网络入站的 username,路由与 DNS 规则里按入站用户名匹配的 auth_user。
	"username":  true,
	"auth_user": true,

	// 按终端 MAC / 主机名匹配的字段:路由与 DNS 规则的 source_mac_address、source_hostname,
	// tun 入站的 include_mac_address、exclude_mac_address 与强制进内核的 force_mac_address。按 IP 匹配的字段
	// (如 source_ip_cidr、tun 入站的 force_source_address)保留,诊断终端分流要用。
	"source_mac_address":  true,
	"source_hostname":     true,
	"include_mac_address": true,
	"exclude_mac_address": true,
	"force_mac_address":   true,

	// 密码、密钥与令牌。
	"password":               true,
	"uuid":                   true,
	"private_key":            true,
	"private_key_passphrase": true,
	"pre_shared_key":         true,
	"psk":                    true,
	"secret":                 true,
	"token":                  true,
	"access_token":           true,
	"auth":                   true,
	"auth_str":               true,
	"auth_key":               true,
	"authorization":          true,
	"obfs":                   true, // 字符串形式的混淆密码;对象形式时只抹其中的 password
	"obfs_password":          true,
	"obfs-password":          true,
	"key":                    true, // TLS / ECH 私钥
	"client_key":             true,
	"client_key_password":    true,
	"short_id":               true,
	"userkey":                true, // snell
	"mesh_psk":               true, // tailscale
	"static_key":             true, // openvpn
	"cookie":                 true, // openconnect 的会话凭据
	"mca_key":                true, // openconnect
	"mca_key_password":       true, // openconnect

	// 证书自动签发与 DNS 服务商的凭据(acme、tls 的 acme、origin_ca),连同与密钥配对的标识。
	"account_key":       true,
	"key_id":            true,
	"mac_key":           true,
	"access_key_id":     true,
	"access_key_secret": true,
	"security_token":    true,
	"api_token":         true,
	"zone_token":        true,
	"origin_ca_key":     true,
}

// nodeKeys 只在 outbounds / endpoints 的条目里抹去的键:节点服务器地址,以及常与之相同的 TLS 名与主机头;
// SSH 节点的用户名(上游字段名为 user;规则里同名的 user 是本机进程的用户,不抹)。
// DNS 服务器地址不在其中,诊断要用。
var nodeKeys = map[string]bool{
	"server":      true,
	"server_name": true,
	"host":        true,
	"address":     true,
	"user":        true,
}

// scope 值在内核配置里所处的位置。除 sensitiveKeys 外,有些键只在特定位置才抹。
type scope int

const (
	inOther       scope = iota
	inNode              // outbounds / endpoints 的条目里:另抹 nodeKeys
	inInbound           // inbounds 的条目里
	inInboundUser       // inbounds 条目的 users 列表里:另抹用户名(name);别处的 name 是标签或网卡名,保留
	inWireGuard         // outbounds / endpoints 里 type 为 wireguard 的条目:同 inNode,另抹 wireGuardKeys
)

// wireGuardKeys 只在 WireGuard 条目(endpoint 与旧式出站)里抹去的对端公钥:peers[].public_key 与旧式的
// peer_public_key。公钥不是密钥,但认得出用户的 WireGuard 服务器;与配置预览(kconfig 的去敏)一致。
var wireGuardKeys = map[string]bool{"public_key": true, "peer_public_key": true}

// realityKeys 只在 reality 对象(tls 里的,任意一层)里抹去的键:服务器公钥 public_key,与 WireGuard 的对端公钥同理
// 认得出用户的服务器;与配置预览一致。short_id 在 sensitiveKeys 里,任何一层都抹。
var realityKeys = map[string]bool{"public_key": true}

func exportDiagnostics(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	b := model.DiagnosticsBundle{
		GeneratedAt: now().UTC(),
		Panel:       buildinfo.Meta(),
		System:      map[string]string{},
	}

	// 各段的去敏都要用当前设置与节点列表,只取一次。地址表用取得到的那部分:取不到的那样生成器也取不到,
	// 生成不出配置(见 kconfig 的 redactHosts)。
	src := loadSources(ctx)
	if src.doc != nil {
		b.Panel.TimeZone = timezone.Effective(src.doc)
	}
	addrs := kconfig.NewAddressTable(src.doc, src.nodes)
	// settings 段先算:它原样给出的 DNS 服务器 IP 在自由文本里保留(见 dnsServerIPs)。
	red, rawSettings, settingsErr := redactedSettings(r, addrs)
	mask := textMask(src, addrs, dnsServerIPs(red))

	if kc, err := ports.Use[ports.KernelController](ctx); err != nil {
		b.System["kernel.error"] = errSummary(err, mask)
	} else if st, err := kc.Status(ctx); err != nil {
		b.System["kernel.error"] = errSummary(err, mask)
	} else {
		b.Kernel = redactedKernel(st, mask)
	}

	if settingsErr != nil {
		b.System["settings.error"] = errSummary(settingsErr, mask)
	} else {
		b.Settings = rawSettings
	}

	if gen, err := ports.Use[ports.ConfigGenerator](ctx); err != nil {
		b.System["kernelConfig.error"] = errSummary(err, mask)
	} else if raw, err := gen.Generate(ctx, ports.GenerateOptions{Redact: true}); err != nil {
		b.System["kernelConfig.error"] = errSummary(err, mask)
	} else if clean, err := scrubConfig(raw, addrs); err != nil {
		b.System["kernelConfig.error"] = "内核配置不是合法的 JSON"
	} else {
		b.KernelConfig = clean
	}

	if logs, err := recentLogs(ctx, src, mask); err != nil {
		b.System["logs.error"] = errSummary(err, mask)
	} else {
		b.Logs = logs
	}

	for k, v := range collectSystem(dataDir()) {
		b.System[k] = v
	}
	return apiregistry.OK(w, b)
}

// redactedSettings 去敏后的完整设置(文档与它的 JSON,JSON 就是 settings 段的内容):带 wf:"secret" 的字段抹成
// 占位值,鉴权数据整段置零,Revision 保留;
// 终端策略的 MAC 与主机名、订阅的停用节点列表逐项抹去、条数不变,共享网络用户的用户名(非空的)换成占位值。
// 停用的节点不在地址表里(节点来源只给在用的节点),名字若是默认名(「trojan 203.0.113.1:443」)就嵌着服务器地址,
// 所以停用列表整列换掉。最后每个字符串都过内核配置段的地址表(maskAddress):用户自己写进分流条目、DNS、共享网络、
// 订阅名等处的节点与订阅地址,与内核配置段一样换掉。
// 终端的 IP / CIDR 与共享网络的监听地址保留(局域网地址,诊断要用),除非它就是某个节点的地址。
func redactedSettings(r *http.Request, addrs kconfig.AddressTable) (*settings.Document, []byte, error) {
	store, err := openStore(r.Context())
	if err != nil {
		return nil, nil, err
	}
	doc, err := store.Load(r.Context())
	if err != nil {
		return nil, nil, err
	}
	red, err := settings.Redact(doc)
	if err != nil {
		return nil, nil, err
	}
	red.Auth = settings.Auth{}
	for i := range red.Terminals {
		maskAll(red.Terminals[i].Match.MACs)
		maskAll(red.Terminals[i].Match.Names)
	}
	for i := range red.Subscriptions {
		maskAll(red.Subscriptions[i].DisabledNodes)
	}
	for i := range red.SharedServers {
		for j := range red.SharedServers[i].Users {
			if u := &red.SharedServers[i].Users[j]; u.Name != "" {
				u.Name = settings.Redacted
			}
		}
	}
	maskStrings(reflect.ValueOf(red).Elem(), func(s string) string { return maskAddress(s, addrs) })
	raw, err := apiregistry.Marshal(red)
	if err != nil {
		return nil, nil, err
	}
	return red, raw, nil
}

// maskAll 把列表的每一项换成 settings.Redacted,条数不变。
func maskAll(list []string) {
	for i := range list {
		list[i] = settings.Redacted
	}
}

// maskAddress 设置里一个字符串的地址去敏:整个等于地址表中任一地址的(任何写法,如 203.0.113.1/32、大写或
// 非 ASCII 的域名,见 kconfig.AddressTable.Mask)换成 settings.Redacted;否则把其中嵌着的地址逐段换掉,
// 规则见 kconfig.AddressTable.MaskText。
func maskAddress(s string, addrs kconfig.AddressTable) string {
	if m, _ := addrs.Mask(s).(string); m != s {
		return m
	}
	return addrs.MaskText(s)
}

// maskStrings 把 v 里的每个字符串换成 f 的结果:结构体逐个导出字段,指针与接口取所指的值,数组与切片逐项,
// map 逐个取值(键不动)。v 须可设置,且不与别处共用指针、切片或 map(调用方先深拷贝);接口与 map 里的值
// 不可设置,先复制、换好再写回。
func maskStrings(v reflect.Value, f func(string) string) {
	switch v.Kind() {
	case reflect.Pointer:
		if !v.IsNil() {
			maskStrings(v.Elem(), f)
		}
	case reflect.Interface:
		if !v.IsNil() {
			c := reflect.New(v.Elem().Type()).Elem()
			c.Set(v.Elem())
			maskStrings(c, f)
			v.Set(c)
		}
	case reflect.Struct:
		for i := range v.NumField() {
			if v.Type().Field(i).IsExported() {
				maskStrings(v.Field(i), f)
			}
		}
	case reflect.Slice, reflect.Array:
		for i := range v.Len() {
			maskStrings(v.Index(i), f)
		}
	case reflect.Map:
		for it := v.MapRange(); it.Next(); {
			c := reflect.New(it.Value().Type()).Elem()
			c.Set(it.Value())
			maskStrings(c, f)
			v.SetMapIndex(it.Key(), c)
		}
	case reflect.String:
		v.SetString(f(v.String()))
	}
}

// redactedKernel 内核状态段的去敏副本。错误(Error 与 LastOperation.Error)的 message 与 detail 里的字符串、
// 透明代理的降级原因带内核原文:部署时内核检查的输出、内核退出前的最后几行日志、规则提交失败的原文等,
// 可能含节点地址与订阅主机(如「dial tcp 203.0.113.1:443: …」)以及日志里的其他敏感值,按 mask 去敏,
// 与日志正文相同(见 textMask)。其余字段不是自由文本,原样保留。内核管理器给出的错误是它自己还在用的指针,
// 这里只改副本。
func redactedKernel(st model.KernelStatus, mask func(string) string) model.KernelStatus {
	st.Error = maskedError(st.Error, mask)
	if st.LastOperation != nil {
		op := *st.LastOperation
		op.Error = maskedError(op.Error, mask)
		st.LastOperation = &op
	}
	st.TransparentProxy.DegradedReason = mask(st.TransparentProxy.DegradedReason)
	return st
}

// maskedError e 的去敏副本:message 与 detail 里的每个字符串按 mask 换掉。detail 先按接口的 JSON 编码、
// 再解成通用的值(深拷贝,原值不动;导出的内容不变,只是对象的键按字典序排);编不成 JSON 时去掉。
func maskedError(e *model.Error, mask func(string) string) *model.Error {
	if e == nil {
		return nil
	}
	c := *e
	c.Message = mask(c.Message)
	if c.Detail != nil {
		var d any
		raw, err := apiregistry.Marshal(c.Detail)
		if err == nil {
			err = stdjson.Unmarshal(raw, &d)
		}
		if err != nil {
			d = nil
		}
		maskStrings(reflect.ValueOf(&d).Elem(), mask)
		c.Detail = d
	}
	return &c
}

// errSummary 给诊断信息用的错误摘要:统一错误码与简短原因,非统一错误不外露原文。原因里可能带内核原文或
// 节点名(默认节点名含服务器地址),先按 mask 去敏再截短,免得截断处留下半个地址。
func errSummary(err error, mask func(string) string) string {
	return clip(mask(apiregistry.AsError(err).Error()), 200)
}

// diagSources 诊断导出去敏要用的当前设置与节点列表。取不到的那样为 nil,原因记在 err(两样都取不到时记设置的)。
type diagSources struct {
	doc   *settings.Document
	nodes []ports.NodeDefinition
	err   error
}

// loadSources 读当前设置与节点列表。
func loadSources(ctx context.Context) diagSources {
	var s diagSources
	store, err := openStore(ctx)
	if err == nil {
		s.doc, err = store.Load(ctx)
	}
	if err != nil {
		s.doc, s.err = nil, err
	}
	src, err := ports.Use[ports.NodeSource](ctx)
	if err == nil {
		s.nodes, err = src.Nodes(ctx)
	}
	if err != nil {
		s.nodes = nil
		if s.err == nil {
			s.err = err
		}
	}
	return s
}

// textMask 自由文本(日志正文、内核状态里的错误原文、各段取不到的原因)的抹法:先把内核 found neighbor 那两种
// 写法里的终端主机名换成 settings.Redacted(maskNeighborHostnames:没配终端策略的终端的主机名也换);再把敏感原文
// (logSecrets)逐字换成 settings.Redacted,不看前后是什么字符;再用内核配置段的地址表把剩下的地址逐段换掉
// (kconfig.AddressTable.MaskText:不分 ASCII 大小写,按 IP 的规范写法与域名的小写、Punycode 写法找,前后紧挨着
// 字母、数字、- 或 _ 的不算);再把剩下的公网 IP 地址与地址表里的地址换掉(publicIPMasker:节点域名经 DNS 查询
// 得到的地址不在地址表里;IPv4 与 IPv6 反查名按换算出的地址判断,上一步按规范写法找不到的写法也在这里换),不在
// 地址表里的私有网段、回环、链路本地、CGNAT、生效中的 FakeIP 地址段与 kept 里的地址(settings 段原样给出的
// DNS 服务器 IP,见 dnsServerIPs)保留;最后把所有 MAC 地址字面量换掉(maskMACs:没配终端策略的终端的 MAC
// 也换)。主机名的一步在最前:它按上游的原样字样找,逐字比对时很短的值(如两个字符的用户名)会把字样抹掉一截。
// 地址表的一步在 MAC 之前:嵌着 MAC 写法的节点域名先整个换掉。逐字比对抹得掉地址表找不到的写法
// (原样的 Unicode 域名、与节点列表里写法相同的没压缩的 IPv6),地址表抹得掉大小写或写法与原文不同的地址。
// 设置取不到时只收节点列表里的原文,也没有 FakeIP 地址段可保留。
func textMask(src diagSources, addrs kconfig.AddressTable, kept []netip.Addr) func(string) string {
	doc := src.doc
	if doc == nil {
		doc = &settings.Document{}
	}
	secrets := logSecrets(doc, src.nodes)
	pairs := make([]string, 0, 2*len(secrets))
	for _, s := range secrets {
		pairs = append(pairs, s, settings.Redacted)
	}
	r := strings.NewReplacer(pairs...)
	pub := publicIPMasker(doc, kept, addrs)
	return func(s string) string { return maskMACs(pub(addrs.MaskText(r.Replace(maskNeighborHostnames(s))))) }
}

// recentLogs 去敏后的最近日志:正文按 mask(见 textMask)去敏。敏感原文收集不全(设置或节点列表取不到)时
// 整段不导出,返回原因。
func recentLogs(ctx context.Context, src diagSources, mask func(string) string) ([]model.LogEntry, error) {
	history, err := ports.Use[ports.LogHistory](ctx)
	if err != nil {
		return nil, err
	}
	if src.err != nil {
		return nil, src.err
	}
	logs := history.RecentLogs(diagLogLevel, diagLogLimit)
	out := make([]model.LogEntry, len(logs))
	for i, e := range logs {
		e.Message = mask(e.Message)
		out[i] = e
	}
	return out, nil
}

// logSecrets 自由文本(见 textMask)里要逐字抹去的原文,范围与设置段、内核配置段的去敏一致:
//   - 设置里带 wf:"secret" 的值:订阅地址与内联内容、订阅分享令牌、共享网络用户的密码、内核管理接口密钥、鉴权数据;
//     另加订阅地址里的主机名(订阅经内核代理拉取时,内核日志里只有主机名与端口);
//   - 设置段另外抹去的终端 MAC 与主机名、共享网络用户的用户名;
//   - 当前节点的服务器地址与分享链接,以及出站定义里按内核配置段的规则(scrubValue 的 inNode)会抹去的值。
//
// 收集时去掉首尾空白(收法见 add);按长度从长到短排好,strings.Replacer 在同一位置先试长的,
// 一个值包含另一个值时整段抹去。这里按原文逐字比对;地址的其他写法(大小写、Punycode、IP 的规范写法)由
// textMask 随后经地址表抹去。
func logSecrets(doc *settings.Document, defs []ports.NodeDefinition) []string {
	seen := map[string]bool{}
	// add 收集一个值:整段,多行的值另收每个不短于 minSecretLine 的行;每个都连同它按 strconv.Quote 转义后的写法
	// (面板日志里带空白、引号的属性值是这样写出的)。
	add := func(s string) {
		parts := []string{s}
		if lines := strings.Split(s, "\n"); len(lines) > 1 {
			for _, l := range lines {
				if len(strings.TrimSpace(l)) >= minSecretLine {
					parts = append(parts, l)
				}
			}
		}
		for _, p := range parts {
			if p = strings.TrimSpace(p); p == "" || p == settings.Redacted {
				continue
			}
			seen[p] = true
			if q := strconv.Quote(p); q[1:len(q)-1] != p {
				seen[q[1:len(q)-1]] = true
			}
		}
	}
	addSecretFields(reflect.ValueOf(doc).Elem(), add)
	for _, sub := range doc.Subscriptions {
		for _, raw := range sub.URLs {
			for _, line := range strings.Split(raw, "\n") {
				if u, err := url.Parse(strings.TrimSpace(line)); err == nil {
					add(u.Host)
					add(u.Hostname())
				}
			}
		}
	}
	for _, t := range doc.Terminals {
		for _, s := range t.Match.MACs {
			add(s)
		}
		for _, s := range t.Match.Names {
			add(s)
		}
	}
	for _, srv := range doc.SharedServers {
		for _, u := range srv.Users {
			add(u.Name)
		}
	}
	for _, d := range defs {
		add(d.Server)
		add(d.ShareURI)
		addNodeValues(d.Outbound, add)
	}

	out := slices.Collect(maps.Keys(seen))
	slices.SortFunc(out, func(a, b string) int {
		if len(a) != len(b) {
			return len(b) - len(a)
		}
		return strings.Compare(a, b)
	})
	return out
}

// addSecretFields 把 v 里带 wf:"secret" 标签的字段中的字符串(字符串切片逐项)交给 add,遍历范围与 settings.Redact 相同。
func addSecretFields(v reflect.Value, add func(string)) {
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface:
		if !v.IsNil() {
			addSecretFields(v.Elem(), add)
		}
	case reflect.Struct:
		t := v.Type()
		for i := range t.NumField() {
			f := t.Field(i)
			if !f.IsExported() {
				continue
			}
			fv := v.Field(i)
			if f.Tag.Get("wf") != settings.SecretTag {
				addSecretFields(fv, add)
				continue
			}
			switch {
			case fv.Kind() == reflect.String:
				add(fv.String())
			case fv.Kind() == reflect.Slice && fv.Type().Elem().Kind() == reflect.String:
				for j := range fv.Len() {
					add(fv.Index(j).String())
				}
			}
		}
	case reflect.Slice, reflect.Array:
		for i := range v.Len() {
			addSecretFields(v.Index(i), add)
		}
	case reflect.Map:
		for it := v.MapRange(); it.Next(); {
			addSecretFields(it.Value(), add)
		}
	}
}

// addNodeValues 把一个出站(或 endpoint)定义里按内核配置段的规则会抹去的字符串交给 add;
// 定义读不懂时略过(内核也用不上它,服务器地址与分享链接另由调用方收集)。
func addNodeValues(raw []byte, add func(string)) {
	dec := stdjson.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if dec.Decode(&v) != nil {
		return
	}
	scrubValue(v, false, inNode, "", func(s string) string {
		add(s)
		return s
	})
}

// scrubConfig 对内核配置 JSON 做兜底清洗:递归把 sensitiveKeys 的字符串值换成 settings.Redacted,
// 抹去 outbounds / endpoints 条目里的 nodeKeys、WireGuard 条目里的 wireGuardKeys、reality 对象里的 realityKeys
// 与 inbounds 条目 users 列表里的 name;最后把整份配置里等于地址表中
// 任一地址的字符串换成 settings.Redacted(字符串数组逐项,比较方式与生成器去敏相同,见 kconfig.AddressTable),
// 其余字符串里嵌着的地址按 MaskText 逐段换掉:节点的出站标签就是节点名,默认节点名(「trojan [2001:db8::7]:443」)
// 嵌着服务器地址,标签与引用它的地方换法相同,引用仍对得上。数字按原样保留。
func scrubConfig(raw []byte, addrs kconfig.AddressTable) ([]byte, error) {
	dec := stdjson.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	if root, ok := v.(map[string]any); ok {
		for k, x := range root {
			lk := strings.ToLower(k)
			sc := inOther
			switch lk {
			case "outbounds", "endpoints":
				sc = inNode
			case "inbounds":
				sc = inInbound
			}
			root[k] = scrubValue(x, sensitiveKeys[lk], sc, lk, redactString)
		}
	} else {
		v = scrubValue(v, false, inOther, "", redactString)
	}
	v = maskJSONText(addrs.Mask(v), addrs.MaskText)
	var out bytes.Buffer
	enc := stdjson.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSpace(out.Bytes()), nil
}

// redactString scrubConfig 的抹法:一律换成 settings.Redacted。
func redactString(string) string { return settings.Redacted }

// maskJSONText 把按 UseNumber 解出的 JSON 值里的每个字符串换成 f 的结果:对象逐层、数组逐项,键不动。
// 数字是 json.Number,不当字符串处理(maskStrings 会把它当字符串)。
func maskJSONText(v any, f func(string) string) any {
	switch t := v.(type) {
	case map[string]any:
		for k, x := range t {
			t[k] = maskJSONText(x, f)
		}
	case []any:
		for i, x := range t {
			t[i] = maskJSONText(x, f)
		}
	case string:
		return f(t)
	}
	return v
}

// scrubValue 清洗一个值。sensitive 表示它挂在要抹的键下(字符串与字符串数组抹去,对象则逐键再判);
// sc 是它所处的位置;key 是它挂在哪个键下(小写;数组的元素沿用数组的键,最外层为空);mask 给出要抹的非空字符串
// 换成什么(收集敏感原文时原样返回)。
func scrubValue(v any, sensitive bool, sc scope, key string, mask func(string) string) any {
	switch t := v.(type) {
	case map[string]any:
		if typ, _ := t["type"].(string); sc == inNode && strings.EqualFold(typ, "wireguard") {
			sc = inWireGuard
		}
		for k, x := range t {
			lk := strings.ToLower(k)
			child := sc
			if sc == inInbound && lk == "users" {
				child = inInboundUser
			}
			hide := sensitiveKeys[lk] ||
				((sc == inNode || sc == inWireGuard) && nodeKeys[lk]) ||
				(sc == inWireGuard && wireGuardKeys[lk]) ||
				(sc == inInboundUser && lk == "name") ||
				(key == "reality" && realityKeys[lk])
			t[k] = scrubValue(x, hide, child, lk, mask)
		}
		return t
	case []any:
		for i, x := range t {
			t[i] = scrubValue(x, sensitive, sc, key, mask)
		}
		return t
	case string:
		if sensitive && t != "" {
			return mask(t)
		}
		return t
	default:
		return v
	}
}
