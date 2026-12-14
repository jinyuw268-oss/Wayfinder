package option

import "github.com/sagernet/sing/common/json/badoption"

// TunDirectAnswerOptions 是 tun 入站的 direct_answer 选项(本仓库的内核扩展,需要同时配 pass_mark 与 auto_redirect):
// servers 列出直连侧 DNS 服务器的标签,它们的应答里会进内核的地址写进放行集;state_path 是退出时存档、启动时恢复用的
// 文件;key 是钥匙(面板给的分流指纹与最近清空时间),与存档里的不同时不恢复。
type TunDirectAnswerOptions struct {
	Servers   badoption.Listable[string] `json:"servers,omitempty"`
	StatePath string                     `json:"state_path,omitempty"`
	Key       string                     `json:"key,omitempty"`
}
