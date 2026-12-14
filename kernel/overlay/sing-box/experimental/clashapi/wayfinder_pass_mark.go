package clashapi

// pass_mark:tun 入站支持 "pass_mark" 选项,auto_redirect 规则见放行位即放行、只按位或放行位
// (补丁 patches/sing-box/0100-pass-mark-option.patch 与 patches/sing-tun/0100-pass-mark-rules.patch)。
func init() {
	registerWayfinderCapability("pass_mark")
}
