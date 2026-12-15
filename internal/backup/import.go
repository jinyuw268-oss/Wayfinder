package backup

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"maps"
	"net/http"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"time"

	"wayfinder/internal/apiregistry"
	"wayfinder/internal/model"
	"wayfinder/internal/ports"
	"wayfinder/internal/probe"
	"wayfinder/internal/settings"
)

// applyTimeout 恢复后下发的时限。下发不随请求取消,浏览器关掉也会做完。
const applyTimeout = 2 * time.Minute

// upgradeStep 把备份 settings 的各部分就地改写成下一版;返回的错误应为 bad_request。
type upgradeStep func(parts map[string]jsontext.Value) error

// formatUpgrades 旧版备份格式的升级步骤:formatUpgrades[v] 把第 v 版备份格式改写成第 v+1 版。
// 目前只有第 1 版,表为空;备份格式升级时在这里补上一步。
var formatUpgrades = map[int]upgradeStep{}

// schemaUpgrades 旧版设置结构的升级步骤:schemaUpgrades[v] 把设置结构第 v 版的各部分改写成第 v+1 版
// (与存储实现对数据文件做的迁移相对应)。
var schemaUpgrades = map[int]upgradeStep{
	1: func(parts map[string]jsontext.Value) error { return settings.UpgradeSchema1(parts) },
	// 严格设备与本机网络拓扑绑定，不导出或自动恢复；其余备份部分形状不变。
	2: func(parts map[string]jsontext.Value) error { parts[keySchemaVersion] = jsontext.Value("3"); return nil },
}

// upgrade 从第 from 版逐版升级到第 to 版;缺少某一步时回 bad_request。
func upgrade(steps map[int]upgradeStep, parts map[string]jsontext.Value, from, to int, what string) error {
	for v := from; v < to; v++ {
		step, ok := steps[v]
		if !ok {
			return badRequest("不支持第 %d 版%s", from, what)
		}
		if err := step(parts); err != nil {
			return err
		}
	}
	return nil
}

// backupContent 从备份文件读出的内容:各部分解码进一份文档,present 记下备份里有哪些部分。
type backupContent struct {
	doc     settings.Document
	present map[settings.Section]bool
}

// readBackup 校验备份文件并按 settings.Document 对应字段的类型严格解码各部分;任何不合法都回 bad_request。
// 订阅 id 不能直接使用的换成新 id(见 fixSubscriptionIDs);节点组按节点组接口保存时的规则校验(见 checkGroups),
// 测速设置按测速设置接口保存时的规则校验(probe.CheckSettings)。
func readBackup(f model.BackupFile) (*backupContent, error) {
	if f.Format != backupFormat {
		return nil, badRequest("不是 Wayfinder 备份文件（format 须为 %s）", backupFormat)
	}
	if f.Version > backupVersion {
		return nil, badRequest("备份来自更新版本的面板（格式第 %d 版），请先升级面板", f.Version)
	}
	if f.Version < 1 {
		return nil, badRequest("备份格式版本不合法：%d", f.Version)
	}
	var parts map[string]jsontext.Value
	if err := json.Unmarshal(f.Settings, &parts); err != nil || parts == nil {
		return nil, badRequest("备份内容（settings）须为合法的 JSON 对象")
	}
	if err := upgrade(formatUpgrades, parts, f.Version, backupVersion, "备份格式"); err != nil {
		return nil, err
	}

	raw, ok := parts[keySchemaVersion]
	if !ok {
		return nil, badRequest("备份内容缺少 schemaVersion")
	}
	var schema int
	if err := json.Unmarshal(raw, &schema); err != nil {
		return nil, badRequest("备份内容的 schemaVersion 不合法")
	}
	if schema > settings.SchemaVersion {
		return nil, badRequest("备份来自更新版本的面板（设置结构第 %d 版），请先升级面板", schema)
	}
	if schema < 1 {
		return nil, badRequest("备份内容的 schemaVersion 不合法：%d", schema)
	}
	if err := upgrade(schemaUpgrades, parts, schema, settings.SchemaVersion, "设置结构"); err != nil {
		return nil, err
	}

	c := &backupContent{present: map[settings.Section]bool{}}
	targets := partTargets(&c.doc)
	for _, key := range slices.Sorted(maps.Keys(parts)) {
		if key == keySchemaVersion {
			continue
		}
		s := settings.Section(key)
		if s == settings.SectionAuth {
			return nil, badRequest("备份里不应含鉴权数据（auth）")
		}
		target, ok := targets[s]
		if !ok {
			return nil, badRequest("备份内容含未知的部分：%s", clip(key, 40))
		}
		if !included(s, f.Include) {
			return nil, badRequest("备份内容含未勾选的部分：%s", key)
		}
		if parts[key].Kind() == 'n' {
			return nil, badRequest("备份内容的 %s 部分为空值", key)
		}
		if err := json.Unmarshal(parts[key], target, json.RejectUnknownMembers(true)); err != nil {
			return nil, badRequest("备份内容的 %s 部分不合法：%s", key, clip(err.Error(), 200))
		}
		c.present[s] = true
	}
	if c.present[settings.SectionPanel] {
		if err := validatePanel(c.doc.Panel); err != nil {
			return nil, badRequest("备份内容的 panel 部分不合法：%s", apiregistry.AsError(err).Message)
		}
	}
	if c.present[settings.SectionSubscriptions] {
		fixSubscriptionIDs(&c.doc)
	}
	if c.present[settings.SectionGroups] {
		if err := checkGroups(c.doc.Groups); err != nil {
			return nil, err
		}
	}
	if c.present[settings.SectionProbe] {
		p, err := probe.CheckSettings(c.doc.Probe)
		if err != nil {
			return nil, badRequest("备份内容的 probe 部分不合法：%s", apiregistry.AsError(err).Message)
		}
		c.doc.Probe = p
	}
	return c, nil
}

