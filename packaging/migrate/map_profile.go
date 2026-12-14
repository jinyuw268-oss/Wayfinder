package migrate

import (
	"encoding/json"
	"fmt"
	"net/netip"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"wayfinder/internal/model"
	"wayfinder/internal/settings"
)

var (
	knownPolicyFields = []string{"default", "domain", "domainKeyword", "domainSuffix", "icon", "id", "ipCidr", "name",
		"rulesets", "enabled"}
	// ruleSetRE 公共规则集名,如 geosite-cn、geoip-netflix、geosite-category-ai-!cn。
	ruleSetRE  = regexp.MustCompile(`^(geosite|geoip)-[0-9A-Za-z!@._+-]+$`)
	hostnameRE = regexp.MustCompile(`^[0-9A-Za-z]([0-9A-Za-z-]*[0-9A-Za-z])?(\.[0-9A-Za-z]([0-9A-Za-z-]*[0-9A-Za-z])?)*\.?$`)
)

func sortedMapKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func onOff(v bool) string {
	if v {
		return "开"
	}
	return "关"
}

// profileObject 读出后端设置;读不出时记一条未迁移并返回 nil。
func (b *builder) profileObject() object {
	raw, _ := b.raw(keyProfile)
	o, ok := decodeObject([]byte(raw))
	if !ok {
		b.unreadable("", "后端设置")
		return nil
	}
	return o
}

// profile 换算后端设置:分流、DNS、透明代理;测速地址由 probe 换算。
func (b *builder) profile(o object) {
	if o == nil {
		return
	}
	handled := map[string]bool{}
	use := func(keys ...string) {
		for _, k := range keys {
			handled[k] = true
		}
	}
	if r, ok := o.obj("routing"); ok {
		b.routing(r)
	}
	if v, ok := o.boolean("directForNodes"); ok {
		b.p.set(settings.SectionRouting, "订阅和节点站点直连", onOff(v), func(doc *settings.Document) {
			doc.Routing.SubscriptionSitesDirect = v
		})
	}
	if v, ok := o.boolean("directBypass"); ok {
		b.p.set(settings.SectionRouting, "直连不进内核", onOff(v), func(doc *settings.Document) {
			doc.Routing.DirectBypassKernel = v
		})
	}
	use("routing", "directForNodes", "directBypass")
	if d, ok := o.obj("dns"); ok {
		b.dns(d)
	}
	use("dns")
	b.tproxy(o)
	use("ipv6", "rejectQuic", "bypassPorts", "bypassPortsWhitelist", "bypassPortsMode", "tun")
	use("testUrl", "directTestUrl", "testExpectedStatus")
	b.unknownList(o, "servers", settings.SectionSharedServers, "共享网络")
	b.unknownList(o, "clientRoutes", settings.SectionTerminals, "终端分流")
	use("servers", "clientRoutes")
	if raw, ok := o["traffic"]; ok && !isEmptyJSON(raw) {
		b.p.skipped("", "流量统计的保留时长", "新面板没有对应设置")
	}
	if raw, ok := o["updates"]; ok && !isEmptyJSON(raw) {
		b.p.skipped("", "在线升级设置", "新面板只走本项目受控的升级路径，不迁移在线升级设置")
	}
	if raw, ok := o["ipv6Proxy"]; ok && !isEmptyJSON(raw) {
		b.p.skipped(settings.SectionTProxy, "IPv6 代理方式", "旧值的含义无法确定，未迁移")
	}
	use("traffic", "updates", "ipv6Proxy")
	for _, k := range o.sortedKeys() {
		if !handled[k] && !isEmptyJSON(o[k]) {
			b.p.skipped("", "后端设置"+quoted(k), "无法对应，未迁移")
		}
	}
}

// unknownList 旧数据里有、但结构无法确定的列表:有内容时逐个记为未迁移。
func (b *builder) unknownList(o object, key string, section settings.Section, label string) {
	arr, _ := o.array(key)
	for i := range arr {
		b.p.skipped(section, fmt.Sprintf("%s第 %d 项", label, i+1), "旧数据的结构无法确定，请在新面板里重新设置")
	}
}

