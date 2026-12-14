//go:build !linux

package clashapi

// wayfinderResidentMemory 在非 Linux 上没有 VmRSS 可读,/memory 不带 rss 字段。
func wayfinderResidentMemory() (uint64, bool) {
	return 0, false
}
