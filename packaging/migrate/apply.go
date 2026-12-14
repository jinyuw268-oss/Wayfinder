package migrate

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"wayfinder/internal/model"
	"wayfinder/internal/settings"
)

// clone 经 JSON 深拷贝,写进文档的内容与迁移计划互不共享切片。
func clone[T any](v T) T {
	raw, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	var out T
	if err := json.Unmarshal(raw, &out); err != nil {
		panic(err)
	}
	return out
}

// factoryGroups 出厂默认的节点组。测试里替换它,不必登记默认值(重复登记会 panic)也能测保留与改名。
var factoryGroups = func() []model.Group { return settings.NewDefault().Groups }

// applied apply 的结果。
type applied struct {
	// notes 要补在迁移条目上的说明:条目序号 → 说明。
	notes map[int][]string
	// removed 目标里因迁移被删除的对象(apply 返回错误时是将被删除的对象);只有名字与原因,不含取值。
	removed []Item
}

func (a *applied) remove(section settings.Section, name, reason string) {
	a.removed = append(a.removed, Item{Section: string(section), Name: name, Status: statusRemoved, Reason: reason})
}

// apply 把迁移内容写进 doc(Store.Update 交来的副本)。返回错误时 doc 保持原样;返回的 applied 在出错时
// 也可能非空,列出将被删除的对象,供输出说明。
//
//   - 旧数据里有订阅时,目标里的订阅换成迁移的订阅;没有时目标里的订阅保持原样;
//   - 旧数据里有节点组时,目标里出厂默认以外的节点组换成迁移的组,出厂默认的组保留,迁移的组接在后面;
//     没有时目标里的节点组保持原样。旧版的出厂组合并进新版的出厂组,不再并存(见 mergeFactoryGroups);
//   - 目标里的分流条目保留,迁移的条目排在最前;出口断开(见 lostRefs.ref)的自建条目一并删除,内置条目不可删除,
//     断开时按最后一条处理;
//   - 迁移内容含订阅或节点组、而目标里已有订阅或自建节点组时,不加 force 即返回 conflict,并说明加 force
//     会删除哪些对象;加 force 时被删除的对象逐条记进 removed;
//   - id 或名字与保留下来的对象相同时,迁移的对象改用新的 id 或名字;
//   - 写入后保留下来的设置若仍引用被删的对象,返回 conflict,不留下断开的引用。有订阅被删、又没有用同一 id
//     重建时,任何按 id 引用单个节点的地方都算断开(见 lostRefs.ref);
//   - 分流条目的规则集在 build 时按面板默认来源核对;目标设置用的是自定义规则集来源时,给因此需要手动处理的条目
//     补一句说明(那些规则集在自定义来源里可能有)。
func (p *plan) apply(doc *settings.Document, force bool) (*applied, error) {
	res := &applied{notes: map[int][]string{}}
	if doc.Routing.RuleSetSource != "" {
		for _, i := range p.ruleSetManual {
			res.notes[i] = append(res.notes[i], customSourceNote)
		}
	}
	factory := factoryGroups()
	isFactory := func(g model.Group) bool {
		for _, f := range factory {
			if f.Name == g.Name && f.Type == g.Type {
				return true
			}
		}
		return false
	}
	userGroups := 0
	for _, g := range doc.Groups {
		if !isFactory(g) {
			userGroups++
		}
	}
	needForce := (len(p.subs) > 0 || len(p.groups) > 0) && (len(doc.Subscriptions) > 0 || userGroups > 0)

	// 改在 doc 的浅拷贝上:下面只整体替换字段与切片,不改动 doc 切片里的元素,出错时 doc 保持原样。
	work := *doc
	removedSubs, removedGroups := map[string]bool{}, map[string]string{}
	if len(p.subs) > 0 {
		for _, s := range work.Subscriptions {
			removedSubs[s.ID] = true
			res.remove(settings.SectionSubscriptions, "订阅"+quoted(s.Name), "目标里原有的订阅，换成旧数据的订阅")
		}
		work.Subscriptions = clone(p.subs)
	}
	idMap := map[string]string{}
	if len(p.groups) > 0 {
		kept := []model.Group{}
		usedIDs, usedNames := map[string]bool{}, map[string]bool{}
		for _, g := range work.Groups {
			if isFactory(g) {
				kept = append(kept, g)
				usedIDs[g.ID], usedNames[g.Name] = true, true
				continue
			}
			removedGroups[g.ID] = g.Name
			res.remove(settings.SectionGroups, "节点组"+quoted(g.Name), "目标里原有的自建节点组，换成旧数据的节点组")
		}
		migrated := p.mergeFactoryGroups(clone(p.groups), kept, idMap, res)
		for i, g := range migrated {
			id := g.ID
			for n := 2; usedIDs[id]; n++ {
				id = fmt.Sprintf("%s-%d", g.ID, n)
			}
			usedIDs[id], idMap[g.ID] = true, id
			if name := uniqueName(g.Name, usedNames); name != g.Name {
				item := p.groupItem[g.ID]
				res.notes[item] = append(res.notes[item], "与新面板已有的节点组重名，改名为"+quoted(name))
				migrated[i].Name = name
			}
			migrated[i].ID = id
		}
		for i := range migrated {
			for j, r := range migrated[i].Members.Refs {
				migrated[i].Members.Refs[j] = remapRef(r, idMap)
			}
		}
		work.Groups = append(kept, migrated...)
	}
	lost := lostAfter(&work, removedSubs, removedGroups)

	// 目标里的分流条目:出口断开(指向被删的节点组,或在有订阅被替换时指向单个节点)的自建条目删除,其余照常保留。
	kept := make([]model.RoutingEntry, 0, len(work.Routing.Entries))
	for _, e := range work.Routing.Entries {
		if !e.Builtin && lost.ref(&e.Exit) {
			res.remove(settings.SectionRouting, "分流"+quoted(e.Name), lost.why(e.Exit)+"，条目一并删除")
			continue
		}
		kept = append(kept, e)
	}
	if len(p.entries) > 0 {
		usedIDs, usedNames := map[string]bool{}, map[string]bool{}
		for _, e := range kept {
			usedIDs[e.ID], usedNames[e.Name] = true, true
		}
		entries := clone(p.entries)
		for i, e := range entries {
			item := p.entryItem[e.ID]
			id := e.ID
			for n := 2; usedIDs[id]; n++ {
				id = fmt.Sprintf("%s-%d", e.ID, n)
			}
			usedIDs[id] = true
			if name := uniqueName(e.Name, usedNames); name != e.Name {
				res.notes[item] = append(res.notes[item], "与新面板已有的分流条目重名，改名为"+quoted(name))
				entries[i].Name = name
			}
			entries[i].ID, entries[i].Exit = id, remapRef(e.Exit, idMap)
		}
		work.Routing.Entries = append(entries, kept...)
	} else if len(kept) != len(work.Routing.Entries) {
		work.Routing.Entries = kept
	}
	if p.fallback != nil {
		work.Routing.Fallback = remapRef(*p.fallback, idMap)
	}
	for _, set := range p.setters {
		set(&work)
	}

	refs := danglingRefs(&work, lost)
	if needForce && !force {
		return res, forceConflict(len(doc.Subscriptions), userGroups, res.removed, refs)
	}
	if len(refs) > 0 {
		return res, model.Errorf(model.CodeConflict,
			"覆盖后 %s 会引用被删掉的订阅、节点组或原订阅里的节点；请先在新面板里改掉这些引用再迁移", listNames(refs, 5))
	}
	settings.FillMissingMarks(&work)
	if work.Panel.Sites == nil {
		work.Panel.Sites = settings.DefaultWatchSites()
	}
	*doc = work
	return res, nil
}

