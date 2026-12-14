package outbound

import (
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"wayfinder/internal/kconfig"
	"wayfinder/internal/model"
	"wayfinder/internal/noderate"
	"wayfinder/internal/ports"
	"wayfinder/internal/settings"
)

const (
	maxNameLen    = 64
	maxPatternLen = 1024
	maxURLLen     = 2048
	// minIntervalSec / maxIntervalSec 自动择优组检查间隔的取值范围。
	minIntervalSec = 10
	maxIntervalSec = 86400
	maxToleranceMs = 10000
	// minProbeTimeoutMs / maxProbeTimeoutMs 组测速超时的取值范围,与测速服务(internal/probe)校验的范围相同:
	// 内核的单节点测速接口按 16 位整数读取超时,上限取 30 秒。
	minProbeTimeoutMs = 500
	maxProbeTimeoutMs = 30000
)

// checkGroup 校验并规整待保存的组 g(就地修改)。doc 是本次写入前的设置,nodes 是当前节点,
// old 为修改前的版本(新增时为 nil)。返回的错误一律是 *model.Error。
//
// 规整:名称去首尾空白;成员引用与来源订阅去重;可接受状态码写成规范形式;
// urltest / selector 清空 Lanes,故障转移清空 Members(避免无关字段参与引用检查)。
func checkGroup(g *model.Group, doc *settings.Document, nodes []ports.NodeDefinition, old *model.Group) error {
	if err := checkGroupName(g, doc, nodes); err != nil {
		return err
	}
	v := newRefChecker(doc, nodes, old)
	switch g.Type {
	case model.GroupURLTest, model.GroupSelector:
		m, err := v.members(g.Members, "")
		if err != nil {
			return err
		}
		g.Members = m
		g.Lanes = nil
	case model.GroupFailover:
		if len(g.Lanes) < 2 {
			return model.NewError(model.CodeBadRequest, "故障转移组至少需要两个页签")
		}
		lanes := make([]model.FailoverLane, len(g.Lanes))
		for i, lane := range g.Lanes {
			where := fmt.Sprintf("第 %d 个页签：", i+1)
			lane.Name = strings.TrimSpace(lane.Name)
			if err := checkText(lane.Name, where+"名称"); err != nil {
				return err
			}
			if lane.Mode != model.LaneAuto && lane.Mode != model.LaneManual {
				return model.NewError(model.CodeBadRequest, where+"挑选方式不合法（应为 auto 或 manual）")
			}
			m, err := v.members(lane.Members, where)
			if err != nil {
				return err
			}
			if m.Mode == model.MembersStatic && len(m.Refs) == 0 {
				return model.NewError(model.CodeBadRequest, where+"没有成员来源，请添加成员或改用动态成员")
			}
			lane.Members = m
			lanes[i] = lane
		}
		g.Lanes = lanes
		g.Members = model.GroupMembers{Mode: model.MembersStatic}
	default:
		return model.NewError(model.CodeBadRequest, "节点组类型不合法（应为 urltest、selector 或 failover）")
	}
	if err := checkProbe(&g.Probe); err != nil {
		return err
	}
	return checkCycle(g, doc)
}

func checkGroupName(g *model.Group, doc *settings.Document, nodes []ports.NodeDefinition) error {
	g.Name = strings.TrimSpace(g.Name)
	if g.Name == "" {
		return model.NewError(model.CodeBadRequest, "节点组名称不能为空")
	}
	if err := checkText(g.Name, "节点组名称"); err != nil {
		return err
	}
	if kconfig.IsReservedName(g.Name) {
		return model.Errorf(model.CodeBadRequest, "「%s」是保留名称，请换一个", g.Name)
	}
	for _, o := range doc.Groups {
		if o.ID != g.ID && sameName(o.Name, g.Name) {
			return model.Errorf(model.CodeConflict, "已有同名节点组「%s」", o.Name)
		}
	}
	for _, ch := range doc.Chains {
		if sameName(ch.Name, g.Name) {
			return model.Errorf(model.CodeConflict, "名称与链式代理「%s」相同", ch.Name)
		}
	}
	for _, n := range nodes {
		if sameName(n.Node.Name, g.Name) {
			return model.Errorf(model.CodeConflict, "名称与节点「%s」相同", n.Node.Name)
		}
	}
	return nil
}

