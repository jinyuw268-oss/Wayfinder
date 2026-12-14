package migrate

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"

	"wayfinder/internal/kconfig"
	"wayfinder/internal/model"
	"wayfinder/internal/settings"
)

// oldNode 一个旧节点的两个名字:shown 是旧面板里的显示名,name 是迁移后在新面板里的节点名(订阅节点是订阅里的
// 原名;手动节点沿用显示名,迁移时写成出站标签)。
type oldNode struct {
	shown, name string
}

// nodeRef 旧节点在新面板里的对应:节点原名与所属的新订阅。
type nodeRef struct {
	name  string
	subID string
	// migrated 所属订阅已迁移(只有这样新面板里才会有这个节点)。
	migrated bool
}

type targetKind int

const (
	targetGroup targetKind = iota
	targetDirect
	targetReject
	targetSkipped
)

// groupTarget 引用某个旧节点组时在新面板里的去向。
type groupTarget struct {
	kind targetKind
	// id 迁移后的临时组 id(kind 为 targetGroup 时)。
	id string
}

var (
	knownSubFields = []string{"id", "name", "url", "urls", "format", "nodeCount", "renameOptions", "autoUpdate",
		"createdAt", "updatedAt", "enabled"}
	knownNodeFields = []string{"tag", "originalTag", "type", "server", "server_port", "fields", "source",
		"regionCode", "regionName", "subscriptionId"}
	knownGroupFields = []string{"enabled", "icon", "iconScale", "id", "keywordMode", "keywords", "kind", "members",
		"mode", "name", "type", "expectedStatus", "idleTimeout", "interval", "testUrl", "tolerance"}
	// acceptStatusRE 可接受状态码的写法:「204」「200-299」「200-299/302」。
	acceptStatusRE = regexp.MustCompile(`^[1-5][0-9]{2}(-[1-5][0-9]{2})?(/[1-5][0-9]{2}(-[1-5][0-9]{2})?)*$`)
)

func mustJSON(v any) json.RawMessage {
	raw, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return raw
}

// uniqueName 名字已被占用时依次加「(2)」「(3)」…。
func uniqueName(name string, used map[string]bool) string {
	out := name
	for i := 2; used[out]; i++ {
		out = fmt.Sprintf("%s(%d)", name, i)
	}
	used[out] = true
	return out
}

// selections 读出选择记录:组名或分流名 → 选中的成员名。
func (b *builder) selections() {
	b.sel, b.selUsed = map[string]string{}, map[string]bool{}
	raw, ok := b.raw("selections")
	if !ok {
		return
	}
	o, ok := decodeObject([]byte(raw))
	if !ok {
		b.unreadable(settings.SectionGroups, "手动选择记录")
		return
	}
	for k := range o {
		b.sel[k] = o.str(k)
	}
}