func (b *builder) routing(r object) {
	arr, _ := r.array("policies")
	names := map[string]bool{}
	for i, el := range arr {
		o, ok := decodeObject(el)
		if !ok {
			b.p.skipped(settings.SectionRouting, fmt.Sprintf("第 %d 个分流条目", i+1), "不是 JSON 对象")
			continue
		}
		name := o.str("name")
		if name == "" {
			b.p.skipped(settings.SectionRouting, fmt.Sprintf("第 %d 个分流条目", i+1), "没有名字")
			continue
		}
		label := "分流" + quoted(name)
		if names[name] {
			b.p.skipped(settings.SectionRouting, label, "与前面的分流条目重名")
			continue
		}
		names[name] = true
		if o.str("icon") != "" {
			b.iconCount++
		}
		match, notes := routeMatch(o)
		if matchEmpty(match) {
			b.selUsed[name] = true
			b.p.skipped(settings.SectionRouting, label, joinNotes(append([]string{"没有可迁移的匹配条件"}, notes...)...))
			continue
		}
		enabled := true
		if v, ok := o.boolean("enabled"); ok {
			enabled = v
		}
		r, why := b.chosenExit(name, o.str("default"))
		sets := checkRuleSets(match.RuleSets, r.ok && r.ref.Kind == model.RefDirect)
		match.RuleSets = sets.kept
		if matchEmpty(match) {
			if reason := sets.manualReason(false); reason != "" {
				i := b.p.manual(settings.SectionRouting, label, joinNotes(append([]string{reason}, notes...)...))
				b.p.ruleSetManual = append(b.p.ruleSetManual, i)
			} else {
				b.p.skipped(settings.SectionRouting, label, joinNotes(append([]string{sets.note(), "条目没有别的匹配条件，不需要迁移"}, notes...)...))
			}
			continue
		}
		exit := r.ref
		var head []string
		if r.ok {
			head = append(head, "出口："+r.desc, why)
			if !enabled {
				head = append(head, "已停用")
			}
		} else {
			enabled, exit = false, model.ExitRef{Kind: model.RefDirect}
			head = append(head, why, "条目已停用，请在新面板里重新选择出口")
		}
		notes = append(append(head, notes...), sets.note())
		if extra := o.extraFields(knownPolicyFields...); len(extra) > 0 {
			notes = append(notes, "字段 "+strings.Join(extra, "、")+" 未迁移")
		}
		id := b.entryIDs.take(o.str("id"))
		b.p.entries = append(b.p.entries, model.RoutingEntry{ID: id, Name: name, Enabled: enabled, Exit: exit, Match: match})
		b.p.entryItem[id] = b.p.migrated(settings.SectionRouting, label, joinNotes(notes...))
		if reason := sets.manualReason(true); reason != "" {
			b.p.ruleSetManual = append(b.p.ruleSetManual, b.p.manual(settings.SectionRouting, label+"的规则集", reason))
		}
	}

	fbName, fbDefault := r.str("fallbackName"), r.str("fallbackDefault")
	if fbName != "" || fbDefault != "" {
		res, why := b.chosenExit(fbName, fbDefault)
		if res.ok {
			ref := res.ref
			b.p.fallback = &ref
			b.p.migrated(settings.SectionRouting, "分流兜底出口", joinNotes("出口："+res.desc, why))
		} else {
			b.p.skipped(settings.SectionRouting, "分流兜底出口", why)
		}
	}
	if r.str("fallbackIcon") != "" {
		b.iconCount++
	}
	for _, k := range r.extraFields("policies", "fallbackDefault", "fallbackIcon", "fallbackName") {
		b.p.skipped(settings.SectionRouting, "分流设置"+quoted(k), "无法对应，未迁移")
	}
}

func matchEmpty(m model.RouteMatch) bool {
	return len(m.RuleSets)+len(m.Domains)+len(m.DomainSuffixes)+len(m.DomainKeywords)+len(m.DomainRegexes)+
		len(m.IPCIDRs)+len(m.Ports) == 0
}

// routeMatch 换算分流条目的匹配条件;写法不对的规则集名与网段丢弃并说明。
func routeMatch(o object) (model.RouteMatch, []string) {
	var m model.RouteMatch
	var notes []string
	badSets := 0
	for _, rs := range o.strs("rulesets") {
		if ruleSetRE.MatchString(rs) {
			m.RuleSets = append(m.RuleSets, rs)
		} else {
			badSets++
		}
	}
	m.Domains = o.strs("domain")
	m.DomainSuffixes = o.strs("domainSuffix")
	m.DomainKeywords = o.strs("domainKeyword")
	badCIDRs := 0
	for _, c := range o.strs("ipCidr") {
		if p, ok := normalizeCIDR(c); ok {
			m.IPCIDRs = append(m.IPCIDRs, p)
		} else {
			badCIDRs++
		}
	}
	if badSets > 0 {
		notes = append(notes, fmt.Sprintf("%d 个规则集名不是公共规则集的写法，未迁移", badSets))
	}
	if badCIDRs > 0 {
		notes = append(notes, fmt.Sprintf("%d 个网段写法不对，未迁移", badCIDRs))
	}
	return m, notes
}