// sameName 名称比较不区分大小写、忽略首尾空白,与 routing 保存链式代理时查重名的比较相同:组、链与节点都是内核出站,
// 「HK」与「hk」两个出站让人分不清;两边比法一致,先建哪个、后建哪个都被拒。
func sameName(a, b string) bool {
	return strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b))
}

// checkText 名称类文本:长度与控制字符。
func checkText(s, what string) error {
	if utf8.RuneCountInString(s) > maxNameLen {
		return model.Errorf(model.CodeBadRequest, "%s过长（最多 %d 个字符）", what, maxNameLen)
	}
	if strings.ContainsFunc(s, unicode.IsControl) {
		return model.Errorf(model.CodeBadRequest, "%s不能含控制字符", what)
	}
	return nil
}

// refChecker 校验成员引用与来源订阅。修改时原本就有的引用即使对象暂时不在(如订阅刷新后节点消失)也保留,
// 生成配置时跳过;新加的引用必须指向现有对象。
type refChecker struct {
	doc       *settings.Document
	nodes     map[string]bool
	known     map[model.MemberRef]bool
	knownSubs map[string]bool
}

func newRefChecker(doc *settings.Document, nodes []ports.NodeDefinition, old *model.Group) *refChecker {
	v := &refChecker{
		doc:       doc,
		nodes:     make(map[string]bool, len(nodes)),
		known:     map[model.MemberRef]bool{},
		knownSubs: map[string]bool{},
	}
	for _, n := range nodes {
		v.nodes[n.Node.ID] = true
	}
	if old != nil {
		sources := []model.GroupMembers{old.Members}
		for _, lane := range old.Lanes {
			sources = append(sources, lane.Members)
		}
		for _, m := range sources {
			for _, r := range m.Refs {
				v.known[r] = true
			}
			for _, id := range m.SubscriptionIDs {
				v.knownSubs[id] = true
			}
		}
	}
	return v
}

func (v *refChecker) members(m model.GroupMembers, where string) (model.GroupMembers, error) {
	if m.Mode != model.MembersStatic && m.Mode != model.MembersDynamic {
		return m, model.NewError(model.CodeBadRequest, where+"成员取法不合法（应为 static 或 dynamic）")
	}
	out := m
	out.Refs = nil
	seen := map[model.MemberRef]bool{}
	for _, ref := range m.Refs {
		if err := v.ref(ref, where); err != nil {
			return m, err
		}
		if !seen[ref] {
			seen[ref] = true
			out.Refs = append(out.Refs, ref)
		}
	}
	out.SubscriptionIDs = nil
	for _, id := range m.SubscriptionIDs {
		if slices.Contains(out.SubscriptionIDs, id) {
			continue
		}
		if !v.knownSubs[id] && !slices.ContainsFunc(v.doc.Subscriptions, func(s model.Subscription) bool { return s.ID == id }) {
			return m, model.Errorf(model.CodeBadRequest, "%s来源订阅不存在：%s", where, id)
		}
		out.SubscriptionIDs = append(out.SubscriptionIDs, id)
	}
	if err := checkPattern(m.Include, where+"包含规则"); err != nil {
		return m, err
	}
	if err := checkPattern(m.Exclude, where+"排除规则"); err != nil {
		return m, err
	}
	if m.MaxRate != nil {
		if err := noderate.CheckRateCap(*m.MaxRate, where); err != nil {
			return m, err
		}
	}
	return out, nil
}

func (v *refChecker) ref(ref model.MemberRef, where string) error {
	switch ref.Kind {
	case model.RefDirect, model.RefReject:
		if ref.ID != "" {
			return model.NewError(model.CodeBadRequest, where+"直连 / 拒绝成员不带 id")
		}
		return nil
	case model.RefNode, model.RefGroup, model.RefChain:
		if ref.ID == "" {
			return model.NewError(model.CodeBadRequest, where+"成员缺少 id")
		}
		if v.known[ref] || v.exists(ref) {
			return nil
		}
		return model.Errorf(model.CodeBadRequest, "%s引用的%s不存在：%s", where, kindName(ref.Kind), ref.ID)
	default:
		return model.NewError(model.CodeBadRequest, where+"成员种类不合法")
	}
}

