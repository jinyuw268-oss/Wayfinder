package routing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"wayfinder/internal/kconfig"
	"wayfinder/internal/model"
	"wayfinder/internal/ports"
	"wayfinder/internal/settings"
)

// minRuleSetIntervalMin 规则集按间隔更新时的最短间隔(分钟):上游规则集每天发布一次,更密没有意义。
const minRuleSetIntervalMin = 60

var clockRE = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)

// fieldPath 拼出 bad_request 的字段路径;prefix 为空时就是 name。
func fieldPath(prefix, name string) string {
	if prefix == "" {
		return name
	}
	return prefix + "." + name
}

// nodesFor 请求里有节点引用时取当前节点(按 id),没有时返回空表。节点要在 Store.Update 之前取:
// 节点来源会读设置,在 Update 的 fn 里调用会卡住。拿不到节点来源时如实返回它的错误。
func nodesFor(ctx context.Context, refs ...model.MemberRef) (map[string]*ports.NodeDefinition, error) {
	if !slices.ContainsFunc(refs, func(r model.MemberRef) bool { return r.Kind == model.RefNode }) {
		return map[string]*ports.NodeDefinition{}, nil
	}
	return currentNodes(ctx)
}

// currentNodes 当前全部节点,按 id。
func currentNodes(ctx context.Context) (map[string]*ports.NodeDefinition, error) {
	src, err := ports.Use[ports.NodeSource](ctx)
	if err != nil {
		return nil, err
	}
	defs, err := src.Nodes(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]*ports.NodeDefinition, len(defs))
	for i := range defs {
		out[defs[i].Node.ID] = &defs[i]
	}
	return out, nil
}

// refChecker 校验对节点 / 组 / 链的引用:组与链查 doc(Update 里的副本),节点查事先取好的 nodes。
type refChecker struct {
	doc   *settings.Document
	nodes map[string]*ports.NodeDefinition
}

func (c *refChecker) exists(ref model.MemberRef) bool {
	switch ref.Kind {
	case model.RefGroup:
		return slices.ContainsFunc(c.doc.Groups, func(g model.Group) bool { return g.ID == ref.ID })
	case model.RefChain:
		return slices.ContainsFunc(c.doc.Chains, func(ch model.Chain) bool { return ch.ID == ref.ID })
	case model.RefNode:
		return c.nodes[ref.ID] != nil
	}
	return false
}

// exit 校验出口引用:直连 / 拒绝不带 id;节点、组、链必须存在。
func (c *refChecker) exit(field string, ref model.ExitRef) error {
	switch ref.Kind {
	case model.RefDirect, model.RefReject:
		if ref.ID != "" {
			return badField(field+".id", "直连与拒绝不带 id")
		}
		return nil
	case model.RefNode, model.RefGroup, model.RefChain:
		if ref.ID == "" {
			return badField(field+".id", "缺少引用对象的 id")
		}
		if !c.exists(ref) {
			return badField(field, "引用的%s不存在：%s", refKindText(ref.Kind), ref.ID)
		}
		return nil
	}
	return badField(field+".kind", "应为 node、group、chain、direct 或 reject")
}

func refKindText(k model.RefKind) string {
	switch k {
	case model.RefNode:
		return "节点"
	case model.RefGroup:
		return "节点组"
	case model.RefChain:
		return "链式代理"
	}
	return "对象"
}

