// hot_replace_outbounds 的出站管理器部分(补丁 0010 接入):运行中替换 / 删除出站时,出站表写时复制(别人正在遍历
// Outbounds() 交出去的切片),同名替换留在原位并撤掉旧对象的依赖登记,旧出站在锁外关闭、关不干净只记警告。

package outbound

import (
	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing/common"
)

// wayfinderReplaced 返回把 previous 原位换成 next 的新出站表(不改动传入的切片)。
func wayfinderReplaced(list []adapter.Outbound, previous, next adapter.Outbound) []adapter.Outbound {
	replaced := make([]adapter.Outbound, len(list))
	for index, item := range list {
		if item == previous {
			item = next
		}
		replaced[index] = item
	}
	return replaced
}

// wayfinderAppended 返回末尾加上 item 的新出站表;容量与长度相同,调用方之后的 append 不会写进共享的底层数组。
func wayfinderAppended(list []adapter.Outbound, item adapter.Outbound) []adapter.Outbound {
	appended := make([]adapter.Outbound, len(list), len(list)+1)
	copy(appended, list)
	return append(appended, item)
}

// wayfinderDropDependencies 撤掉 tag 对 dependencies 的依赖登记(调用方持有写锁)。
func (m *Manager) wayfinderDropDependencies(tag string, dependencies []string) {
	for _, dependency := range dependencies {
		remaining := common.Filter(m.dependByTag[dependency], func(it string) bool {
			return it != tag
		})
		if len(remaining) == 0 {
			delete(m.dependByTag, dependency)
		} else {
			m.dependByTag[dependency] = remaining
		}
	}
}

// wayfinderCloseReplaced 关闭被换下或删除的出站;关不干净只记警告,新的定义已经生效。
func (m *Manager) wayfinderCloseReplaced(outbound adapter.Outbound) {
	if err := common.Close(outbound); err != nil {
		m.logger.Warn("close replaced outbound/", outbound.Type(), "[", outbound.Tag(), "]: ", err)
	}
}
