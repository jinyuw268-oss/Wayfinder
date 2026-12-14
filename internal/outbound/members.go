package outbound

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"wayfinder/internal/kconfig"
	"wayfinder/internal/model"
	"wayfinder/internal/noderate"
	"wayfinder/internal/ports"
	"wayfinder/internal/settings"
)

// member 换算后的一个组成员。
type member struct {
	Ref model.MemberRef
	// Tag 内核标签,即显示名。
	Tag string
	// Type 节点协议、组类型、chain、direct 或 reject。
	Type string
}

// catalog 一次计算(生成配置、代理页、选择、校验)用到的对象表。只读设置与节点,不改它们。
type catalog struct {
	doc    *settings.Document
	nodes  []ports.NodeDefinition
	nodeIx map[string]int
	groups map[string]*model.Group
	chains map[string]*model.Chain
	// shells 故障转移组 id → 各页签外壳的标签(按页签顺序)。
	shells map[string][]string
	regex  map[string]*regexp.Regexp
	// allChains 为 true 时引用图也经过已停用的链式代理(保存时的环检查);
	// 生成配置时为 false:停用的链由 routing 写成没有依赖的 block 出站,经它的引用不成环,也不影响组的先后。
	allChains bool
}

func newCatalog(doc *settings.Document, nodes []ports.NodeDefinition) *catalog {
	c := &catalog{
		doc:    doc,
		nodes:  nodes,
		nodeIx: make(map[string]int, len(nodes)),
		groups: make(map[string]*model.Group, len(doc.Groups)),
		chains: make(map[string]*model.Chain, len(doc.Chains)),
		shells: map[string][]string{},
		regex:  map[string]*regexp.Regexp{},
	}
	for i, n := range nodes {
		if _, dup := c.nodeIx[n.Node.ID]; !dup {
			c.nodeIx[n.Node.ID] = i
		}
	}
	for i := range doc.Groups {
		if _, dup := c.groups[doc.Groups[i].ID]; !dup {
			c.groups[doc.Groups[i].ID] = &doc.Groups[i]
		}
	}
	for i := range doc.Chains {
		if _, dup := c.chains[doc.Chains[i].ID]; !dup {
			c.chains[doc.Chains[i].ID] = &doc.Chains[i]
		}
	}
	c.assignShells()
	return c
}

// shellTag 故障转移组第 i 个(从 0 起)页签外壳的基本标签。
func shellTag(group string, i int) string {
	return fmt.Sprintf("%s · 页签%d", group, i+1)
}

// assignShells 按组的配置顺序、页签顺序给外壳分配标签;与节点、组、链式代理、直连 / 拒绝或先分配的外壳
// 重名时依次加后缀 " 2"、" 3"……(组名与链名优先保留)。
func (c *catalog) assignShells() {
	taken := map[string]bool{kconfig.TagDirect: true, kconfig.TagReject: true}
	for _, n := range c.nodes {
		taken[n.Node.Name] = true
	}
	for _, g := range c.doc.Groups {
		taken[g.Name] = true
	}
	for _, ch := range c.doc.Chains {
		taken[ch.Name] = true
	}
	for _, g := range c.doc.Groups {
		if _, dup := c.shells[g.ID]; dup || g.Type != model.GroupFailover {
			continue
		}
		tags := make([]string, len(g.Lanes))
		for i := range g.Lanes {
			base := shellTag(g.Name, i)
			tag := base
			for n := 2; taken[tag]; n++ {
				tag = fmt.Sprintf("%s %d", base, n)
			}
			taken[tag] = true
			tags[i] = tag
		}
		c.shells[g.ID] = tags
	}
}

// rejectMember 拒绝出站这个成员;引用失效的成员也换成它。
var rejectMember = member{Ref: model.MemberRef{Kind: model.RefReject}, Tag: kconfig.TagReject, Type: string(model.RefReject)}

