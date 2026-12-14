package migrate

import (
	_ "embed"
	"fmt"
	"strings"
)

// rulesets.txt 面板默认规则集来源里有的规则集名:主来源 SagerNet/sing-geoip 与 SagerNet/sing-geosite 的 rule-set 分支,
// 加上第二来源 MetaCubeX/meta-rules-dat 的 sing 分支(即 internal/routing 的 defaultSources 与 secondSources),
// 不收 privateRuleSet;由 gen_rulesets.py 按这些仓库的文件列表生成,以 # 开头的行是说明。
//
//go:embed rulesets.txt
var ruleSetList string

// sourceRuleSets 面板默认来源里有的规则集名。
var sourceRuleSets = func() map[string]bool {
	m := map[string]bool{}
	for _, line := range strings.Split(ruleSetList, "\n") {
		if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "#") {
			m[line] = true
		}
	}
	return m
}()

// privateRuleSet 私有地址规则集。面板内置了同样的判断:私有与保留地址在分流条目之前就直连(见 internal/routing 的
// 路由规则顺序),所以名单不收它,迁移时按条目出口换成内置规则或列为需要手动处理。
const privateRuleSet = "geoip-private"

// ruleSetCheck 一个分流条目引用的规则集按面板默认来源核对的结果。
type ruleSetCheck struct {
	// kept 来源里有、照常迁移的规则集(保持原顺序)。
	kept []string
	// missing 来源里没有、从条目里去掉的规则集。
	missing []string
	// privateBuiltin geoip-private 由面板内置的私有地址直连代替(条目出口是直连时)。
	privateBuiltin bool
	// privateManual geoip-private 去掉了,而条目出口不是直连:内置的私有地址直连排在条目之前,需要手动处理。
	privateManual bool
}

// checkRuleSets 按面板默认来源核对规则集。direct 为条目出口确定是直连。
func checkRuleSets(sets []string, direct bool) ruleSetCheck {
	var c ruleSetCheck
	for _, s := range sets {
		switch {
		case sourceRuleSets[s]:
			c.kept = append(c.kept, s)
		case s == privateRuleSet && direct:
			c.privateBuiltin = true
		case s == privateRuleSet:
			c.privateManual = true
		default:
			c.missing = append(c.missing, s)
		}
	}
	return c
}

// note 给迁移了的条目补的说明(等价换写)。
func (c ruleSetCheck) note() string {
	if c.privateBuiltin {
		return "规则集 " + privateRuleSet + " 改由面板内置的私有地址直连代替（私有与保留地址在分流条目之前就直连）"
	}
	return ""
}

// manualReason 需要手动处理的原因;没有要手动处理的规则集时为空。kept 为条目仍然迁移(只去掉了这些规则集)。
func (c ruleSetCheck) manualReason(kept bool) string {
	var parts []string
	if len(c.missing) > 0 {
		parts = append(parts, fmt.Sprintf("规则集 %s 不在面板的规则集来源里", listNames(c.missing, 6)))
	}
	if c.privateManual {
		parts = append(parts, "规则集 "+privateRuleSet+" 由面板内置的私有地址直连处理，内置规则排在分流条目之前，"+
			"私有地址要走这个条目的出口时请在条目里写出对应的 IP 段")
	}
	if len(parts) == 0 {
		return ""
	}
	if kept {
		parts = append(parts, "已从条目里去掉，条目的其余条件照常迁移")
	} else {
		parts = append(parts, "条目没有别的匹配条件，没有迁移")
	}
	parts = append(parts, "请在「设置 → 目标分流」里改用来源里有的规则集，或改写成域名、IP 段条件")
	return joinNotes(parts...)
}

// customSourceNote 目标设置用的是自定义规则集来源时补在规则集条目上的说明。
const customSourceNote = "目标设置用的是自定义的规则集来源，迁移仍按面板默认来源核对；这些规则集在自定义来源里有的话，可以手动加回"