func (b *builder) subscriptions() {
	raw, _ := b.raw(keySubscriptions)
	arr, ok := decodeArray([]byte(raw))
	if !ok {
		b.unreadable(settings.SectionSubscriptions, "订阅列表")
		return
	}
	names := map[string]bool{}
	for i, el := range arr {
		o, ok := decodeObject(el)
		if !ok {
			b.p.skipped(settings.SectionSubscriptions, fmt.Sprintf("第 %d 个订阅", i+1), "不是 JSON 对象")
			continue
		}
		legacyID := o.str("id")
		if legacyID != "" {
			b.subByID[legacyID] = ""
		}
		name := o.str("name")
		if name == "" {
			name = fmt.Sprintf("订阅 %d", i+1)
		}
		label := "订阅" + quoted(name)
		var candidates []string
		for _, u := range append(o.strs("urls"), o.str("url")) {
			if u != "" && !contains(candidates, u) {
				candidates = append(candidates, u)
			}
		}
		var urls, hosts []string
		for _, u := range candidates {
			if !httpURL(u) {
				continue
			}
			urls = append(urls, u)
			if h := hostOf(u); !contains(hosts, h) {
				hosts = append(hosts, h)
			}
		}
		bad := len(candidates) - len(urls)
		if len(urls) == 0 {
			reason := "没有订阅地址"
			if bad > 0 {
				reason = "订阅地址不是 http / https 链接"
			}
			b.p.skipped(settings.SectionSubscriptions, label, reason)
			continue
		}
		id := b.subIDs.take(legacyID)
		if legacyID != "" {
			b.subByID[legacyID] = id
		}
		enabled := true
		if v, ok := o.boolean("enabled"); ok {
			enabled = v
		}
		notes := []string{fmt.Sprintf("%d 个地址：%s", len(urls), strings.Join(hosts, "、"))}
		if bad > 0 {
			notes = append(notes, fmt.Sprintf("%d 个地址不是 http / https 链接，未迁移", bad))
		}
		if !enabled {
			notes = append(notes, "已停用")
		}
		au, auNote, auSkip := legacyAutoUpdate(o["autoUpdate"])
		if auNote != "" {
			notes = append(notes, auNote)
		}
		if raw, ok := o["renameOptions"]; ok && !isEmptyJSON(raw) {
			notes = append(notes, "节点改名选项未迁移（新面板没有对应设置）")
		}
		if extra := o.extraFields(knownSubFields...); len(extra) > 0 {
			notes = append(notes, "字段 "+strings.Join(extra, "、")+" 未迁移")
		}
		unique := uniqueName(name, names)
		if unique != name {
			notes = append(notes, "与前面的订阅重名，改名为"+quoted(unique))
		}
		b.p.subs = append(b.p.subs, model.Subscription{
			ID: id, Name: unique, Source: model.SourceRemote, URLs: urls, Enabled: enabled, AutoUpdate: au,
		})
		b.p.migrated(settings.SectionSubscriptions, label, joinNotes(notes...))
		if auSkip != "" {
			b.p.skipped(settings.SectionSubscriptions, "订阅"+quoted(unique)+"的自动更新",
				auSkip+"；迁移后这条订阅不自动更新，请在「设置 → 订阅管理」里编辑它，重新打开自动更新")
		}
	}
}

// legacyAutoUpdate 换算旧订阅的自动更新设置,旧数据的结构为 {enabled, days, hour}:hour 是 0–23 点,days 是天数。
// 新面板的定时方式只有「每天 HH:MM」与「每 N 分钟」,一律换成每天 hour 点整(按面板时区):钟点不变,days 大于 1 时
// 比原来更新得勤,对订阅无害;换成按间隔更新就不再固定在这个钟点。note 为写在订阅条目上的说明;结构对不上或
// 取值超出范围时 skip 为未迁移的原因(不含取值),迁移后不自动更新。没有设置(null 或空对象)时三者都为零值。
func legacyAutoUpdate(raw json.RawMessage) (au model.AutoUpdate, note, skip string) {
	if isEmptyJSON(raw) {
		return au, "", ""
	}
	const unknown = "旧数据里自动更新设置的结构无法确定，不迁移"
	o, ok := decodeObject(raw)
	if !ok || len(o.extraFields("enabled", "days", "hour")) > 0 {
		return au, "", unknown
	}
	enabled, okEnabled := o.boolean("enabled")
	hour, okHour := o.integer("hour")
	if !okEnabled || !okHour {
		return au, "", unknown
	}
	if hour < 0 || hour > 23 {
		return au, "", "旧数据里的更新钟点不在 0–23 点之间，不迁移"
	}
	days := int64(1)
	if o.has("days") {
		if days, ok = o.integer("days"); !ok || days < 1 {
			return au, "", "旧数据里的更新天数无法换算，不迁移"
		}
	}
	at := fmt.Sprintf("%02d:00", hour)
	au = model.AutoUpdate{Enabled: enabled, Mode: model.UpdateDaily, At: at}
	if enabled {
		note = "自动更新：每天 " + at + "（按面板时区）"
	} else {
		note = "自动更新：关（打开后每天 " + at + " 更新）"
	}
	if days != 1 {
		note += fmt.Sprintf("；旧设置里的天数（%d）新面板没有对应项，改为每天更新", days)
	}
	return au, note, ""
}