// resolve 把一个引用换算成成员。链式代理不论启用与否都以链名为标签:routing 给每条链写出同名出站,停用或
// 跳点失效的链是 block 出站。引用的节点、组或链已不存在时换成拒绝出站。两种情况经该成员的流量都被断开,
// 与 routing 的分流出口、share 的共享网络出口一致,不会改走直连或别的出口。
func (c *catalog) resolve(ref model.MemberRef) member {
	switch ref.Kind {
	case model.RefNode:
		if i, ok := c.nodeIx[ref.ID]; ok {
			n := c.nodes[i].Node
			return member{Ref: ref, Tag: n.Name, Type: string(n.Type)}
		}
	case model.RefGroup:
		if g, ok := c.groups[ref.ID]; ok {
			return member{Ref: ref, Tag: g.Name, Type: string(g.Type)}
		}
	case model.RefChain:
		if ch, ok := c.chains[ref.ID]; ok {
			return member{Ref: ref, Tag: ch.Name, Type: string(model.RefChain)}
		}
	case model.RefDirect:
		return member{Ref: model.MemberRef{Kind: model.RefDirect}, Tag: kconfig.TagDirect, Type: string(model.RefDirect)}
	}
	return rejectMember
}

// members 换算一份成员定义:Refs 按序,动态模式再按订阅与节点顺序收入节点,按标签去重,
// 然后按倍率上限和「排除未标明」去掉节点。第二个返回值是倍率拿掉的节点数(名称规则拿掉的不算)。
// owner 是组名,只用于错误信息;存量筛选规则不是有效的正则时返回 bad_request。
func (c *catalog) members(owner string, m model.GroupMembers) ([]member, int, error) {
	var out []member
	seen := map[string]bool{}
	add := func(x member) {
		if !seen[x.Tag] {
			seen[x.Tag] = true
			out = append(out, x)
		}
	}
	for _, ref := range m.Refs {
		add(c.resolve(ref))
	}
	if m.Mode != model.MembersDynamic {
		kept, n := c.applyRate(out, m)
		return kept, n, nil
	}
	include, err := c.compile(owner, "包含", m.Include)
	if err != nil {
		return nil, 0, err
	}
	exclude, err := c.compile(owner, "排除", m.Exclude)
	if err != nil {
		return nil, 0, err
	}
	var subs map[string]bool
	if len(m.SubscriptionIDs) > 0 {
		subs = make(map[string]bool, len(m.SubscriptionIDs))
		for _, id := range m.SubscriptionIDs {
			subs[id] = true
		}
	}
	for _, n := range c.nodes {
		switch {
		case subs != nil && !subs[n.Node.SubscriptionID]:
		case include != nil && !include.MatchString(n.Node.Name):
		case exclude != nil && exclude.MatchString(n.Node.Name):
		default:
			add(member{Ref: model.MemberRef{Kind: model.RefNode, ID: n.Node.ID}, Tag: n.Node.Name, Type: string(n.Node.Type)})
		}
	}
	kept, n := c.applyRate(out, m)
	return kept, n, nil
}

// applyRate 去掉超过上限的节点,以及在打开「排除未标明」时去掉未标明的节点。
// 组、链、直连、拒绝引用留着。返回去掉的节点个数。
func (c *catalog) applyRate(ms []member, spec model.GroupMembers) ([]member, int) {
	if spec.MaxRate == nil && !spec.ExcludeUnmarked {
		return ms, 0
	}
	out := make([]member, 0, len(ms))
	n := 0
	for _, m := range ms {
		if m.Ref.Kind != model.RefNode {
			out = append(out, m)
			continue
		}
		ix, ok := c.nodeIx[m.Ref.ID]
		if !ok {
			out = append(out, m)
			continue
		}
		rate := noderate.RateForNode(c.doc, c.nodes[ix].Node)
		switch {
		case rate.Status != model.RateMarked && spec.ExcludeUnmarked:
			n++
		case rate.Status == model.RateMarked && spec.MaxRate != nil && rate.Value > *spec.MaxRate:
			n++
		default:
			out = append(out, m)
		}
	}
	return out, n
}

// groupMembers 一个组在代理页展示的成员:urltest / selector 为 Members;故障转移为各页签成员依页签顺序合并去重。
// 第二个返回值是各页签因倍率拿掉的节点数之和。
func (c *catalog) groupMembers(g *model.Group) ([]member, int, error) {
	if g.Type != model.GroupFailover {
		return c.members(g.Name, g.Members)
	}
	var out []member
	seen := map[string]bool{}
	var dropped int
	for _, lane := range g.Lanes {
		ms, n, err := c.members(g.Name, lane.Members)
		if err != nil {
			return nil, 0, err
		}
		dropped += n
		for _, m := range ms {
			if !seen[m.Tag] {
				seen[m.Tag] = true
				out = append(out, m)
			}
		}
	}
	return out, dropped, nil
}

