// memory_rss:/memory 每条消息在上游的 inuse 之外带本进程的常驻内存(rss,字节)。
//
// 取值来自 Linux 的 /proc/self/status 里的 VmRSS 行(见 wayfinder_memory_rss_linux.go);别的系统或读不到时为 0,
// 字段按 omitempty 省略,inuse 的语义与上游相同。本文件放各系统共用的换算,便于在任何系统上测。

package clashapi

import (
	"bufio"
	"bytes"
	"math"
	"strconv"
	"strings"
)

// wayfinderVmRSSBytes 从 /proc/<pid>/status 的内容里取出 VmRSS 并换算成字节;没有这一行或写法不对时 ok 为 false。
func wayfinderVmRSSBytes(status []byte) (rss uint64, ok bool) {
	scanner := bufio.NewScanner(bytes.NewReader(status))
	for scanner.Scan() {
		name, value, found := strings.Cut(scanner.Text(), ":")
		if !found || name != "VmRSS" {
			continue
		}
		fields := strings.Fields(value)
		if len(fields) != 2 || !strings.EqualFold(fields[1], "kB") {
			return 0, false
		}
		kibibytes, err := strconv.ParseUint(fields[0], 10, 64)
		if err != nil || kibibytes > math.MaxUint64/1024 {
			return 0, false
		}
		return kibibytes * 1024, true
	}
	return 0, false
}