// routing 校验整体替换的目标分流设置,并规范成保存的形态:去掉首尾空白、给没有 id 的新条目生成 id、
// 内置标记以已保存的为准(客户端给的忽略)。old 是当前保存的设置:其中的内置条目不得删除,
// 名称与匹配条件也不得修改(可改出口、开关与顺序,需要原样时用「恢复默认」)。
func (c *refChecker) routing(r *settings.Routing, old settings.Routing) error {
	switch r.EntryMode {
	case model.EntryWhitelist, model.EntryBlacklist:
	default:
		return badField("entryMode", "应为 whitelist 或 blacklist")
	}
	if r.EntryMode == model.EntryWhitelist && c.doc.TProxy.Mode != model.TProxyOff && !c.doc.DNS.FakeIP.Enabled {
		return badField("entryMode", "入口白名单需要先在 DNS 设置里开启 FakeIP：否则按域名走代理的网站拿到的是真实地址，在透明代理入口就被放行、不会进内核")
	}
	if r.EntryMode == model.EntryWhitelist && c.doc.TProxy.Mode != model.TProxyOff && !c.doc.DNS.Hijack {
		return badField("entryMode", "入口白名单需要先在 DNS 设置里开启 DNS 劫持：关闭劫持时终端的 DNS 查询不进内核、拿不到 FakeIP 地址，按域名走代理的网站在透明代理入口就被放行、不会进内核")
	}
	if r.Entries == nil {
		r.Entries = []model.RoutingEntry{}
	}
	builtin := map[string]model.RoutingEntry{}
	for _, e := range old.Entries {
		if e.Builtin {
			builtin[e.ID] = e
		}
	}
	taken := func(id string) bool {
		return slices.ContainsFunc(r.Entries, func(e model.RoutingEntry) bool { return e.ID == id })
	}
	seen := map[string]bool{}
	for i := range r.Entries {
		e := &r.Entries[i]
		field := fmt.Sprintf("entries[%d]", i)
		switch {
		case e.ID == "":
			e.ID = newID(taken)
		case !validID(e.ID):
			return badField(field+".id", "只能含字母、数字、- 与 _，不超过 64 个字符")
		case seen[e.ID]:
			return badField(field+".id", "与前面的条目重复：%s", e.ID)
		}
		seen[e.ID] = true
		name, err := cleanName(field+".name", e.Name)
		if err != nil {
			return err
		}
		e.Name = name
		if err := checkMatch(field+".match", &e.Match); err != nil {
			return err
		}
		b, isBuiltin := builtin[e.ID]
		e.Builtin = isBuiltin
		if isBuiltin {
			if e.Name != b.Name {
				return badField(field+".name", "内置条目不能改名（原名「%s」）", b.Name)
			}
			if !sameMatch(e.Match, b.Match) {
				return badField(field+".match", "内置条目的匹配条件不能修改；需要原样时可恢复默认")
			}
		}
		if err := c.exit(field+".exit", e.Exit); err != nil {
			return err
		}
	}
	for _, e := range old.Entries {
		if e.Builtin && !seen[e.ID] {
			return badField("entries", "内置条目不能删除：%s（%s）", e.Name, e.ID)
		}
	}
	if err := c.exit("fallback", r.Fallback); err != nil {
		return err
	}
	r.RuleSetSource = strings.TrimSpace(r.RuleSetSource)
	if r.RuleSetSource != "" {
		if err := checkSourceTemplate(r.RuleSetSource); err != nil {
			return badField("ruleSetSource", "%v", err)
		}
	}
	return checkAutoUpdate("ruleSetUpdate", &r.RuleSetUpdate)
}

// checkMatch 校验分流条目的匹配条件:每项去掉首尾空白后按内核写法检查;至少要有一项。
func checkMatch(field string, m *model.RouteMatch) error {
	lists := []struct {
		name  string
		items []string
		check func(string) error
	}{
		{"ruleSets", m.RuleSets, checkRuleSetName},
		{"domains", m.Domains, checkDomain},
		{"domainSuffixes", m.DomainSuffixes, checkSuffix},
		{"domainKeywords", m.DomainKeywords, checkKeyword},
		{"domainRegexes", m.DomainRegexes, checkRegex},
		{"ipCidrs", m.IPCIDRs, checkCIDR},
		{"ports", m.Ports, checkPort},
	}
	total := 0
	for _, l := range lists {
		for i, s := range l.items {
			f := fmt.Sprintf("%s.%s[%d]", field, l.name, i)
			s = strings.TrimSpace(s)
			if s == "" {
				return badField(f, "不能为空")
			}
			if err := l.check(s); err != nil {
				return badField(f, "%v", err)
			}
			l.items[i] = s
		}
		total += len(l.items)
	}
	if total == 0 {
		return badField(field, "至少填写一项匹配条件")
	}
	return nil
}

func checkRuleSetName(s string) error {
	if _, ok := publicKind(s); !ok {
		return errors.New("应为 geosite- 或 geoip- 开头的公共规则集名（小写字母、数字与 ! @ . _ -）")
	}
	return nil
}