func (v *refChecker) exists(ref model.MemberRef) bool {
	switch ref.Kind {
	case model.RefNode:
		return v.nodes[ref.ID]
	case model.RefGroup:
		return groupIndex(v.doc, ref.ID) >= 0
	case model.RefChain:
		return slices.ContainsFunc(v.doc.Chains, func(c model.Chain) bool { return c.ID == ref.ID })
	}
	return false
}

func kindName(k model.RefKind) string {
	switch k {
	case model.RefNode:
		return "节点"
	case model.RefGroup:
		return "节点组"
	case model.RefChain:
		return "链式代理"
	default:
		return "对象"
	}
}

func checkPattern(p, what string) error {
	if p == "" {
		return nil
	}
	if len(p) > maxPatternLen {
		return model.Errorf(model.CodeBadRequest, "%s过长", what)
	}
	if _, err := regexp.Compile(p); err != nil {
		return model.Errorf(model.CodeBadRequest, "%s不是有效的正则表达式", what)
	}
	return nil
}

func checkProbe(p *model.ProbeParams) error {
	p.URL = strings.TrimSpace(p.URL)
	if p.URL != "" {
		u, err := url.Parse(p.URL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || len(p.URL) > maxURLLen {
			return model.NewError(model.CodeBadRequest, "测速地址须为 http:// 或 https:// 开头的完整地址")
		}
	}
	accept, ok := normalizeAcceptStatus(p.AcceptStatus)
	if !ok {
		return model.NewError(model.CodeBadRequest, "可接受状态码写法不对，应如 204、200-299 或 200-299/302")
	}
	p.AcceptStatus = accept
	switch {
	case p.TimeoutMs != 0 && (p.TimeoutMs < minProbeTimeoutMs || p.TimeoutMs > maxProbeTimeoutMs):
		return model.Errorf(model.CodeBadRequest, "测速超时须在 %d–%d 毫秒之间（0 表示沿用全局设置）", minProbeTimeoutMs, maxProbeTimeoutMs)
	case p.IntervalSec != 0 && (p.IntervalSec < minIntervalSec || p.IntervalSec > maxIntervalSec):
		return model.Errorf(model.CodeBadRequest, "检查间隔须在 %d–%d 秒之间（0 表示默认）", minIntervalSec, maxIntervalSec)
	case p.ToleranceMs < 0 || p.ToleranceMs > maxToleranceMs:
		return model.Errorf(model.CodeBadRequest, "切换容差须在 0–%d 毫秒之间（0 表示默认）", maxToleranceMs)
	}
	return nil
}

// normalizeAcceptStatus 规整可接受状态码:以 / 分隔的状态码或闭区间,如 "204"、"200-299"、"200-299/302";
// 状态码为 100–599 的三位数。空串表示不限。
func normalizeAcceptStatus(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", true
	}
	parts := strings.Split(s, "/")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		lo, hi, isRange := strings.Cut(part, "-")
		a, ok := statusCode(lo)
		if !ok {
			return "", false
		}
		if !isRange {
			out = append(out, strconv.Itoa(a))
			continue
		}
		b, ok := statusCode(hi)
		if !ok || b < a {
			return "", false
		}
		out = append(out, strconv.Itoa(a)+"-"+strconv.Itoa(b))
	}
	return strings.Join(out, "/"), true
}

func statusCode(s string) (int, bool) {
	s = strings.TrimSpace(s)
	if len(s) != 3 || strings.ContainsFunc(s, func(r rune) bool { return r < '0' || r > '9' }) {
		return 0, false
	}
	n, _ := strconv.Atoi(s)
	return n, n >= 100 && n <= 599
}

// checkCycle 把 g 放进设置副本后,从 g 出发检查组与链式代理之间的引用是否成环。
func checkCycle(g *model.Group, doc *settings.Document) error {
	cand := *doc
	cand.Groups = slices.Clone(doc.Groups)
	if i := groupIndex(&cand, g.ID); i >= 0 {
		cand.Groups[i] = *g
	} else {
		cand.Groups = append(cand.Groups, *g)
	}
	c := newCatalog(&cand, nil)
	c.allChains = true
	return c.walk([]objKey{{kind: model.RefGroup, id: g.ID}}, nil)
}

func groupIndex(doc *settings.Document, id string) int {
	return slices.IndexFunc(doc.Groups, func(g model.Group) bool { return g.ID == id })
}