// normalizeCIDR 网段原样保留;单个地址写成 /32 或 /128。
func normalizeCIDR(s string) (string, bool) {
	if p, err := netip.ParsePrefix(s); err == nil {
		return p.String(), true
	}
	if a, err := netip.ParseAddr(s); err == nil {
		return netip.PrefixFrom(a, a.BitLen()).String(), true
	}
	return "", false
}

func (b *builder) dns(d object) {
	if mode := d.str("mode"); mode != "" {
		if mode == "hijack" {
			b.p.set(settings.SectionDNS, "DNS 劫持", "开：局域网的 DNS 查询交给内核", func(doc *settings.Document) {
				doc.DNS.Hijack = true
			})
		} else {
			b.p.skipped(settings.SectionDNS, "DNS 接管方式", "旧值"+quoted(mode)+"无法对应，未迁移")
		}
	}
	if v, ok := d.boolean("fakeIpForProxy"); ok {
		b.p.set(settings.SectionDNS, "FakeIP", onOff(v), func(doc *settings.Document) { doc.DNS.FakeIP.Enabled = v })
	}
	b.dnsServers(d, "direct", "直连 DNS", func(doc *settings.Document, list []settings.DNSServer) {
		doc.DNS.DirectServers = list
	})
	b.dnsServers(d, "proxy", "代理 DNS", func(doc *settings.Document, list []settings.DNSServer) {
		doc.DNS.ProxyServers = list
	})
	if v, ok := d.boolean("split"); ok && !v {
		b.p.skipped(settings.SectionDNS, "关闭 DNS 分流", "新面板总是分开使用代理 DNS 与直连 DNS")
	}
	if rw, ok := d.obj("rewrite"); ok {
		b.dnsRewrites(rw)
	}
	if d.str("region") != "" {
		b.p.skipped(settings.SectionDNS, "DNS 区域", "旧值的含义无法确定，未迁移")
	}
	known := []string{"mode", "fakeIpForProxy", "direct", "directProtocol", "directPort", "directExtras", "proxy",
		"proxyProtocol", "proxyPort", "proxyExtras", "split", "rewrite", "region"}
	for _, k := range d.extraFields(known...) {
		b.p.skipped(settings.SectionDNS, "DNS 设置"+quoted(k), "无法对应，未迁移")
	}
}

// 新面板 DNS 改写的上限(internal/dns 保存时的校验):条数与每条的地址数。
const (
	maxRewrites         = 256
	maxRewriteAddresses = 8
)

var knownRewriteFields = []string{"addresses", "domain", "enabled", "id", "note", "source"}