// supportedNodeType 新面板支持、且能写成内核出站的节点协议。
func supportedNodeType(t string) bool {
	return t != string(model.NodeWireGuard) && contains(model.NodeType("").EnumValues(), t)
}

// nodes 订阅里的节点由新面板重新拉取,只记下名字供成员与出口换算;不属于任何订阅的节点(手动或本地导入)
// 写成一份内核出站 JSON,存为内联订阅。旧数据的节点字段与内核出站字段同名(server、server_port、method…)。
func (b *builder) nodes() {
	raw, ok := b.raw("nodes")
	if !ok {
		return
	}
	arr, ok := decodeArray([]byte(raw))
	if !ok {
		b.unreadable(settings.SectionSubscriptions, "节点列表")
		return
	}
	cached, orphaned := 0, 0
	manualID := ""
	var outbounds []json.RawMessage
	var manualItems []int
	for i, el := range arr {
		o, ok := decodeObject(el)
		if !ok {
			b.p.skipped(settings.SectionSubscriptions, fmt.Sprintf("第 %d 个节点", i+1), "不是 JSON 对象")
			continue
		}
		tag := o.str("tag")
		original := o.str("originalTag")
		if original == "" {
			original = tag
		}
		if legacySub := o.str("subscriptionId"); legacySub != "" {
			subID, known := b.subByID[legacySub]
			if !known {
				orphaned++
				continue
			}
			cached++
			if tag != "" {
				b.nodeByTag[tag] = nodeRef{name: original, subID: subID, migrated: subID != ""}
			}
			if subID != "" {
				shown := tag
				if shown == "" {
					shown = original
				}
				b.newNodes = append(b.newNodes, oldNode{shown: shown, name: original})
			}
			continue
		}
		name := tag
		if name == "" {
			name = original
		}
		if name == "" {
			name = fmt.Sprintf("节点 %d", i+1)
		}
		label := "手动节点" + quoted(name)
		typ := o.str("type")
		switch {
		case typ == string(model.NodeWireGuard):
			b.p.skipped(settings.SectionSubscriptions, label, "WireGuard 节点在内核里是 endpoint，旧数据的字段结构无法确定，请在新面板里重新导入")
			continue
		case !supportedNodeType(typ):
			b.p.skipped(settings.SectionSubscriptions, label, "协议"+quoted(typ)+"新面板不支持")
			continue
		}
		server := o.str("server")
		port, okPort := o.integer("server_port")
		if server == "" || !okPort || port < 1 || port > 65535 {
			b.p.skipped(settings.SectionSubscriptions, label, "缺少服务器地址或端口")
			continue
		}
		ob := map[string]json.RawMessage{}
		if fields, ok := o.obj("fields"); ok {
			for k, v := range fields {
				ob[k] = v
			}
		}
		ob["type"], ob["tag"], ob["server"], ob["server_port"] = mustJSON(typ), mustJSON(name), mustJSON(server), mustJSON(port)
		outbounds = append(outbounds, mustJSON(ob))
		if manualID == "" {
			manualID = b.subIDs.take("manual-nodes")
		}
		if tag != "" {
			b.nodeByTag[tag] = nodeRef{name: name, subID: manualID, migrated: true}
		}
		b.newNodes = append(b.newNodes, oldNode{shown: name, name: name})
		var notes []string
		if extra := o.extraFields(knownNodeFields...); len(extra) > 0 {
			notes = append(notes, "字段 "+strings.Join(extra, "、")+" 未迁移")
		}
		manualItems = append(manualItems, b.p.migrated(settings.SectionSubscriptions, label, joinNotes(notes...)))
	}
	if len(outbounds) > 0 {
		used := map[string]bool{}
		for _, s := range b.p.subs {
			used[s.Name] = true
		}
		name := uniqueName("手动节点", used)
		content := mustJSON(map[string][]json.RawMessage{"outbounds": outbounds})
		b.p.subs = append(b.p.subs, model.Subscription{
			ID: manualID, Name: name, Source: model.SourceInline, Inline: string(content), Enabled: true,
		})
		for _, i := range manualItems {
			b.p.note(i, "存入内联订阅"+quoted(name)+"（内核出站 JSON）")
		}
	}
	if cached > 0 {
		b.p.skipped(settings.SectionSubscriptions, fmt.Sprintf("订阅节点 %d 个", cached),
			"新面板迁移后重新拉取订阅生成节点，不迁移旧的节点缓存")
	}
	if orphaned > 0 {
		b.p.skipped(settings.SectionSubscriptions, fmt.Sprintf("失去所属订阅的节点 %d 个", orphaned), "所属订阅已不存在")
	}
}