func checkDomain(s string) error {
	if _, ok := normalizeDomain(s); !ok {
		return errors.New("不是合法的域名")
	}
	return nil
}

func checkSuffix(s string) error {
	if _, ok := normalizeSuffix(s); !ok {
		return errors.New("不是合法的域名后缀")
	}
	return nil
}

func checkKeyword(s string) error {
	if normalizeKeyword(s) == "" {
		return errors.New("关键字不能含空白")
	}
	return nil
}

func checkRegex(s string) error {
	if _, err := regexp.Compile(s); err != nil {
		return fmt.Errorf("正则写法不对（RE2 语法）：%v", err)
	}
	return nil
}

func checkCIDR(s string) error {
	_, err := parsePrefixOrAddr(s)
	return err
}

func checkPort(s string) error {
	_, err := parsePortSpec(s)
	return err
}

func sameMatch(a, b model.RouteMatch) bool {
	return slices.Equal(a.RuleSets, b.RuleSets) && slices.Equal(a.Domains, b.Domains) &&
		slices.Equal(a.DomainSuffixes, b.DomainSuffixes) && slices.Equal(a.DomainKeywords, b.DomainKeywords) &&
		slices.Equal(a.DomainRegexes, b.DomainRegexes) && slices.Equal(a.IPCIDRs, b.IPCIDRs) &&
		slices.Equal(a.Ports, b.Ports)
}

// checkAutoUpdate 校验规则集定时更新:每天更新的时刻写成 HH:MM;按间隔更新不少于 minRuleSetIntervalMin 分钟。
// 关闭时只检查已填的值。
func checkAutoUpdate(field string, u *model.AutoUpdate) error {
	u.At = strings.TrimSpace(u.At)
	switch u.Mode {
	case model.UpdateDaily:
		if (u.Enabled || u.At != "") && !clockRE.MatchString(u.At) {
			return badField(field+".at", "应为 HH:MM（24 小时制）")
		}
	case model.UpdateInterval:
		if u.IntervalMin < 0 || u.Enabled && u.IntervalMin < minRuleSetIntervalMin {
			return badField(field+".intervalMin", "间隔不能少于 %d 分钟", minRuleSetIntervalMin)
		}
	case "":
		if u.Enabled {
			return badField(field+".mode", "应为 daily 或 interval")
		}
	default:
		return badField(field+".mode", "应为 daily 或 interval")
	}
	return nil
}

// terminal 校验终端策略并规范成保存的形态(去掉首尾空白;动作不是 exit 时不保留出口)。
func (c *refChecker) terminal(field string, tp *model.TerminalPolicy) error {
	name, err := cleanName(fieldPath(field, "name"), tp.Name)
	if err != nil {
		return err
	}
	tp.Name = name
	m := &tp.Match
	if len(m.IPs)+len(m.MACs)+len(m.Names) == 0 {
		return badField(fieldPath(field, "match"), "至少填写一个 IP、MAC 或主机名")
	}
	lists := []struct {
		name  string
		items []string
		check func(string) error
	}{
		{"ips", m.IPs, checkCIDR},
		{"macs", m.MACs, func(s string) error {
			if _, ok := normalizeMAC(s); !ok {
				return errors.New("不是合法的 MAC 地址")
			}
			return nil
		}},
		{"names", m.Names, func(s string) error {
			if !validHostnamePattern(s) {
				return errors.New("主机名只能含字母、数字、. - _ 与通配符 *")
			}
			return nil
		}},
	}
	for _, l := range lists {
		for i, s := range l.items {
			f := fmt.Sprintf("%s.%s[%d]", fieldPath(field, "match"), l.name, i)
			s = strings.TrimSpace(s)
			if s == "" {
				return badField(f, "不能为空")
			}
			if err := l.check(s); err != nil {
				return badField(f, "%v", err)
			}
			l.items[i] = s
		}
	}
	switch tp.Mode {
	case model.TerminalDirect, model.TerminalReject:
		tp.Exit = nil
		return nil
	case model.TerminalExit:
		if tp.Exit == nil {
			return badField(fieldPath(field, "exit"), "动作为 exit 时须指定出口")
		}
		return c.exit(fieldPath(field, "exit"), *tp.Exit)
	}
	return badField(fieldPath(field, "mode"), "应为 direct、exit 或 reject")
}