// safeSubscriptionID 订阅 id 的安全写法,与迁移(packaging/migrate)的规则相同:订阅模块拿 id 作缓存目录名,
// 首字符须是字母或数字(排除 "."、".." 与以分隔符开头的写法),其余只含字母、数字与 _ . -,至多 64 个字符。
var safeSubscriptionID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)

// fixSubscriptionIDs 备份里的订阅 id 为空、写法不安全或与前面的订阅重复时换一个 16 位十六进制的随机 id,
// 并改写备份内按订阅 id 引用它的地方:节点组与故障转移页签的来源订阅、订阅分享的订阅选择。
// 同一个旧 id 出现多次时,引用指向第一个(重复的 id 本身分不出指的是哪一个)。
// 节点引用不改写:节点 id 由订阅 id 与节点原始名算出,原始名只在订阅内容里,恢复时还拿不到。
func fixSubscriptionIDs(d *settings.Document) {
	used := usedIDs(d)
	kept := map[string]bool{}
	remap := map[string]string{}
	for i := range d.Subscriptions {
		s := &d.Subscriptions[i]
		old := s.ID
		if safeSubscriptionID.MatchString(old) && !kept[old] {
			kept[old] = true
			continue
		}
		s.ID = newRandomID(used)
		used[s.ID] = true
		if _, ok := remap[old]; !ok && !safeSubscriptionID.MatchString(old) {
			remap[old] = s.ID
		}
	}
	if len(remap) == 0 {
		return
	}
	rewrite := func(ids []string) {
		for i, id := range ids {
			if to, ok := remap[id]; ok {
				ids[i] = to
			}
		}
	}
	for i := range d.Groups {
		g := &d.Groups[i]
		rewrite(g.Members.SubscriptionIDs)
		for j := range g.Lanes {
			rewrite(g.Lanes[j].Members.SubscriptionIDs)
		}
	}
	for i := range d.ShareLinks {
		rewrite(d.ShareLinks[i].Selection.SubscriptionIDs)
	}
}

func importBackup(w http.ResponseWriter, r *http.Request) error {
	var req model.BackupImportRequest
	if err := apiregistry.DecodeJSON(r, &req); err != nil {
		return err
	}
	if req.Mode != model.ImportReplace && req.Mode != model.ImportAppend {
		return badRequest("恢复方式（mode）须为 replace 或 append")
	}
	content, err := readBackup(req.File)
	if err != nil {
		return err
	}
	store, err := openStore(r.Context())
	if err != nil {
		return err
	}
	var res model.BackupImportResult
	_, err = store.Update(r.Context(), func(doc *settings.Document) error {
		res = model.BackupImportResult{Imported: map[string]int{}, Skipped: map[string]int{}}
		// 鉴权数据从不经手;内核管理接口密钥保留本机现值。
		secret := doc.Kernel.ClashAPISecret
		if req.Mode == model.ImportReplace {
			replaceInto(doc, content, &res)
		} else {
			appendInto(doc, content, &res)
		}
		doc.Kernel.ClashAPISecret = secret
		fillLists(doc)
		return nil
	})
	if err != nil {
		return err
	}
	res.Apply = deploy(r.Context())
	return apiregistry.OK(w, res)
}