// mergeFactoryGroups 把旧版的出厂组合并进目标里保留下来的出厂组(kept),返回其余照常迁移的组。按角色合并:类型相同
// (自动择优对自动择优、手动选择对手动选择),两边的成员都是全部订阅的全部节点(动态取法、没有别的条件)时就是同一个组;
// 否则两个自动组成员一样却各自择优,分流条目与内置条目可能选中不同的节点。合并后旧组不单列,引用它的分流条目、兜底出口
// 与别的组的成员都改指出厂组(经 idMap);旧组设了的测速参数(用户在旧面板里改过的)覆盖到出厂组上,出厂组的 id 与名字
// 不变。每个出厂组至多合并一个旧组,目标里的出厂组改过成员时不合并。合并了什么写在旧组的迁移条目上。
func (p *plan) mergeFactoryGroups(migrated, kept []model.Group, idMap map[string]string, res *applied) []model.Group {
	taken := map[int]bool{}
	var rest []model.Group
	for _, g := range migrated {
		j := -1
		if (g.Type == model.GroupURLTest || g.Type == model.GroupSelector) && allNodes(g.Members) {
			for i, f := range kept {
				if !taken[i] && f.Type == g.Type && allNodes(f.Members) {
					j = i
					break
				}
			}
		}
		if j < 0 {
			rest = append(rest, g)
			continue
		}
		taken[j] = true
		f := &kept[j]
		idMap[g.ID] = f.ID
		notes := []string{"合并进新面板出厂的" + quoted(f.Name) + "（同为" + groupRole(g.Type) + "、成员都是全部订阅的全部节点）"}
		if params := overrideProbe(&f.Probe, g.Probe); len(params) > 0 {
			notes = append(notes, "沿用旧组的"+strings.Join(params, "、"))
		}
		if refs := p.refsToGroup(g.ID); refs != "" {
			notes = append(notes, refs+"改指"+quoted(f.Name))
		}
		item := p.groupItem[g.ID]
		res.notes[item] = append(res.notes[item], joinNotes(notes...))
		for _, e := range p.entries {
			if e.Exit == groupRefOf(g.ID) {
				res.notes[p.entryItem[e.ID]] = append(res.notes[p.entryItem[e.ID]], "出口改指合并后的"+quoted(f.Name))
			}
		}
	}
	return rest
}