// chain 校验链式代理。ch 须已放进 c.doc.Chains(新增时追加、修改时替换),以便查重名与循环引用。
// 内核里 detour 只能挂在真实出站上,所以除第一跳外每一跳都必须是节点,且不能是 WireGuard(endpoint)。
func (c *refChecker) chain(field string, ch *model.Chain) error {
	nameField := fieldPath(field, "name")
	name, err := cleanName(nameField, ch.Name)
	if err != nil {
		return err
	}
	ch.Name = name
	if kconfig.IsReservedName(name) {
		return badField(nameField, "与保留名冲突（direct、reject、global，或以 dns-、share-、local- 开头）")
	}
	for _, g := range c.doc.Groups {
		if sameName(g.Name, name) {
			return badField(nameField, "与节点组「%s」重名", g.Name)
		}
	}
	for _, other := range c.doc.Chains {
		if other.ID != ch.ID && sameName(other.Name, name) {
			return badField(nameField, "与链式代理「%s」重名", other.Name)
		}
	}
	for _, n := range c.nodes {
		if sameName(n.Node.Name, name) {
			return badField(nameField, "与节点「%s」重名", n.Node.Name)
		}
	}
	hopsField := fieldPath(field, "hops")
	if len(ch.Hops) < 2 {
		return badField(hopsField, "至少需要 2 个跳点")
	}
	for i, h := range ch.Hops {
		f := fmt.Sprintf("%s[%d]", hopsField, i)
		switch {
		case i == 0 && (h.Kind == model.RefNode || h.Kind == model.RefGroup || h.Kind == model.RefChain):
		case i > 0 && h.Kind == model.RefNode:
		case i == 0:
			return badField(f+".kind", "第一跳应为节点、节点组或链式代理")
		default:
			return badField(f+".kind", "除第一跳外每一跳都必须是节点（内核只能让真实出站经上一跳拨号）")
		}
		if h.ID == "" {
			return badField(f+".id", "缺少引用对象的 id")
		}
		if h.Kind == model.RefChain && h.ID == ch.ID {
			return badField(f, "不能引用本链")
		}
		if !c.exists(h) {
			return badField(f, "引用的%s不存在：%s", refKindText(h.Kind), h.ID)
		}
		if i > 0 && c.nodes[h.ID].Endpoint {
			return badField(f, "WireGuard 节点只能作为第一跳")
		}
		if det := nodeDetour(c.nodes[h.ID]); i > 0 && det != "" {
			return badField(f, "该节点本身经「%s」拨号，只能作为第一跳", det)
		}
	}
	if chainInCycle(c.doc, ch.ID) {
		return badField(hopsField+"[0]", "第一跳经节点组成员或其他链又回到了本链，形成循环引用")
	}
	return nil
}

// nodeDetour 节点出站定义里自带的 detour(经辅助出站拨号的节点,如 ShadowTLS);没有时为空。
// 第一跳之外的节点会被换上指向上一跳的 detour,所以这类节点只能当第一跳。
func nodeDetour(def *ports.NodeDefinition) string {
	if def == nil {
		return ""
	}
	var v struct {
		Detour string `json:"detour"`
	}
	_ = json.Unmarshal(def.Outbound, &v)
	return v.Detour
}

// sameName 名称比较不区分大小写、忽略首尾空白,避免「HK」与「hk」两个出站让人分不清。
func sameName(a, b string) bool {
	return strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b))
}

// Referrer 仍引用某对象的设置项;删除仍被引用的链式代理时,409 conflict 的 detail 为 ReferencesDetail。
type Referrer struct {
	// Section 引用方所在的设置部分:routing / terminals / groups / chains / sharedServers / dns。
	Section settings.Section `json:"section"`
	// ID / Name 引用方的 id 与名称;兜底出口与 DNS 服务器没有。
	ID   string `json:"id,omitempty"`
	Name string `json:"name,omitempty"`
	// Field 引用所在的字段,如 "entries[2].exit"、"fallback"、"proxyServers[0].exit"。
	Field string `json:"field"`
	// Label 给人看的称呼,如「分流条目「国外网站」」「目标分流的兜底出口」「代理 DNS(第 1 个)」。
	Label string `json:"label"`
}

