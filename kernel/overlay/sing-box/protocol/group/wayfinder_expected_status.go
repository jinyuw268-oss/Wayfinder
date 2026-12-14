// expected_status 的组部分:urltest 组的测速条件带上本组的可接受状态码(选项 expected_status,补丁 0030 换算并保存)。
// 组测速与选路都按这个条件分开记录(见 wayfinder_probe_queue_group.go)。

package group

import "github.com/sagernet/sing-box/common/urltest"

// wayfinderCondition 本组测速用的地址与可接受状态码。
func (g *URLTestGroup) wayfinderCondition() (string, urltest.StatusSet) {
	return g.link, g.expectedStatus
}
