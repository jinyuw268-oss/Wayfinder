package clashapi

// direct_answer:tun 入站支持 "direct_answer" 选项,直连侧 DNS 应答里会进内核的地址在回复前写进放行集
// (补丁 patches/sing-box/0110-direct-answer-hooks.patch、0111-direct-answer-option.patch)。
func init() {
	registerWayfinderCapability("direct_answer")
}