// replaceInto 备份里有的部分整体覆盖现有部分,没有的部分不动。
func replaceInto(doc *settings.Document, c *backupContent, res *model.BackupImportResult) {
	survivorGroups, survivorChains := len(doc.Groups), len(doc.Chains)
	if c.present[settings.SectionGroups] {
		survivorGroups = 0
	}
	if c.present[settings.SectionChains] {
		survivorChains = 0
	}
	dst, src := partTargets(doc), partTargets(&c.doc)
	for s := range c.present {
		reflect.ValueOf(dst[s]).Elem().Set(reflect.ValueOf(src[s]).Elem())
		res.Imported[string(s)] = partCount(&c.doc, s)
	}
	settings.StabilizeLineMarks(doc, survivorGroups, survivorChains)
}

// partCount 一个部分的条数:列表为对象数,分流为条目数,其余部分记 1。
func partCount(d *settings.Document, s settings.Section) int {
	if s == settings.SectionRouting {
		return len(d.Routing.Entries)
	}
	if v := reflect.ValueOf(partTargets(d)[s]).Elem(); v.Kind() == reflect.Slice {
		return v.Len()
	}
	return 1
}

// appendInto 以 id 为键的列表逐个追加;非列表的部分与分流的标量项保持现状。
// 先决定每个对象追加还是跳过(同时记下 id 的改写),再统一改写追加对象里的引用,最后写入文档。
func appendInto(doc *settings.Document, c *backupContent, res *model.BackupImportResult) {
	a := newAppender(doc)
	src := &c.doc
	count := func(s settings.Section, added, skipped int) {
		res.Imported[string(s)] = added
		if skipped > 0 {
			res.Skipped[string(s)] = skipped
		}
	}
	var (
		subs    []model.Subscription
		groups  []model.Group
		chains  []model.Chain
		terms   []model.TerminalPolicy
		servers []model.SharedServer
		links   []model.ShareLink
		entries []model.RoutingEntry
		skipped int
	)
	if c.present[settings.SectionSubscriptions] {
		subs, skipped = merge(a, settings.SectionSubscriptions, doc.Subscriptions, src.Subscriptions,
			func(x *model.Subscription) (*string, string) { return &x.ID, x.Name })
		count(settings.SectionSubscriptions, len(subs), skipped)
	}
	if c.present[settings.SectionGroups] {
		groups, skipped = merge(a, settings.SectionGroups, doc.Groups, src.Groups,
			func(x *model.Group) (*string, string) { return &x.ID, x.Name })
		count(settings.SectionGroups, len(groups), skipped)
	}
	if c.present[settings.SectionChains] {
		chains, skipped = merge(a, settings.SectionChains, doc.Chains, src.Chains,
			func(x *model.Chain) (*string, string) { return &x.ID, x.Name })
		count(settings.SectionChains, len(chains), skipped)
	}
	if c.present[settings.SectionTerminals] {
		terms, skipped = merge(a, settings.SectionTerminals, doc.Terminals, src.Terminals,
			func(x *model.TerminalPolicy) (*string, string) { return &x.ID, x.Name })
		count(settings.SectionTerminals, len(terms), skipped)
	}
	if c.present[settings.SectionSharedServers] {
		servers, skipped = merge(a, settings.SectionSharedServers, doc.SharedServers, src.SharedServers,
			func(x *model.SharedServer) (*string, string) { return &x.ID, x.Name })
		count(settings.SectionSharedServers, len(servers), skipped)
	}
	if c.present[settings.SectionShareLinks] {
		links, skipped = merge(a, settings.SectionShareLinks, doc.ShareLinks, src.ShareLinks,
			func(x *model.ShareLink) (*string, string) { return &x.ID, x.Name })
		count(settings.SectionShareLinks, len(links), skipped)
	}
	if c.present[settings.SectionRouting] {
		entries, skipped = merge(a, settings.SectionRouting, doc.Routing.Entries, src.Routing.Entries,
			func(x *model.RoutingEntry) (*string, string) { return &x.ID, x.Name })
		count(settings.SectionRouting, len(entries), skipped)
	}

	for i := range groups {
		groups[i] = a.group(groups[i])
	}
	for i := range chains {
		chains[i].Hops = a.refs(chains[i].Hops)
	}
	for i := range terms {
		terms[i].Exit = a.exit(terms[i].Exit)
	}
	for i := range servers {
		servers[i].Exit = a.exit(servers[i].Exit)
	}
	for i := range links {
		links[i].Selection.SubscriptionIDs = a.subscriptionIDs(links[i].Selection.SubscriptionIDs)
	}
	for i := range entries {
		entries[i].Exit = a.ref(entries[i].Exit)
	}

	prevGroups, prevChains := len(doc.Groups), len(doc.Chains)
	doc.Subscriptions = append(doc.Subscriptions, subs...)
	doc.Groups = append(doc.Groups, groups...)
	doc.Chains = append(doc.Chains, chains...)
	settings.StabilizeLineMarks(doc, prevGroups, prevChains)
	doc.Terminals = append(doc.Terminals, terms...)
	doc.SharedServers = append(doc.SharedServers, servers...)
	doc.ShareLinks = append(doc.ShareLinks, links...)
	doc.Routing.Entries = append(doc.Routing.Entries, entries...)
}

