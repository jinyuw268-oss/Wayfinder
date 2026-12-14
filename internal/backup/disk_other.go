//go:build !linux

package backup

// diskInfo 只在 Linux 上读取文件系统用量;其他平台不收集。
func diskInfo(map[string]string, string) {}