// dnsRewrites 换算旧的 DNS 改写规则。旧规则里 source 是被查询的域名(完整匹配),addresses 是回答的地址,domain 是
// 改写成的另一个域名(没有地址时用它)。新面板的 DNS 改写只支持「域名 → 地址」(需求 8.7):有地址的照常迁移,保持原顺序
// 与停用状态;只改写成另一个域名的,上游内核只能回一条 CNAME、不会替终端查询目标域名,这一版不支持,列为需要手动处理,
// 说明里指向需求 8.7。
// 迁移写入不经保存校验,所以这里的检查与面板保存时一致或更严(域名只收 ASCII 主机名),写进去的条目生成配置时不会出错。
func (b *builder) dnsRewrites(rw object) {
	arr, _ := rw.array("rules")
	var list []settings.DNSRewrite
	var shown, details []string
	disabled := 0
	seen := map[string]bool{}
	for i, el := range arr {
		o, ok := decodeObject(el)
		if !ok {
			b.p.skipped(settings.SectionDNS, fmt.Sprintf("第 %d 条 DNS 改写规则", i+1), "不是 JSON 对象")
			continue
		}
		source := strings.ToLower(strings.TrimSuffix(o.str("source"), "."))
		label := "DNS 改写" + quoted(source)
		if source == "" {
			b.p.skipped(settings.SectionDNS, fmt.Sprintf("第 %d 条 DNS 改写规则", i+1), "没有要改写的域名")
			continue
		}
		if !rewriteDomainOK(source) {
			b.p.skipped(settings.SectionDNS, label, "域名的写法无法换算，请在「设置 → DNS 设置 → DNS 改写」里重新添加")
			continue
		}
		if seen[source] {
			b.p.skipped(settings.SectionDNS, label, "与前面的改写规则域名相同（只有前一条生效）")
			continue
		}
		var addrs []string
		var notes []string
		bad := 0
		for _, s := range o.strs("addresses") {
			a, err := netip.ParseAddr(s)
			if err != nil || a.Zone() != "" {
				bad++
				continue
			}
			if a = a.Unmap(); !contains(addrs, a.String()) {
				addrs = append(addrs, a.String())
			}
		}
		if bad > 0 {
			notes = append(notes, fmt.Sprintf("%d 个地址写法不对，未迁移", bad))
		}
		if len(addrs) > maxRewriteAddresses {
			notes = append(notes, fmt.Sprintf("新面板每条最多 %d 个地址，只迁移前 %d 个", maxRewriteAddresses, maxRewriteAddresses))
			addrs = addrs[:maxRewriteAddresses]
		}
		target := o.str("domain")
		if len(addrs) == 0 {
			if target != "" {
				b.p.manual(settings.SectionDNS, label, joinNotes(append(notes,
					"旧规则把它改写成另一个域名"+quoted(target)+"；这一版的 DNS 改写只支持「域名 → 地址」，不支持改写成另一个域名"+
						"（上游内核只能回一条 CNAME，不会替设备查询目标域名；说明见 docs/requirements.md 需求 8.7），没有迁移。"+
						"请查到目标域名的地址后，在「设置 → DNS 设置 → DNS 改写」里按地址添加")...))
			} else {
				b.p.skipped(settings.SectionDNS, label, joinNotes(append(notes, "没有可用的地址")...))
			}
			continue
		}
		if len(list) == maxRewrites {
			b.p.skipped(settings.SectionDNS, label, fmt.Sprintf("新面板最多 %d 条 DNS 改写，超出的未迁移", maxRewrites))
			continue
		}
		seen[source] = true
		enabled := true
		if v, ok := o.boolean("enabled"); ok {
			enabled = v
		}
		if !enabled {
			disabled++
		}
		if target != "" && target != source {
			notes = append(notes, "旧规则另写了改写成的域名"+quoted(target)+"，新面板按地址回答")
		}
		if o.str("note") != "" {
			notes = append(notes, "备注未迁移（新面板没有备注项）")
		}
		if extra := o.extraFields(knownRewriteFields...); len(extra) > 0 {
			notes = append(notes, "字段 "+strings.Join(extra, "、")+" 未迁移")
		}
		if len(notes) > 0 {
			details = append(details, quoted(source)+"："+strings.Join(notes, "，"))
		}
		list = append(list, settings.DNSRewrite{Domain: source, Match: settings.RewriteExact, Addresses: addrs, Enabled: enabled})
		shown = append(shown, source)
	}
	for _, k := range rw.extraFields("rules", "initialized") {
		b.p.skipped(settings.SectionDNS, "DNS 改写设置"+quoted(k), "无法对应，未迁移")
	}
	if len(list) == 0 {
		return
	}
	notes := []string{"完整匹配：" + listNames(shown, 5), "保持原顺序"}
	if disabled > 0 {
		notes = append(notes, fmt.Sprintf("其中 %d 条已停用", disabled))
	}
	notes = append(notes, details...)
	b.p.set(settings.SectionDNS, fmt.Sprintf("DNS 改写规则 %d 条", len(list)), joinNotes(notes...), func(doc *settings.Document) {
		doc.DNS.Rewrites = list
	})
}

// rewriteDomainOK 迁移收下的 DNS 改写域名:ASCII 主机名(hostnameRE、已转小写、去掉末尾的点),每段不超过 63 个字符、
// 总长不超过 253,不是 IP,不含国际化域名的「xn--」段。都比面板保存时的检查更严:通过的写法面板一定接受。
func rewriteDomainOK(s string) bool {
	if len(s) > 253 || !hostnameRE.MatchString(s) {
		return false
	}
	if _, err := netip.ParseAddr(s); err == nil {
		return false
	}
	for _, label := range strings.Split(s, ".") {
		if len(label) > 63 || strings.HasPrefix(label, "xn--") {
			return false
		}
	}
	return true
}