// summarizeReferrers 把引用方的称呼连成一句(同一称呼只列一次,与删除节点组时的写法一致);太多时只列前几处。
func summarizeReferrers(refs []Referrer) string {
	var labels []string
	for _, r := range refs {
		if !slices.Contains(labels, r.Label) {
			labels = append(labels, r.Label)
		}
	}
	const shown = 5
	if len(labels) <= shown {
		return strings.Join(labels, "、")
	}
	return strings.Join(labels[:shown], "、") + fmt.Sprintf(" 等 %d 处", len(labels))
}

func named(kind, name string) string { return kind + "「" + name + "」" }

// ReferencesDetail 409 conflict 的 detail:全部引用方。
type ReferencesDetail struct {
	References []Referrer `json:"references"`
}

// referencesTo 列出 doc 里引用 ref 的全部设置项:分流条目、兜底出口、终端策略、组成员、共享网络出口、
// DNS 服务器出口与其他链的跳点。
func referencesTo(doc *settings.Document, ref model.MemberRef) []Referrer {
	var out []Referrer
	for i, e := range doc.Routing.Entries {
		if e.Exit == ref {
			out = append(out, Referrer{Section: settings.SectionRouting, ID: e.ID, Name: e.Name, Field: fmt.Sprintf("entries[%d].exit", i),
				Label: named("分流条目", e.Name)})
		}
	}
	if doc.Routing.Fallback == ref {
		out = append(out, Referrer{Section: settings.SectionRouting, Field: "fallback", Label: "目标分流的兜底出口"})
	}
	for _, tp := range doc.Terminals {
		if tp.Exit != nil && *tp.Exit == ref {
			out = append(out, Referrer{Section: settings.SectionTerminals, ID: tp.ID, Name: tp.Name, Field: "exit", Label: named("终端策略", tp.Name)})
		}
	}
	for _, g := range doc.Groups {
		for j, m := range g.Members.Refs {
			if m == ref {
				out = append(out, Referrer{Section: settings.SectionGroups, ID: g.ID, Name: g.Name, Field: fmt.Sprintf("members.refs[%d]", j),
					Label: named("节点组", g.Name)})
			}
		}
		for k, l := range g.Lanes {
			for j, m := range l.Members.Refs {
				if m == ref {
					out = append(out, Referrer{Section: settings.SectionGroups, ID: g.ID, Name: g.Name,
						Field: fmt.Sprintf("lanes[%d].members.refs[%d]", k, j), Label: named("节点组", g.Name)})
				}
			}
		}
	}
	for _, c := range doc.Chains {
		for j, h := range c.Hops {
			if h == ref && !(ref.Kind == model.RefChain && c.ID == ref.ID) {
				out = append(out, Referrer{Section: settings.SectionChains, ID: c.ID, Name: c.Name, Field: fmt.Sprintf("hops[%d]", j),
					Label: named("链式代理", c.Name)})
			}
		}
	}
	for _, s := range doc.SharedServers {
		if s.Exit != nil && *s.Exit == ref {
			out = append(out, Referrer{Section: settings.SectionSharedServers, ID: s.ID, Name: s.Name, Field: "exit", Label: named("共享网络", s.Name)})
		}
	}
	for _, l := range []struct {
		name, label string
		servers     []settings.DNSServer
	}{
		{"proxyServers", "代理 DNS", doc.DNS.ProxyServers}, {"directServers", "直连 DNS", doc.DNS.DirectServers},
		{"nodeServers", "节点专用 DNS", doc.DNS.NodeServers},
	} {
		for i, s := range l.servers {
			if s.Exit != nil && *s.Exit == ref {
				// 不写服务器地址:DoH 地址的路径里可能带服务商给的密钥。
				out = append(out, Referrer{Section: settings.SectionDNS, Field: fmt.Sprintf("%s[%d].exit", l.name, i),
					Label: fmt.Sprintf("%s（第 %d 个）", l.label, i+1)})
			}
		}
	}
	return out
}
