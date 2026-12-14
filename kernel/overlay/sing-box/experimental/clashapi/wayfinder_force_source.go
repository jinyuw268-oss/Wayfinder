package clashapi

// force_source: tun 入站支持 force_mac_address 与 force_source_address。
// 来源网卡地址或来源地址命中时,在放行位和目的地排除之前进入内核。
func init() {
	registerWayfinderCapability("force_source")
}
