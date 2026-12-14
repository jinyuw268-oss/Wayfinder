// hot_replace_outbounds 的 endpoint 管理器部分(补丁 0010 接入):endpoint 表写时复制,同名替换留在原位,
// 旧 endpoint 在锁外关闭、关不干净只记警告。

package endpoint

import "github.com/sagernet/sing-box/adapter"

// wayfinderReplaced 返回把 previous 原位换成 next 的新 endpoint 表(不改动传入的切片)。
func wayfinderReplaced(list []adapter.Endpoint, previous, next adapter.Endpoint) []adapter.Endpoint {
	replaced := make([]adapter.Endpoint, len(list))
	for index, item := range list {
		if item == previous {
			item = next
		}
		replaced[index] = item
	}
	return replaced
}

// wayfinderAppended 返回末尾加上 item 的新 endpoint 表(容量与长度相同)。
func wayfinderAppended(list []adapter.Endpoint, item adapter.Endpoint) []adapter.Endpoint {
	appended := make([]adapter.Endpoint, len(list), len(list)+1)
	copy(appended, list)
	return append(appended, item)
}

// wayfinderWithout 返回去掉 item 的新 endpoint 表。
func wayfinderWithout(list []adapter.Endpoint, item adapter.Endpoint) []adapter.Endpoint {
	remaining := make([]adapter.Endpoint, 0, len(list))
	for _, it := range list {
		if it != item {
			remaining = append(remaining, it)
		}
	}
	return remaining
}

// wayfinderCloseReplaced 关闭被换下或删除的 endpoint;关不干净只记警告。
func (m *Manager) wayfinderCloseReplaced(endpoint adapter.Endpoint) {
	if err := endpoint.Close(); err != nil {
		m.logger.Warn("close replaced endpoint/", endpoint.Type(), "[", endpoint.Tag(), "]: ", err)
	}
}
