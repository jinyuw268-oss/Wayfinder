//go:build !windows

package settings

// 平台相关部分（非 Windows）：改名覆盖不受目标文件已被打开的影响，不重试。

import "os"

// renameOver 把 oldpath 改名覆盖到 newpath。
func renameOver(oldpath, newpath string) error {
	return os.Rename(oldpath, newpath)
}