// legacyGroup 第一遍认出的待迁移节点组。
type legacyGroup struct {
	o     object
	name  string
	label string
	id    string
	typ   model.GroupType
	// dynamic 按关键字自动收入节点;include 为关键字换算出的正则。
	dynamic bool
	include string
	skipped bool
	// notes 第一遍就能确定的说明(如关键字的命中数)。
	notes []string
}

func (b *builder) skipGroup(name, label, reason string) {
	b.groupNamed[name] = groupTarget{kind: targetSkipped}
	b.p.skipped(settings.SectionGroups, label, reason)
}

// keywordRegexp 把关键字换算成 RE2 正则:任一关键字作为原文出现在节点名里即命中。
func keywordRegexp(keywords []string) string {
	q := make([]string, len(keywords))
	for i, k := range keywords {
		q[i] = regexp.QuoteMeta(k)
	}
	if len(q) == 1 {
		return q[0]
	}
	return "(?:" + strings.Join(q, "|") + ")"
}

// keywordHits 核对关键字组:在迁移后会出现的旧节点里,分别按旧面板的显示名与迁移后的节点名数出关键字正则能匹配的
// 节点。新面板按节点名匹配 Include,迁移后订阅节点改用订阅里的原名,两种数法可能不同。按迁移后的节点名一个都
// 匹配不上时返回未迁移的原因 skip;两种数法结果不同时返回给条目的说明 note。
func (b *builder) keywordHits(include string) (skip, note string) {
	re, err := regexp.Compile(include)
	if err != nil {
		return "关键字无法换算成正则表达式", ""
	}
	var byShown, byName int
	for _, n := range b.newNodes {
		if re.MatchString(n.shown) {
			byShown++
		}
		if re.MatchString(n.name) {
			byName++
		}
	}
	switch {
	case len(b.newNodes) == 0:
		return "旧数据里没有迁移后会出现的节点，无法核对关键字能匹配哪些节点", ""
	case byName == 0 && byShown > 0:
		return fmt.Sprintf("关键字按旧面板的节点显示名能匹配 %d 个节点，但迁移后订阅节点改用订阅里的原名，一个都匹配不上；"+
			"请在新面板里按新的节点名重新设置关键字", byShown), ""
	case byName == 0:
		return fmt.Sprintf("关键字在迁移后会出现的 %d 个节点里一个都匹配不上", len(b.newNodes)), ""
	case byName != byShown:
		return "", fmt.Sprintf("关键字按迁移后的节点名（订阅节点为订阅里的原名）匹配 %d 个节点，按旧面板的显示名匹配 %d 个；"+
			"新面板按迁移后的节点名匹配", byName, byShown)
	}
	return "", ""
}