func (c *catalog) compile(owner, what, pattern string) (*regexp.Regexp, error) {
	if pattern == "" {
		return nil, nil
	}
	if re, ok := c.regex[pattern]; ok {
		return re, nil
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		return nil, model.Errorf(model.CodeBadRequest, "节点组「%s」的%s规则不是有效的正则表达式", owner, what)
	}
	c.regex[pattern] = re
	return re, nil
}

func tagsOf(ms []member) []string {
	out := make([]string, len(ms))
	for i, m := range ms {
		out[i] = m.Tag
	}
	return out
}

// objKey 引用图里的一个对象:组或链式代理。
type objKey struct {
	kind model.RefKind
	id   string
}

// refsOf 组直接引用的成员:urltest / selector 为 Members.Refs,故障转移为各页签的 Refs。
func refsOf(g *model.Group) []model.MemberRef {
	if g.Type != model.GroupFailover {
		return g.Members.Refs
	}
	var out []model.MemberRef
	for _, lane := range g.Lanes {
		out = append(out, lane.Members.Refs...)
	}
	return out
}

// deps 对象引用的组与链式代理(按引用顺序,只含仍存在的)。
func (c *catalog) deps(k objKey) []objKey {
	var refs []model.MemberRef
	switch k.kind {
	case model.RefGroup:
		if g := c.groups[k.id]; g != nil {
			refs = refsOf(g)
		}
	case model.RefChain:
		if ch := c.chains[k.id]; ch != nil {
			refs = ch.Hops
		}
	}
	var out []objKey
	for _, r := range refs {
		switch r.Kind {
		case model.RefGroup:
			if c.groups[r.ID] != nil {
				out = append(out, objKey{kind: r.Kind, id: r.ID})
			}
		case model.RefChain:
			if ch := c.chains[r.ID]; ch != nil && (ch.Enabled || c.allChains) {
				out = append(out, objKey{kind: r.Kind, id: r.ID})
			}
		}
	}
	return out
}

func (c *catalog) nameOf(k objKey) string {
	switch k.kind {
	case model.RefGroup:
		if g := c.groups[k.id]; g != nil {
			return "节点组「" + g.Name + "」"
		}
	case model.RefChain:
		if ch := c.chains[k.id]; ch != nil {
			return "链式代理「" + ch.Name + "」"
		}
	}
	return k.id
}

// walk 从 starts 依次深度优先遍历组与链式代理之间的引用,每个对象在它的依赖之后交给 visit(可为 nil);
// 发现环时返回 bad_request,message 写出环上的对象。
func (c *catalog) walk(starts []objKey, visit func(objKey)) error {
	const (
		visiting = 1
		done     = 2
	)
	state := map[objKey]int{}
	var stack []objKey
	var dfs func(k objKey) error
	dfs = func(k objKey) error {
		switch state[k] {
		case done:
			return nil
		case visiting:
			i := slices.Index(stack, k)
			names := make([]string, 0, len(stack)-i+1)
			for _, x := range stack[i:] {
				names = append(names, c.nameOf(x))
			}
			names = append(names, c.nameOf(k))
			return model.Errorf(model.CodeBadRequest, "引用成环：%s", strings.Join(names, " → "))
		}
		state[k] = visiting
		stack = append(stack, k)
		for _, d := range c.deps(k) {
			if err := dfs(d); err != nil {
				return err
			}
		}
		stack = stack[:len(stack)-1]
		state[k] = done
		if visit != nil {
			visit(k)
		}
		return nil
	}
	for _, s := range starts {
		if err := dfs(s); err != nil {
			return err
		}
	}
	return nil
}

// groupOrder 返回按依赖排好的组:被引用的组(含经链式代理间接引用的)在前,其余按配置顺序。
func (c *catalog) groupOrder() ([]*model.Group, error) {
	starts := make([]objKey, 0, len(c.doc.Groups))
	for _, g := range c.doc.Groups {
		starts = append(starts, objKey{kind: model.RefGroup, id: g.ID})
	}
	var out []*model.Group
	err := c.walk(starts, func(k objKey) {
		if k.kind == model.RefGroup {
			out = append(out, c.groups[k.id])
		}
	})
	return out, err
}
