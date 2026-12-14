//go:build !linux

package wfconntrack

// 只有 Linux 的 auto_redirect 会给连接打 tun 标记,别的系统没有要清理的记录。

func ReleaseMark(netns string, mark uint32) (uint, error) {
	return 0, nil
}

func ReleaseFlow(netns string, flow Flow) (uint, error) {
	return 0, nil
}
