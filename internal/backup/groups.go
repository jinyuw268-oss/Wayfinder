package backup

// 恢复备份时对节点组的校验。规则与节点组接口保存节点组时的校验相同(internal/outbound/validate.go 里的
// checkGroupName、checkText、checkProbe、normalizeAcceptStatus,以及页签与成员的检查);那边没有导出,
// 这里照同样的规则写。只做不依赖其他对象的检查:引用的节点 / 组 / 链与来源订阅是否存在、组与链之间是否成环、
// 组名是否与链式代理或节点重名不在这里查(节点要等订阅拉取后才有),由下发时的配置生成器把关。
// 组参数没有安全的默认值可以替换,所以任何一个组不合法时整个恢复回 400,并指出是第几个组。

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"wayfinder/internal/kconfig"
	"wayfinder/internal/model"
)

const (
	groupTextMax      = 64   // 组名与页签名最多的字符数
	groupPatternMax   = 1024 // 包含 / 排除规则最多的字节数
	groupURLMax       = 2048 // 测速地址最多的字节数
	groupIntervalMin  = 10   // 检查间隔(秒)
	groupIntervalMax  = 86400
	groupToleranceMax = 10000 // 切换容差(毫秒)
	// groupTimeoutMin / groupTimeoutMax 组测速超时(毫秒),与测速服务(internal/probe)的范围相同。
	groupTimeoutMin = 500
	groupTimeoutMax = 30000
)

// checkGroups 校验并规整备份里的节点组(就地修改):组名与页签名去首尾空白,测速地址去首尾空白,
// 可接受状态码写成规范形式。有一个组不合法(含与前面的组同名,大小写不敏感)就回 bad_request。
func checkGroups(groups []model.Group) error {
	for i := range groups {
		g := &groups[i]
		if err := checkGroup(g); err != nil {
			return badRequest("备份内容的 groups 部分不合法：%s：%s", groupLabel(i, g.Name), err.Error())
		}
		for j := range i {
			if strings.EqualFold(groups[j].Name, g.Name) {
				return badRequest("备份内容的 groups 部分不合法：%s与第 %d 个节点组同名", groupLabel(i, g.Name), j+1)
			}
		}
	}
	return nil
}

// groupLabel 错误信息里指出是哪一个组:第几个,名称能直接显示时带上名称。
func groupLabel(i int, name string) string {
	label := fmt.Sprintf("第 %d 个节点组", i+1)
	if name != "" && !strings.ContainsFunc(name, unicode.IsControl) {
		label += "「" + clip(name, groupTextMax) + "」"
	}
	return label
}

func checkGroup(g *model.Group) error {
	g.Name = strings.TrimSpace(g.Name)
	if g.Name == "" {
		return errors.New("名称不能为空")
	}
	if err := checkGroupText(g.Name, "名称"); err != nil {
		return err
	}
	if kconfig.IsReservedName(g.Name) {
		return errors.New("名称是保留名称")
	}
	switch g.Type {
	case model.GroupURLTest, model.GroupSelector:
		if err := checkGroupMembers(g.Members, ""); err != nil {
			return err
		}
	case model.GroupFailover:
		if len(g.Lanes) < 2 {
			return errors.New("故障转移组至少需要两个页签")
		}
		for j := range g.Lanes {
			lane := &g.Lanes[j]
			where := fmt.Sprintf("第 %d 个页签：", j+1)
			lane.Name = strings.TrimSpace(lane.Name)
			if err := checkGroupText(lane.Name, where+"名称"); err != nil {
				return err
			}
			if lane.Mode != model.LaneAuto && lane.Mode != model.LaneManual {
				return errors.New(where + "挑选方式不合法（应为 auto 或 manual）")
			}
			if err := checkGroupMembers(lane.Members, where); err != nil {
				return err
			}
			if lane.Members.Mode == model.MembersStatic && len(lane.Members.Refs) == 0 {
				return errors.New(where + "没有成员来源，请添加成员或改用动态成员")
			}
		}
	default:
		return errors.New("类型不合法（应为 urltest、selector 或 failover）")
	}
	return checkGroupProbe(&g.Probe)
}