// allNodes 报告组成员是不是全部订阅的全部节点:动态取法,没有成员引用、来源订阅与名称筛选。
func allNodes(m model.GroupMembers) bool {
	return m.Mode == model.MembersDynamic && len(m.Refs) == 0 && len(m.SubscriptionIDs) == 0 && m.Include == "" && m.Exclude == ""
}

func groupRole(t model.GroupType) string {
	if t == model.GroupURLTest {
		return "自动择优"
	}
	return "手动选择"
}

// overrideProbe 把 from 里设了的测速参数写到 to 上,返回写了哪几项(按参数名)。
func overrideProbe(to *model.ProbeParams, from model.ProbeParams) []string {
	var set []string
	if from.URL != "" {
		to.URL, set = from.URL, append(set, "测速地址")
	}
	if from.AcceptStatus != "" {
		to.AcceptStatus, set = from.AcceptStatus, append(set, "可接受状态码")
	}
	if from.TimeoutMs != 0 {
		to.TimeoutMs, set = from.TimeoutMs, append(set, "测速超时")
	}
	if from.IntervalSec != 0 {
		to.IntervalSec, set = from.IntervalSec, append(set, "检查间隔")
	}
	if from.ToleranceMs != 0 {
		to.ToleranceMs, set = from.ToleranceMs, append(set, "切换容差")
	}
	return set
}

// refsToGroup 迁移内容里引用这个组的地方,如「2 个分流条目、兜底出口与 1 个节点组的成员」;没有时为空串。
func (p *plan) refsToGroup(id string) string {
	ref := groupRefOf(id)
	entries, groups := 0, 0
	for _, e := range p.entries {
		if e.Exit == ref {
			entries++
		}
	}
	for _, g := range p.groups {
		if slices.Contains(g.Members.Refs, ref) {
			groups++
		}
	}
	var parts []string
	if entries > 0 {
		parts = append(parts, fmt.Sprintf("%d 个分流条目", entries))
	}
	if p.fallback != nil && *p.fallback == ref {
		parts = append(parts, "兜底出口")
	}
	if groups > 0 {
		parts = append(parts, fmt.Sprintf("%d 个节点组的成员", groups))
	}
	switch len(parts) {
	case 0:
		return ""
	case 1:
		return parts[0]
	}
	last, sep := parts[len(parts)-1], "与"
	if last[0] >= '0' && last[0] <= '9' {
		sep = "与 "
	}
	return strings.Join(parts[:len(parts)-1], "、") + sep + last
}

func groupRefOf(id string) model.MemberRef { return model.MemberRef{Kind: model.RefGroup, ID: id} }

// forceConflict 目标里已有订阅或自建节点组、又没有加 --force 时的 conflict:说明加 --force 会删除什么。
func forceConflict(subs, groups int, removed []Item, refs []string) error {
	msg := fmt.Sprintf("目标设置里已有 %d 个订阅、%d 个自建节点组", subs, groups)
	if len(removed) > 0 {
		names := make([]string, len(removed))
		for i, it := range removed {
			names[i] = it.Name
		}
		msg += fmt.Sprintf("；加 --force 将删除 %d 项（%s），其余设置保持原样", len(names), listNames(names, 8))
	} else {
		msg += "；加 --force 时它们保持原样"
	}
	if len(refs) > 0 {
		return model.NewError(model.CodeConflict, msg+fmt.Sprintf(";%s 引用了将被删除的对象，请先在新面板里改掉这些引用再迁移",
			listNames(refs, 5)))
	}
	return model.NewError(model.CodeConflict, msg+"；确认后加 --force 重新运行")
}

// lostRefs 被删掉、又没有用同一 id 重建的订阅与节点组。
type lostRefs struct {
	subs map[string]bool
	// groups 节点组 id → 名字。
	groups map[string]string
}