// dnsServers 换算一类 DNS:主地址 <kind>、协议 <kind>Protocol、端口 <kind>Port,附加地址 <kind>Extras。
func (b *builder) dnsServers(d object, kind, label string, put func(*settings.Document, []settings.DNSServer)) {
	host := d.str(kind)
	extras, _ := d.array(kind + "Extras")
	if host == "" && len(extras) == 0 {
		return
	}
	var list []settings.DNSServer
	var shown, notes []string
	addAddr := func(a string) {
		list = append(list, settings.DNSServer{Address: a})
		shown = append(shown, dnsShown(a))
	}
	if host != "" {
		port, _ := d.integer(kind + "Port")
		if a, why := dnsAddress(host, d.str(kind+"Protocol"), port); why == "" {
			addAddr(a)
		} else {
			notes = append(notes, "主地址"+why)
		}
	}
	badExtras := 0
	for _, raw := range extras {
		var s string
		if err := json.Unmarshal(raw, &s); err == nil {
			if a, why := dnsAddress(s, "", 0); why == "" {
				addAddr(a)
				continue
			}
		}
		badExtras++
	}
	if badExtras > 0 {
		notes = append(notes, fmt.Sprintf("%d 个附加地址的结构无法确定，未迁移", badExtras))
	}
	if len(list) == 0 {
		b.p.skipped(settings.SectionDNS, label, joinNotes(append(notes, "保留新面板默认的设置，需要时请在「设置 → DNS 设置」里修改")...))
		return
	}
	head := []string{"地址：" + strings.Join(shown, "、")}
	if kind == "proxy" {
		// 旧数据里没有代理 DNS 的出口设置:出口留空,按面板的规则经首个代理组查询。
		head = append(head, "出口：旧数据里没有这项设置，迁移后经首个代理组查询")
	}
	b.p.set(settings.SectionDNS, label, joinNotes(append(head, notes...)...),
		func(doc *settings.Document) { put(doc, list) })
}

// plainTokenRE 可以原样写进说明的短记号(接口名、协议名一类),不含地址里可能带的路径或令牌。
var plainTokenRE = regexp.MustCompile(`^[0-9A-Za-z_-]{1,32}$`)

// shownToken 记号符合 plainTokenRE 时写成「记号」,否则不写出原文。
func shownToken(s string) string {
	if plainTokenRE.MatchString(s) {
		return quoted(s)
	}
	return ""
}

// dnsAddress 把旧数据的「地址 + 协议 + 端口」换算成新面板的 DNS 地址写法;换算不了时 why 为接在「主地址」后面的原因
// (不含地址原文)。DoH / HTTP3 需要路径,旧数据里没有,不换算:猜错路径会让这类 DNS 整个失败,不如保留新面板默认的设置。
func dnsAddress(host, proto string, port int64) (addr, why string) {
	host = strings.TrimSpace(host)
	if strings.Contains(host, "://") {
		u, err := url.Parse(host)
		if err != nil || u.Hostname() == "" {
			return "", "的写法不对"
		}
		switch u.Scheme {
		case "udp", "tcp", "tls", "https", "quic", "h3":
			return host, ""
		}
		return "", "的协议" + shownToken(u.Scheme) + "无法对应"
	}
	ip, err := netip.ParseAddr(host)
	isIP := err == nil
	// 非 IP 的地址必须是带点的域名。单标签记号(如 wan / lan / dhcp 这类接口别名)不是
	// DNS 服务器地址,含义无法确定,不猜,交给调用方记为未迁移。
	if !isIP && !hostnameRE.MatchString(host) {
		return "", "不是 IP 或域名的写法"
	}
	if !isIP && !strings.Contains(host, ".") {
		return "", shownToken(host) + "不是 IP 或带点的域名，像是接口名，含义无法确定"
	}
	scheme, defPort := "", int64(53)
	switch strings.ToLower(proto) {
	case "", "udp":
		scheme = "udp"
	case "tcp":
		scheme = "tcp"
	case "tls", "dot":
		scheme, defPort = "tls", 853
	case "quic", "doq":
		scheme, defPort = "quic", 853
	case "https", "doh", "h3", "http3", "doh3":
		return "", "用的协议" + shownToken(proto) + "要有路径，旧数据里没有路径，无法确定完整地址"
	default:
		return "", "用的协议" + shownToken(proto) + "无法对应"
	}
	if port < 0 || port > 65535 {
		return "", "的端口超出范围"
	}
	if scheme == "udp" && (port == 0 || port == defPort) && isIP {
		return host, ""
	}
	hp := host
	if isIP && ip.Is6() {
		hp = "[" + host + "]"
	}
	if port != 0 && port != defPort {
		hp += ":" + strconv.FormatInt(port, 10)
	}
	return scheme + "://" + hp, ""
}

// dnsShown DNS 地址的显示形式:网址只留协议与主机名。
func dnsShown(a string) string {
	if !strings.Contains(a, "://") {
		return a
	}
	u, err := url.Parse(a)
	if err != nil {
		return "（地址）"
	}
	return u.Scheme + "://" + u.Hostname()
}

