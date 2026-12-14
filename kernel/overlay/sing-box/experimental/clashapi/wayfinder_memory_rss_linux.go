//go:build linux

package clashapi

import "os"

// 只有 Linux 读得到 VmRSS,能力也只在 Linux 上公告;读不到 procfs 时字段省略,面板沿用 inuse。
func init() {
	registerWayfinderCapability("memory_rss")
}

// wayfinderResidentMemory 读本进程当前的常驻内存(字节)。
func wayfinderResidentMemory() (uint64, bool) {
	status, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return 0, false
	}
	return wayfinderVmRSSBytes(status)
}
