// hot_replace_outbounds 的 detour 部分(补丁 0010 接入):DetourDialer 每次拨号按名字取当前的出站,而不是沿用第一次
// 拨号时取到的对象;运行中替换出站后,链式代理与带 detour 的 DNS 立即用上新的定义。

package dialer

import (
	E "github.com/sagernet/sing/common/exceptions"
	N "github.com/sagernet/sing/common/network"
)

// wayfinderCurrent 当前的 detour 出站(没指定 detour 时为当前的默认出站)。
func (d *DetourDialer) wayfinderCurrent() (N.Dialer, error) {
	if d.detour == "" {
		if current := d.outboundManager.Default(); current != nil {
			return current, nil
		}
		return d.dialer, nil
	}
	current, loaded := d.outboundManager.Outbound(d.detour)
	if !loaded {
		return nil, E.New("outbound detour not found: ", d.detour)
	}
	return current, nil
}