func (b *builder) tproxy(o object) {
	if v, ok := o.boolean("ipv6"); ok {
		b.p.set(settings.SectionTProxy, "透明代理 IPv6", onOff(v), func(doc *settings.Document) { doc.TProxy.IPv6 = v })
	}
	if v, ok := o.boolean("rejectQuic"); ok {
		b.p.set(settings.SectionTProxy, "屏蔽 QUIC", onOff(v), func(doc *settings.Document) { doc.TProxy.BlockQUIC = v })
	}
	b.portFilter(o)
	if t, ok := o.obj("tun"); ok {
		b.tun(t)
	}
}

func (b *builder) portFilter(o object) {
	mode, black, white := o.str("bypassPortsMode"), o.str("bypassPorts"), o.str("bypassPortsWhitelist")
	if mode == "" && black == "" && white == "" {
		return
	}
	const label = "进内核的端口"
	put := func(note string, f settings.PortFilter) {
		b.p.set(settings.SectionTProxy, label, note, func(doc *settings.Document) { doc.TProxy.PortFilter = f })
	}
	switch mode {
	case "blacklist", "":
		if black == "" {
			put("全部端口进内核", settings.PortFilter{Mode: settings.PortsAll})
		} else if ports, ok := normalizePorts(black); ok {
			put("黑名单："+ports+" 在入口放行", settings.PortFilter{Mode: settings.PortsBlacklist, Ports: ports})
		} else {
			b.p.skipped(settings.SectionTProxy, label, "端口的写法无法换算")
		}
	case "whitelist":
		if white == "" {
			b.p.skipped(settings.SectionTProxy, label, "白名单为空，含义无法确定，保留新面板默认的设置")
		} else if ports, ok := normalizePorts(white); ok {
			put("白名单：只有 "+ports+" 进内核", settings.PortFilter{Mode: settings.PortsWhitelist, Ports: ports})
		} else {
			b.p.skipped(settings.SectionTProxy, label, "端口的写法无法换算")
		}
	default:
		b.p.skipped(settings.SectionTProxy, label, "筛选方式"+quoted(mode)+"无法对应")
	}
}

// normalizePorts 把「22, 80 443,8000-8100」换算成「22,80,443,8000-8100」;有一项不对即失败。
func normalizePorts(s string) (string, bool) {
	fields := strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == '，' || r == ' ' || r == '\t' || r == ';' })
	var out []string
	for _, f := range fields {
		lo, hi, isRange := strings.Cut(f, "-")
		a, err1 := strconv.Atoi(lo)
		b := a
		var err2 error
		if isRange {
			b, err2 = strconv.Atoi(hi)
		}
		if err1 != nil || err2 != nil || a < 1 || b > 65535 || a > b {
			return "", false
		}
		if isRange {
			out = append(out, fmt.Sprintf("%d-%d", a, b))
		} else {
			out = append(out, strconv.Itoa(a))
		}
	}
	return strings.Join(out, ","), len(out) > 0
}

func (b *builder) tun(t object) {
	if v, ok := t.boolean("autoRedirect"); ok {
		mode, desc := model.TProxyTun, "纯 tun"
		if v {
			mode, desc = model.TProxyAutoRedirect, "auto_redirect"
		}
		b.p.set(settings.SectionTProxy, "透明代理方式", desc, func(doc *settings.Document) { doc.TProxy.Mode = mode })
	}
	if s := t.str("stack"); s != "" {
		if contains([]string{"system", "gvisor", "mixed"}, s) {
			b.p.set(settings.SectionTProxy, "TUN 协议栈", s, func(doc *settings.Document) { doc.TProxy.Tun.Stack = s })
		} else {
			b.p.skipped(settings.SectionTProxy, "TUN 协议栈", "旧值"+quoted(s)+"无法对应")
		}
	}
	if n, ok := t.integer("mtu"); ok && n != 0 {
		if n >= 576 && n <= 65535 {
			mtu := int(n)
			b.p.set(settings.SectionTProxy, "TUN MTU", strconv.Itoa(mtu), func(doc *settings.Document) { doc.TProxy.Tun.MTU = mtu })
		} else {
			b.p.skipped(settings.SectionTProxy, "TUN MTU", "取值超出范围")
		}
	}
	if n, ok := t.integer("tcpMss"); ok && n != 0 {
		b.p.skipped(settings.SectionTProxy, "TUN TCP MSS", "新面板没有对应设置")
	}
	for _, k := range t.extraFields("autoRedirect", "stack", "mtu", "tcpMss") {
		b.p.skipped(settings.SectionTProxy, "TUN 设置"+quoted(k), "无法对应，未迁移")
	}
}

