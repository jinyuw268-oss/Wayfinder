package subscription

import (
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"

	"wayfinder/internal/kconfig"
)

// nodeID 按订阅 id、原始名与同名出现序号算出稳定标识,形如 n-<16 位十六进制>。
// 只依据这三样,改名称前缀、改订阅顺序、改显示名都不影响它。
func nodeID(subID, rawName string, occurrence int) string {
	sum := sha256.Sum256([]byte(subID + "\x00" + rawName + "\x00" + strconv.Itoa(occurrence)))
	return "n-" + hex.EncodeToString(sum[:8])
}

// prefixedName 按订阅的名称前缀开关算出节点的基础显示名(未去重)。
func prefixedName(subName, rawName string, usePrefix bool) string {
	if usePrefix {
		return subName + " | " + rawName
	}
	return rawName
}

// reservedPrefixMark 显示名以内核保留前缀(如 dns-、share-、local-)开头时加在最前面的记号;
// 这类冲突加后缀解决不了,不加记号就永远找不到可用名。
const reservedPrefixMark = "_"

// unnamedNode 原始名为空时的显示名(format 读取时一般已补上名字,这里兜底,免得出现空标签)。
const unnamedNode = "未命名节点"

// uniqueName 在 taken 集合与保留名之外给 base 找一个可用显示名:
// 以保留前缀开头的先在前面加「_」;已被占用或命中保留名时,依次尝试「base 2」「base 3」……直到空出来。
func uniqueName(base string, taken map[string]bool) string {
	if strings.TrimSpace(base) == "" {
		base = unnamedNode
	}
	if kconfig.IsReservedName(base + " 2") { // 加了后缀仍是保留名,说明撞的是前缀
		base = reservedPrefixMark + base
	}
	if !taken[base] && !kconfig.IsReservedName(base) {
		return base
	}
	for i := 2; ; i++ {
		cand := base + " " + strconv.Itoa(i)
		if !taken[cand] && !kconfig.IsReservedName(cand) {
			return cand
		}
	}
}

// seedNames 返回预占用的显示名集合:全部节点组名与链式代理名。
// 组名与链名优先保留,节点撞上它们时改用后缀。
func seedNames(groupNames, chainNames []string) map[string]bool {
	taken := make(map[string]bool, len(groupNames)+len(chainNames))
	for _, n := range groupNames {
		taken[n] = true
	}
	for _, n := range chainNames {
		taken[n] = true
	}
	return taken
}

// assignDisplayNames 按订阅顺序、节点顺序给各 plan 里保留下来的节点分配全局唯一显示名,
// 就地写入 plannedItem.display。taken 会被本函数继续填充。
func assignDisplayNames(plans []*subPlan, taken map[string]bool) {
	for _, p := range plans {
		for i := range p.items {
			it := &p.items[i]
			if it.state != stateKept {
				continue
			}
			name := uniqueName(prefixedName(p.sub.Name, it.rawName, p.sub.NamePrefix), taken)
			it.display = name
			taken[name] = true
		}
	}
}
