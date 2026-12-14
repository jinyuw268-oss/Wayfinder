//go:build linux

package tun

import (
	"github.com/sagernet/nftables"
	"github.com/sagernet/nftables/expr"
	"github.com/sagernet/nftables/userdata"
	E "github.com/sagernet/sing/common/exceptions"
)

// OpenWrt fw4:放行 tun 的规则直接插进 fw4 的 input / forward 链首,不执行 fw4 reload。
// /etc/nftables.d 下的片段照写(以后谁重载 fw4 都会把同样的规则带上);当下的规则由这里插入、收尾时删除。
// 插入前先按注释删掉已有的同名规则(上次没收尾干净的、别人重载时由片段带上的),所以每条链里始终只有一组。
// 这些改动单独建连接、单独提交,和 auto_redirect 自己那张表的批次互不牵连。

// wayfinderFW4FragmentDir 是 fw4 读取附加规则片段的目录。测试可替换。
var wayfinderFW4FragmentDir = "/etc/nftables.d"

// wayfinderFW4BeforeCommit 在列出规则之后、提交之前调用(测试用来模拟恰好撞上别人的 fw4 reload)。
var wayfinderFW4BeforeCommit func()

// wayfinderFW4Chains 是要放行 tun 的 fw4 链,与片段里写的一致。
var wayfinderFW4Chains = []string{"input", "forward"}

// wayfinderFW4Comment 与片段里规则的注释相同,按它认出由片段带上的规则。
func (r *autoRedirect) wayfinderFW4Comment() string {
	return "!" + r.tableName + ": Accept traffic from tun"
}

// wayfinderSyncFW4Rules 让 fw4 的 input / forward 链首各有一组放行 tun 的规则(insert 为 true)或一条都没有(false)。
// 提交被内核整批拒绝(通常是别人的 fw4 reload 恰好换掉了刚列出的规则)时重新列一遍再提交一次。
func (r *autoRedirect) wayfinderSyncFW4Rules(insert bool) error {
	err := r.wayfinderSyncFW4RulesOnce(insert)
	if err != nil {
		err = r.wayfinderSyncFW4RulesOnce(insert)
	}
	if err != nil {
		if insert {
			return E.Cause(err, "insert fw4 rules")
		}
		return E.Cause(err, "remove fw4 rules")
	}
	return nil
}

func (r *autoRedirect) wayfinderSyncFW4RulesOnce(insert bool) error {
	nft, err := nftables.New()
	if err != nil {
		return E.Cause(err, "create nftables connection")
	}
	defer nft.CloseLasting()
	table := &nftables.Table{Name: "fw4", Family: nftables.TableFamilyINet}
	comment := r.wayfinderFW4Comment()
	for _, name := range wayfinderFW4Chains {
		chain := &nftables.Chain{Name: name, Table: table}
		rules, err := nft.GetRules(table, chain)
		if err != nil {
			return E.Cause(err, "list fw4 chain ", name)
		}
		for _, rule := range rules {
			if ruleComment, loaded := userdata.GetString(rule.UserData, userdata.TypeComment); loaded && ruleComment == comment {
				if err = nft.DelRule(rule); err != nil {
					return E.Cause(err, "delete fw4 rule in chain ", name)
				}
			}
		}
		if insert {
			// 每条都插到链首,后插的在前:最终顺序与片段相同(先 iifname,后 oifname)。
			nft.InsertRule(nftablesDockerCompatibilityRule(table, chain, r.tunOptions.Name, expr.MetaKeyOIFNAME, comment))
			nft.InsertRule(nftablesDockerCompatibilityRule(table, chain, r.tunOptions.Name, expr.MetaKeyIIFNAME, comment))
		}
	}
	if wayfinderFW4BeforeCommit != nil {
		wayfinderFW4BeforeCommit()
	}
	return nft.Flush()
}