func (b *builder) groups() {
	raw, ok := b.raw("groups")
	if !ok {
		return
	}
	arr, ok := decodeArray([]byte(raw))
	if !ok {
		b.unreadable(settings.SectionGroups, "节点组列表")
		return
	}
	var pending []*legacyGroup
	for i, el := range arr {
		o, ok := decodeObject(el)
		if !ok {
			b.p.skipped(settings.SectionGroups, fmt.Sprintf("第 %d 个节点组", i+1), "不是 JSON 对象")
			continue
		}
		name := o.str("name")
		if name == "" {
			b.p.skipped(settings.SectionGroups, fmt.Sprintf("第 %d 个节点组", i+1), "没有名字")
			continue
		}
		label := "节点组" + quoted(name)
		if _, dup := b.groupNamed[name]; dup {
			b.p.skipped(settings.SectionGroups, label, "与前面的节点组重名")
			continue
		}
		if o.str("icon") != "" {
			b.iconCount++
		}
		switch kind := o.str("kind"); kind {
		case "direct":
			b.groupNamed[name] = groupTarget{kind: targetDirect}
			b.p.migrated(settings.SectionGroups, label, "改用新面板内置的直连出口")
			continue
		case "block":
			b.groupNamed[name] = groupTarget{kind: targetReject}
			b.p.migrated(settings.SectionGroups, label, "改用新面板内置的拒绝出口")
			continue
		case "":
		default:
			b.skipGroup(name, label, "组的种类"+quoted(kind)+"无法确定含义")
			continue
		}
		if v, ok := o.boolean("enabled"); ok && !v {
			b.skipGroup(name, label, "旧面板里已停用（新面板没有停用节点组的开关）")
			continue
		}
		g := &legacyGroup{o: o, name: name, label: label}
		switch t := o.str("type"); t {
		case "urltest":
			g.typ = model.GroupURLTest
		case "selector":
			g.typ = model.GroupSelector
		default:
			b.skipGroup(name, label, "节点组类型"+quoted(t)+"无法对应")
			continue
		}
		switch mode := o.str("mode"); mode {
		case "dynamic":
			g.dynamic = true
			keywords := o.strs("keywords")
			if km := o.str("keywordMode"); len(keywords) > 1 && km != "" && km != "or" {
				b.skipGroup(name, label, "关键字匹配方式"+quoted(km)+"无法确定含义")
				continue
			}
			if len(keywords) > 0 {
				g.include = keywordRegexp(keywords)
				skip, note := b.keywordHits(g.include)
				if skip != "" {
					b.skipGroup(name, label, skip)
					continue
				}
				if note != "" {
					g.notes = append(g.notes, note)
				}
			}
		case "static", "":
		default:
			b.skipGroup(name, label, "成员方式"+quoted(mode)+"无法对应")
			continue
		}
		g.id = b.groupIDs.take(o.str("id"))
		b.groupNamed[name] = groupTarget{kind: targetGroup, id: g.id}
		pending = append(pending, g)
	}

	// 静态组的成员全都无法迁移时该组也不迁移;它被别的组引用时可能连带,反复检查到不再变化。
	for changed := true; changed; {
		changed = false
		for _, g := range pending {
			if g.skipped || g.dynamic {
				continue
			}
			if m, _ := b.groupMembers(g); len(m.Refs) == 0 && m.Include == "" {
				g.skipped = true
				b.skipGroup(g.name, g.label, "没有可迁移的成员")
				changed = true
			}
		}
	}
	for _, g := range pending {
		if g.skipped {
			continue
		}
		members, memberNotes := b.groupMembers(g)
		notes := append(append([]string(nil), g.notes...), memberNotes...)
		probe, probeNotes := groupProbe(g.o)
		notes = append(notes, probeNotes...)
		if extra := g.o.extraFields(knownGroupFields...); len(extra) > 0 {
			notes = append(notes, "字段 "+strings.Join(extra, "、")+" 未迁移")
		}
		name := g.name
		if kconfig.IsReservedName(name) {
			name = "迁移-" + name
			notes = append(notes, "名字与内核保留名冲突，改名为"+quoted(name))
		}
		b.p.groups = append(b.p.groups, model.Group{ID: g.id, Name: name, Type: g.typ, Members: members, Probe: probe})
		b.p.groupItem[g.id] = b.p.migrated(settings.SectionGroups, g.label, joinNotes(notes...))
	}
}

