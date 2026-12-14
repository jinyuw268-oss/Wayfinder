package tun

import (
	"github.com/sagernet/sing-box/common/wfconntrack"
)

// wayfinderReleaseTunConntrack 在装 auto_redirect 规则之前删掉连接跟踪里带 tun 输入标记的记录
// (补丁 0120 接在 PostStart 开头):上一个内核留下的连接不再按旧标记进 tun,而是按新装的规则重新判。
func (t *Inbound) wayfinderReleaseTunConntrack() {
	if t.autoRedirect == nil {
		return
	}
	released, err := wfconntrack.ReleaseMark(t.tunOptions.NetNs, t.tunOptions.AutoRedirectInputMark)
	if err != nil {
		t.logger.Warn("release conntrack entries marked for tun: ", err)
	} else if released > 0 {
		t.logger.Info("released ", released, " conntrack entries marked for tun")
	}
}

// WayfinderConntrackTarget 供内核管理接口关闭连接时使用:本 tun 入站所在的网络命名空间与输入标记。
// ok 为 false 表示没开 auto_redirect,没有要清理的记录。
func (t *Inbound) WayfinderConntrackTarget() (netns string, inputMark uint32, ok bool) {
	return t.tunOptions.NetNs, t.tunOptions.AutoRedirectInputMark, t.autoRedirect != nil
}