// lostAfter 按写入后的 doc 算出断开的对象:被删对象的 id 在 doc 里已经没有了。
func lostAfter(doc *settings.Document, removedSubs map[string]bool, removedGroups map[string]string) lostRefs {
	l := lostRefs{subs: map[string]bool{}, groups: map[string]string{}}
	have := map[string]bool{}
	for _, s := range doc.Subscriptions {
		have[s.ID] = true
	}
	for id := range removedSubs {
		if !have[id] {
			l.subs[id] = true
		}
	}
	have = map[string]bool{}
	for _, g := range doc.Groups {
		have[g.ID] = true
	}
	for id, name := range removedGroups {
		if !have[id] {
			l.groups[id] = name
		}
	}
	return l
}

// ref 报告引用是否断开:指向被删掉的节点组,或在有订阅被删掉时指向任何单个节点。节点 id 的格式不在契约里,
// 不从中拆出订阅 id,所以只要有订阅被删,节点引用一律当作断开。
func (l lostRefs) ref(r *model.MemberRef) bool {
	if r == nil {
		return false
	}
	switch r.Kind {
	case model.RefNode:
		return len(l.subs) > 0
	case model.RefGroup:
		_, gone := l.groups[r.ID]
		return gone
	}
	return false
}

// nodesGone 报告按 id 列出的节点是否断开(规则同 ref)。
func (l lostRefs) nodesGone(nodeIDs []string) bool {
	return len(nodeIDs) > 0 && len(l.subs) > 0
}

// why 说明 ref 为真的出口断在哪里(只写名字)。
func (l lostRefs) why(r model.MemberRef) string {
	if r.Kind == model.RefNode {
		return "出口是单个节点，目标里原有的订阅被替换后无法确认这个节点还在"
	}
	return "出口是被删除的节点组" + quoted(l.groups[r.ID])
}

// subsGone 报告 ids 里是否有被删掉的订阅。
func (l lostRefs) subsGone(ids []string) bool {
	for _, id := range ids {
		if l.subs[id] {
			return true
		}
	}
	return false
}

func remapRef(r model.MemberRef, idMap map[string]string) model.MemberRef {
	if r.Kind == model.RefGroup {
		if id, ok := idMap[r.ID]; ok {
			r.ID = id
		}
	}
	return r
}

// danglingRefs 列出文档里引用了已删除(且没有同 id 新对象)的订阅、节点组或原订阅里的节点的地方。
func danglingRefs(doc *settings.Document, lost lostRefs) []string {
	badRef, badSubs := lost.ref, lost.subsGone
	badMembers := func(m model.GroupMembers) bool {
		for i := range m.Refs {
			if badRef(&m.Refs[i]) {
				return true
			}
		}
		return badSubs(m.SubscriptionIDs)
	}
	var out []string
	for _, g := range doc.Groups {
		bad := badMembers(g.Members)
		for _, l := range g.Lanes {
			bad = bad || badMembers(l.Members)
		}
		if bad {
			out = append(out, "节点组"+quoted(g.Name))
		}
	}
	for i, e := range doc.Routing.Entries {
		if badRef(&doc.Routing.Entries[i].Exit) {
			out = append(out, "分流"+quoted(e.Name))
		}
	}
	if badRef(&doc.Routing.Fallback) {
		out = append(out, "分流兜底出口")
	}
	for _, t := range doc.Terminals {
		if badRef(t.Exit) {
			out = append(out, "终端分流"+quoted(t.Name))
		}
	}
	for _, c := range doc.Chains {
		for i := range c.Hops {
			if badRef(&c.Hops[i]) {
				out = append(out, "链式代理"+quoted(c.Name))
				break
			}
		}
	}
	for _, s := range doc.SharedServers {
		if badRef(s.Exit) {
			out = append(out, "共享网络"+quoted(s.Name))
		}
	}
	for _, l := range doc.ShareLinks {
		if badSubs(l.Selection.SubscriptionIDs) || lost.nodesGone(l.Selection.NodeIDs) {
			out = append(out, "订阅分享"+quoted(l.Name))
		}
	}
	for _, list := range [][]settings.DNSServer{doc.DNS.ProxyServers, doc.DNS.DirectServers, doc.DNS.NodeServers} {
		for _, s := range list {
			if badRef(s.Exit) {
				out = append(out, "DNS 服务器"+quoted(dnsShown(s.Address)))
			}
		}
	}
	return out
}

// record 把 apply 返回的说明补到条目上,并把被删除(或将被删除)的目标对象记成条目。
func (p *plan) record(a *applied) {
	if a == nil {
		return
	}
	for i, ns := range a.notes {
		p.note(i, strings.Join(ns, "；"))
	}
	p.items = append(p.items, a.removed...)
}