// groupMembers 换算组成员。静态组里的单个节点按节点原名匹配:组改为动态方式,只收这些节点所属订阅里同名的节点。
func (b *builder) groupMembers(g *legacyGroup) (model.GroupMembers, []string) {
	var refs []model.MemberRef
	var nodeNames, subIDs, dropped, notes []string
	for _, m := range g.o.strs("members") {
		if t, ok := b.groupNamed[m]; ok {
			switch {
			case m == g.name:
				dropped = append(dropped, m)
			case t.kind == targetGroup:
				refs = append(refs, model.MemberRef{Kind: model.RefGroup, ID: t.id})
			case t.kind == targetDirect:
				refs = append(refs, model.MemberRef{Kind: model.RefDirect})
			case t.kind == targetReject:
				refs = append(refs, model.MemberRef{Kind: model.RefReject})
			default:
				dropped = append(dropped, m)
			}
			continue
		}
		switch strings.ToLower(m) {
		case "direct":
			refs = append(refs, model.MemberRef{Kind: model.RefDirect})
			continue
		case "block", "reject":
			refs = append(refs, model.MemberRef{Kind: model.RefReject})
			continue
		}
		n, ok := b.nodeByTag[m]
		if !ok || !n.migrated {
			dropped = append(dropped, m)
			continue
		}
		if g.dynamic {
			dropped = append(dropped, m)
			continue
		}
		if !contains(nodeNames, n.name) {
			nodeNames = append(nodeNames, n.name)
		}
		if !contains(subIDs, n.subID) {
			subIDs = append(subIDs, n.subID)
		}
	}
	members := model.GroupMembers{Mode: model.MembersStatic, Refs: refs}
	switch {
	case g.dynamic:
		members.Mode, members.Include = model.MembersDynamic, g.include
	case len(nodeNames) > 0:
		q := make([]string, len(nodeNames))
		for i, n := range nodeNames {
			q[i] = regexp.QuoteMeta(n)
		}
		members.Mode, members.SubscriptionIDs = model.MembersDynamic, subIDs
		members.Include = "^(?:" + strings.Join(q, "|") + ")$"
		notes = append(notes, fmt.Sprintf("%d 个单个节点成员改为按节点原名匹配，排在其他成员之后", len(nodeNames)))
	}
	if len(dropped) > 0 {
		notes = append(notes, fmt.Sprintf("成员 %s 无法对应，未迁移", listNames(quoteAll(dropped), 5)))
	}
	return members, notes
}

func quoteAll(names []string) []string {
	out := make([]string, len(names))
	for i, n := range names {
		out[i] = quoted(n)
	}
	return out
}