// 迁移会写入的数值设置在新面板里的取值范围,与面板保存设置时的校验一致(全局测速设置见 internal/probe 的
// checkSettings,节点组的测速参数见 internal/outbound 的 checkProbe)。迁移经 Store.Update 写入、不经这些校验,
// 所以在这里先对齐:旧值在旧面板自己的范围内、只是超出新范围时,取最近的边界迁移,并在条目说明里写明原值与范围
// (超时、间隔、容差都是越大越宽松,夹到边界最接近原来的意图,改用新面板的默认值反而离得更远);旧值连旧面板的
// 范围都不合时来历不明,不迁移并写明原因。
const (
	probeTimeoutMinMs, probeTimeoutMaxMs     = 500, 30000
	legacyTimeoutMinMs, legacyTimeoutMaxMs   = 100, 120000
	groupIntervalMinSec, groupIntervalMaxSec = 10, 86400
	groupToleranceMaxMs                      = 10000
	legacyToleranceMaxMs                     = 60000
)

// clampNote 把 v 夹到 [lo, hi];夹过时另返回一句说明,如「旧值 60000 毫秒超出新面板的范围 500–30000 毫秒,
// 按 30000 毫秒迁移」。
func clampNote(v, lo, hi int, unit string) (int, string) {
	c := min(max(v, lo), hi)
	if c == v {
		return v, ""
	}
	return c, fmt.Sprintf("旧值 %d %s超出新面板的范围 %d–%d %s，按 %d %s迁移", v, unit, lo, hi, unit, c, unit)
}

// probe 换算全局测速设置:后端设置里的测速地址优先,没有时用界面偏好里的。
func (b *builder) probe(o object) {
	cfgText := func(name string) string {
		v, _ := b.cfg(name)
		return textValue(v)
	}
	uiURL, uiDomestic := cfgText("speedtest-url"), cfgText("direct-test-url")
	b.probeURL("测速地址", o.str("testUrl"), uiURL, func(doc *settings.Document, u string) { doc.Probe.URL = u })
	b.probeURL("国内测速地址", o.str("directTestUrl"), uiDomestic, func(doc *settings.Document, u string) {
		doc.Probe.DomesticURL = u
	})
	if s := o.str("testExpectedStatus"); s != "" {
		if acceptStatusRE.MatchString(s) {
			b.p.set(settings.SectionProbe, "测速可接受状态码", s, func(doc *settings.Document) { doc.Probe.AcceptStatus = s })
		} else {
			b.p.skipped(settings.SectionProbe, "测速可接受状态码", "写法无法对应")
		}
	}
	if v, ok := b.cfg("speedtest-timeout"); ok {
		if n, ok := intValue(v); ok && n >= legacyTimeoutMinMs && n <= legacyTimeoutMaxMs {
			ms, note := clampNote(int(n), probeTimeoutMinMs, probeTimeoutMaxMs, "毫秒")
			b.p.set(settings.SectionProbe, "测速超时", joinNotes(fmt.Sprintf("%d 毫秒", ms), note), func(doc *settings.Document) {
				doc.Probe.TimeoutMs = ms
			})
		} else {
			b.p.skipped(settings.SectionProbe, "测速超时", "取值无法换算")
		}
	}
}

func (b *builder) probeURL(label, backend, ui string, put func(*settings.Document, string)) {
	var u, note string
	switch {
	case httpURL(backend):
		u, note = backend, "地址："+hostOf(backend)
		if ui != "" && ui != backend {
			note += "；界面偏好里另有一个不同的测速地址，采用后端设置里的"
		}
	case httpURL(ui):
		u, note = ui, "地址："+hostOf(ui)+"（取自界面偏好）"
	case backend != "" || ui != "":
		b.p.skipped(settings.SectionProbe, label, "不是 http / https 链接")
		return
	default:
		return
	}
	b.p.set(settings.SectionProbe, label, note, func(doc *settings.Document) { put(doc, u) })
}

// fontFor 把旧字体设置换算成新面板的三种系统字体族(system / serif / mono)。
// 只认通用字体族关键字;具体字体名(如某款无衬线字体的品牌名)无法可靠归类,记为未迁移,不去猜。
func fontFor(name string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "system", "system-ui", "ui-sans-serif", "sans", "sans-serif":
		return "system", true
	case "serif", "ui-serif":
		return "serif", true
	case "mono", "monospace", "ui-monospace":
		return "mono", true
	}
	return "", false
}