// appender 追加时的 id 记录。
type appender struct {
	// used 文档里已在用的全部 id(各列表合计),追加的对象若与其中任何一个相同就换新 id。
	used map[string]bool
	// remap 按部分记下备份里的旧 id → 现在应指向的 id(同名跳过的指向现有同名对象,换新 id 的指向新 id)。
	remap map[settings.Section]map[string]string
}

func newAppender(doc *settings.Document) *appender {
	return &appender{used: usedIDs(doc), remap: map[settings.Section]map[string]string{}}
}

// usedIDs 文档里已在用的全部 id(各列表合计,空 id 不计)。
func usedIDs(doc *settings.Document) map[string]bool {
	used := map[string]bool{}
	mark := func(id string) {
		if id != "" {
			used[id] = true
		}
	}
	for _, x := range doc.Subscriptions {
		mark(x.ID)
	}
	for _, x := range doc.Groups {
		mark(x.ID)
	}
	for _, x := range doc.Chains {
		mark(x.ID)
	}
	for _, x := range doc.Terminals {
		mark(x.ID)
	}
	for _, x := range doc.SharedServers {
		mark(x.ID)
	}
	for _, x := range doc.ShareLinks {
		mark(x.ID)
	}
	for _, x := range doc.Routing.Entries {
		mark(x.ID)
	}
	return used
}

// merge 决定备份里一个列表的每个对象是追加还是跳过,返回要追加的对象(已换好 id)与跳过的条数。
// 与现有对象(或本次已追加的对象)id 相同、或名称相同(去首尾空白、大小写不敏感)的跳过。
func merge[T any](a *appender, s settings.Section, existing, incoming []T, key func(*T) (*string, string)) ([]T, int) {
	ids := map[string]string{}   // 已有或已处理过的 id → 该对象现在的 id
	names := map[string]string{} // 名称 → 对象 id
	for i := range existing {
		id, name := key(&existing[i])
		ids[*id] = *id
		if n := nameKey(name); n != "" {
			if _, dup := names[n]; !dup {
				names[n] = *id
			}
		}
	}
	var added []T
	skipped := 0
	for _, item := range incoming {
		id, name := key(&item)
		old, n := *id, nameKey(name)
		if _, dup := ids[old]; dup && old != "" {
			skipped++
			continue
		}
		if to, dup := names[n]; dup && n != "" {
			skipped++
			a.link(s, old, to)
			if old != "" {
				ids[old] = to
			}
			continue
		}
		if old == "" || a.used[old] {
			*id = a.newID()
			a.link(s, old, *id)
		}
		a.used[*id] = true
		if old != "" {
			ids[old] = *id
		}
		ids[*id] = *id
		if n != "" {
			names[n] = *id
		}
		added = append(added, item)
	}
	return added, skipped
}

func nameKey(name string) string {
	return strings.ToLower(strings.TrimSpace(name))
}