// groupProbe 换算组的测速参数;零值表示沿用全局设置。
func groupProbe(o object) (model.ProbeParams, []string) {
	var p model.ProbeParams
	var notes []string
	if u := o.str("testUrl"); u != "" {
		if httpURL(u) {
			p.URL = u
		} else {
			notes = append(notes, "测速地址不是 http / https 链接，未迁移")
		}
	}
	if s := o.str("expectedStatus"); s != "" {
		if acceptStatusRE.MatchString(s) {
			p.AcceptStatus = s
		} else {
			notes = append(notes, "可接受状态码的写法无法对应，未迁移")
		}
	}
	if raw, ok := o["interval"]; ok && !isEmptyJSON(raw) {
		if d, err := time.ParseDuration(o.str("interval")); err == nil && d >= time.Second {
			sec, note := clampNote(int(d/time.Second), groupIntervalMinSec, groupIntervalMaxSec, "秒")
			p.IntervalSec = sec
			if note != "" {
				notes = append(notes, "检查间隔"+note)
			}
		} else {
			notes = append(notes, "检查间隔的写法无法换算，未迁移")
		}
	}
	if n, ok := o.integer("tolerance"); ok && n != 0 {
		if n > 0 && n <= legacyToleranceMaxMs {
			ms, note := clampNote(int(n), 0, groupToleranceMaxMs, "毫秒")
			p.ToleranceMs = ms
			if note != "" {
				notes = append(notes, "切换容差"+note)
			}
		} else {
			notes = append(notes, "切换容差的取值无法换算，未迁移")
		}
	}
	if raw, ok := o["idleTimeout"]; ok && !isEmptyJSON(raw) {
		notes = append(notes, "空闲超时未迁移（新面板没有对应设置）")
	}
	return p, notes
}

// exitResult 一个旧出口名在新面板里的去向。
type exitResult struct {
	ref  model.ExitRef
	desc string
	ok   bool
	why  string
}

// exitFor 换算旧数据里的出口名:节点组名、直连 / 拒绝。单个节点不能按旧名引用(节点 id 由新面板生成)。
func (b *builder) exitFor(name string) exitResult {
	if t, ok := b.groupNamed[name]; ok {
		switch t.kind {
		case targetGroup:
			return exitResult{ref: model.ExitRef{Kind: model.RefGroup, ID: t.id}, desc: "节点组" + quoted(name), ok: true}
		case targetDirect:
			return exitResult{ref: model.ExitRef{Kind: model.RefDirect}, desc: "直连", ok: true}
		case targetReject:
			return exitResult{ref: model.ExitRef{Kind: model.RefReject}, desc: "拒绝", ok: true}
		}
		return exitResult{why: "出口节点组" + quoted(name) + "未迁移"}
	}
	switch strings.ToLower(name) {
	case "direct":
		return exitResult{ref: model.ExitRef{Kind: model.RefDirect}, desc: "直连", ok: true}
	case "block", "reject":
		return exitResult{ref: model.ExitRef{Kind: model.RefReject}, desc: "拒绝", ok: true}
	}
	if _, ok := b.nodeByTag[name]; ok {
		return exitResult{why: "出口是单个节点" + quoted(name) + "，新面板里不能按旧名引用单个节点"}
	}
	return exitResult{why: "找不到出口" + quoted(name)}
}

// chosenExit 取分流名或兜底名对应的出口:先看选择记录,再看默认出口。
func (b *builder) chosenExit(selKey, def string) (exitResult, string) {
	var notes []string
	if s, ok := b.sel[selKey]; ok {
		b.selUsed[selKey] = true
		if s != "" {
			r := b.exitFor(s)
			if r.ok {
				return r, ""
			}
			notes = append(notes, "原来选中的出口无法对应（"+r.why+")")
		}
	}
	if def != "" {
		r := b.exitFor(def)
		if r.ok {
			if len(notes) > 0 {
				notes = append(notes, "改用默认出口")
			}
			return r, joinNotes(notes...)
		}
		notes = append(notes, "默认出口无法对应（"+r.why+")")
	}
	return exitResult{}, joinNotes(notes...)
}

// selectionLeftovers 没被换算用到的选择记录。
func (b *builder) selectionLeftovers() {
	for _, k := range sortedMapKeys(b.sel) {
		if b.selUsed[k] {
			continue
		}
		if t, ok := b.groupNamed[k]; ok && t.kind == targetGroup {
			b.p.skipped(settings.SectionGroups, "节点组"+quoted(k)+"的手动选择", "新面板由内核记住手动选择，迁移后请在代理页重新选择")
			continue
		}
		b.p.skipped(settings.SectionGroups, "选择记录"+quoted(k), "无法对应")
	}
}