var runtimeEntries = map[string]struct {
	section      settings.Section
	name, reason string
}{
	"clash-secret":      {settings.SectionKernel, "内核接口密钥", "新面板首次启动时生成新的密钥"},
	"session-secret":    {settings.SectionAuth, "会话签名密钥", "迁移后需要重新登录"},
	"sessions":          {settings.SectionAuth, "登录会话", "迁移后需要重新登录"},
	"latency-history":   {settings.SectionProbe, "延迟历史", "新面板重新测速"},
	"failover-state":    {settings.SectionGroups, "故障转移状态", "运行状态，新面板重新判断"},
	"deploy-state":      {settings.SectionKernel, "部署状态", "运行状态，不迁移"},
	"dns-region-detect": {settings.SectionDNS, "DNS 区域检测结果", "运行状态，新面板重新检测"},
}

// config 换算界面偏好:字体、配色;访问密码不迁移;其余界面偏好记为未迁移。测速相关的条目由 probe 处理。
func (b *builder) config() {
	if v, ok := b.cfg("font"); ok {
		name := textValue(v)
		if f, ok := fontFor(name); ok {
			b.p.set(settings.SectionPanel, "界面字体", f, func(doc *settings.Document) { doc.Panel.Font = settings.PanelFont(f) })
		} else {
			b.p.skipped(settings.SectionPanel, "界面字体", "字体"+quoted(name)+"无法对应")
		}
	}
	mode, hasMode := b.cfg("theme-mode")
	auto, hasAuto := b.cfg("auto-theme")
	if hasMode || hasAuto {
		autoOn, _ := boolValue(auto)
		theme := ""
		switch m := textValue(mode); {
		case autoOn || m == "auto" || m == "system":
			theme = "system"
		case m == "light" || m == "dark":
			theme = m
		}
		if theme != "" {
			b.p.set(settings.SectionPanel, "界面配色", theme, func(doc *settings.Document) { doc.Panel.Theme = settings.PanelTheme(theme) })
		} else {
			b.p.skipped(settings.SectionPanel, "界面配色", "旧值无法对应")
		}
	}
	if _, ok := b.cfg("access-password"); ok {
		b.p.skipped(settings.SectionAuth, "访问密码", "新面板首次打开时重新设置访问密码")
	}
	if _, ok := b.cfg("access-password-enabled"); ok {
		b.p.skipped(settings.SectionAuth, "访问密码开关", "新面板总是要求访问密码")
	}
	for _, k := range sortedMapKeys(b.src.kv) {
		name, ok := strings.CutPrefix(k, configPrefix)
		if !ok || b.consumed[k] || (b.src.prefix != "" && strings.HasPrefix(k, b.src.prefix)) {
			continue
		}
		b.consumed[k] = true
		i := b.p.skipped(settings.SectionPanel, "界面偏好"+quoted(name), "新面板没有对应设置")
		b.p.items[i].bucket, b.p.items[i].short = "界面偏好", name
	}
}

// leftovers 其余条目、值不是文本的条目、图标与其他数据表。
func (b *builder) leftovers() {
	for _, k := range sortedMapKeys(b.src.kv) {
		if strings.HasPrefix(k, configPrefix) && !(b.src.prefix != "" && strings.HasPrefix(k, b.src.prefix)) {
			continue
		}
		name, inNS := strings.CutPrefix(k, b.src.prefix)
		switch {
		case inNS && b.consumed[name]:
		case inNS:
			if r, ok := runtimeEntries[name]; ok {
				b.p.skipped(r.section, r.name, r.reason)
			} else {
				b.p.skipped("", "旧面板内部条目"+quoted(name), "无法对应，不迁移")
			}
		case k == "__background_image__":
			b.p.skipped(settings.SectionPanel, "背景图", "新面板不支持自定义背景图")
		default:
			b.p.skipped("", "条目"+quoted(k), "无法对应，不迁移")
		}
	}
	for _, k := range b.src.nonText {
		if name, ok := strings.CutPrefix(k, b.src.prefix); ok {
			k = name
		}
		b.p.skipped("", "条目"+quoted(k), "值不是文本，无法读取")
	}
	if b.iconCount > 0 {
		b.p.skipped(settings.SectionPanel, fmt.Sprintf("节点组与分流的自定义图标 %d 个", b.iconCount), "新面板不支持自定义图标")
	}
	for _, t := range b.src.tables {
		b.p.skipped("", "数据表"+quoted(t), "只迁移键值表里的设置，统计与记录数据不迁移")
	}
}