func (a *appender) link(s settings.Section, from, to string) {
	if from == "" || from == to {
		return
	}
	if a.remap[s] == nil {
		a.remap[s] = map[string]string{}
	}
	a.remap[s][from] = to
}

// newID 返回一个未被占用的 16 位十六进制随机 id。
func (a *appender) newID() string { return newRandomID(a.used) }

// newRandomID 返回一个不在 used 里的 16 位十六进制随机 id。
func newRandomID(used map[string]bool) string {
	for {
		var b [8]byte
		_, _ = rand.Read(b[:])
		if id := hex.EncodeToString(b[:]); !used[id] {
			return id
		}
	}
}

// ref 改写对节点组 / 链式代理的引用;节点 id 由订阅与节点原始名决定,不在这里改写。
func (a *appender) ref(r model.MemberRef) model.MemberRef {
	var s settings.Section
	switch r.Kind {
	case model.RefGroup:
		s = settings.SectionGroups
	case model.RefChain:
		s = settings.SectionChains
	default:
		return r
	}
	if to, ok := a.remap[s][r.ID]; ok {
		r.ID = to
	}
	return r
}

func (a *appender) refs(in []model.MemberRef) []model.MemberRef {
	if in == nil {
		return nil
	}
	out := make([]model.MemberRef, len(in))
	for i, r := range in {
		out[i] = a.ref(r)
	}
	return out
}

func (a *appender) exit(p *model.ExitRef) *model.ExitRef {
	if p == nil {
		return nil
	}
	r := a.ref(*p)
	return &r
}

func (a *appender) subscriptionIDs(in []string) []string {
	if in == nil {
		return nil
	}
	out := make([]string, len(in))
	for i, id := range in {
		out[i] = id
		if to, ok := a.remap[settings.SectionSubscriptions][id]; ok {
			out[i] = to
		}
	}
	return out
}

func (a *appender) members(m model.GroupMembers) model.GroupMembers {
	m.Refs = a.refs(m.Refs)
	m.SubscriptionIDs = a.subscriptionIDs(m.SubscriptionIDs)
	return m
}

func (a *appender) group(g model.Group) model.Group {
	g.Members = a.members(g.Members)
	if g.Lanes != nil {
		lanes := make([]model.FailoverLane, len(g.Lanes))
		for i, l := range g.Lanes {
			l.Members = a.members(l.Members)
			lanes[i] = l
		}
		g.Lanes = lanes
	}
	return g
}

// fillLists 把列表字段补成空切片:存储约定列表一律为 [] 而不是 null。
func fillLists(d *settings.Document) {
	if d.Subscriptions == nil {
		d.Subscriptions = []model.Subscription{}
	}
	if d.Groups == nil {
		d.Groups = []model.Group{}
	}
	if d.Terminals == nil {
		d.Terminals = []model.TerminalPolicy{}
	}
	if d.Chains == nil {
		d.Chains = []model.Chain{}
	}
	if d.SharedServers == nil {
		d.SharedServers = []model.SharedServer{}
	}
	if d.ShareLinks == nil {
		d.ShareLinks = []model.ShareLink{}
	}
	if d.Routing.Entries == nil {
		d.Routing.Entries = []model.RoutingEntry{}
	}
	if d.DNS.ProxyServers == nil {
		d.DNS.ProxyServers = []settings.DNSServer{}
	}
	if d.DNS.DirectServers == nil {
		d.DNS.DirectServers = []settings.DNSServer{}
	}
}

// deploy 恢复成功后整体下发。Applier 未接线时返回 nil(结果里不带 apply)。
// 下发报错时恢复本身仍算成功:沿用 Applier 返回的结果,mode 为空时填 none,ok 置为 false,
// error 换成规整后的错误(不外露内部原文)。
func deploy(ctx context.Context) *model.ApplyResult {
	applier, err := ports.Use[ports.Applier](ctx)
	if err != nil {
		logger().Warn("backup imported; applier not wired, settings not sent to the kernel", "err", err)
		return nil
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), applyTimeout)
	defer cancel()
	res, err := applier.Apply(ctx, ports.ApplyRequest{Scope: ports.ApplyFull, Reason: "backup import"})
	if err != nil {
		logger().Warn("apply after backup import failed", "err", err)
		if res.Mode == "" {
			res.Mode = model.ApplyNone
		}
		res.OK = false
		res.Error = apiregistry.AsError(err)
	}
	return &res
}