// checkGroupText 名称类文本:长度与控制字符。
func checkGroupText(s, what string) error {
	if utf8.RuneCountInString(s) > groupTextMax {
		return fmt.Errorf("%s过长（最多 %d 个字符）", what, groupTextMax)
	}
	if strings.ContainsFunc(s, unicode.IsControl) {
		return errors.New(what + "不能含控制字符")
	}
	return nil
}

// checkGroupMembers 成员取法、成员引用的写法(不查引用的对象是否存在)与包含 / 排除规则。
func checkGroupMembers(m model.GroupMembers, where string) error {
	if m.Mode != model.MembersStatic && m.Mode != model.MembersDynamic {
		return errors.New(where + "成员取法不合法（应为 static 或 dynamic）")
	}
	for _, ref := range m.Refs {
		switch ref.Kind {
		case model.RefDirect, model.RefReject:
			if ref.ID != "" {
				return errors.New(where + "直连 / 拒绝成员不带 id")
			}
		case model.RefNode, model.RefGroup, model.RefChain:
			if ref.ID == "" {
				return errors.New(where + "成员缺少 id")
			}
		default:
			return errors.New(where + "成员种类不合法")
		}
	}
	if err := checkGroupPattern(m.Include, where+"包含规则"); err != nil {
		return err
	}
	if err := checkGroupPattern(m.Exclude, where+"排除规则"); err != nil {
		return err
	}
	if m.MaxRate != nil && (*m.MaxRate <= 0 || *m.MaxRate > 100) {
		return errors.New(where + "倍率上限须大于 0 且不超过 100")
	}
	return nil
}

func checkGroupPattern(p, what string) error {
	if p == "" {
		return nil
	}
	if len(p) > groupPatternMax {
		return errors.New(what + "过长")
	}
	if _, err := regexp.Compile(p); err != nil {
		return errors.New(what + "不是有效的正则表达式")
	}
	return nil
}

// checkGroupProbe 组的测速参数;零值表示沿用全局设置或默认值。
func checkGroupProbe(p *model.ProbeParams) error {
	p.URL = strings.TrimSpace(p.URL)
	if p.URL != "" {
		u, err := url.Parse(p.URL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || len(p.URL) > groupURLMax {
			return errors.New("测速地址须为 http:// 或 https:// 开头的完整地址")
		}
	}
	accept, ok := canonicalAcceptStatus(p.AcceptStatus)
	if !ok {
		return errors.New("可接受状态码写法不对，应如 204、200-299 或 200-299/302")
	}
	p.AcceptStatus = accept
	switch {
	case p.TimeoutMs != 0 && (p.TimeoutMs < groupTimeoutMin || p.TimeoutMs > groupTimeoutMax):
		return fmt.Errorf("测速超时须在 %d–%d 毫秒之间（0 表示沿用全局设置）", groupTimeoutMin, groupTimeoutMax)
	case p.IntervalSec != 0 && (p.IntervalSec < groupIntervalMin || p.IntervalSec > groupIntervalMax):
		return fmt.Errorf("检查间隔须在 %d–%d 秒之间（0 表示默认）", groupIntervalMin, groupIntervalMax)
	case p.ToleranceMs < 0 || p.ToleranceMs > groupToleranceMax:
		return fmt.Errorf("切换容差须在 0–%d 毫秒之间（0 表示默认）", groupToleranceMax)
	}
	return nil
}

// canonicalAcceptStatus 可接受状态码:以 / 分隔的状态码或闭区间(如 "204"、"200-299"、"200-299/302"),
// 状态码为 100–599 的三位数,前小后大;写成去掉空白的规范形式。空串表示不限。
func canonicalAcceptStatus(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", true
	}
	parts := strings.Split(s, "/")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		lo, hi, isRange := strings.Cut(part, "-")
		a, ok := acceptCode(lo)
		if !ok {
			return "", false
		}
		if !isRange {
			out = append(out, strconv.Itoa(a))
			continue
		}
		b, ok := acceptCode(hi)
		if !ok || b < a {
			return "", false
		}
		out = append(out, strconv.Itoa(a)+"-"+strconv.Itoa(b))
	}
	return strings.Join(out, "/"), true
}

func acceptCode(s string) (int, bool) {
	s = strings.TrimSpace(s)
	if len(s) != 3 || strings.ContainsFunc(s, func(r rune) bool { return r < '0' || r > '9' }) {
		return 0, false
	}
	n, _ := strconv.Atoi(s)
	return n, n >= 100 && n <= 599
}
