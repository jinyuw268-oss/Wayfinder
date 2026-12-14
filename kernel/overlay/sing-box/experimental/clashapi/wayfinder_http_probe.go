// http_probe:测速接口原样采用 http:// 地址(上游会丢掉改用默认 HTTPS),并支持 HEAD→GET 方法回退。
// 具体逻辑在补丁 0040(common/urltest)与 0041(本包的测速接口)里;本文件只登记能力,供 /wayfinder/capabilities 列出。

package clashapi

func init() {
	registerWayfinderCapability("http_probe")
}
