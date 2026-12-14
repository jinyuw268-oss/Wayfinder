//go:build linux

package backup

import (
	"strconv"

	"golang.org/x/sys/unix"
)

// diskInfo 数据目录所在文件系统的总量与可用量;读不到就跳过。块数以片段大小(f_frsize)为单位,
// 个别文件系统不填它时退回 f_bsize。
func diskInfo(out map[string]string, dir string) {
	var st unix.Statfs_t
	if err := unix.Statfs(dir, &st); err != nil {
		return
	}
	unit := uint64(st.Frsize)
	if unit == 0 {
		unit = uint64(st.Bsize)
	}
	out["dataDir.totalBytes"] = strconv.FormatUint(uint64(st.Blocks)*unit, 10)
	out["dataDir.availableBytes"] = strconv.FormatUint(uint64(st.Bavail)*unit, 10)
}
