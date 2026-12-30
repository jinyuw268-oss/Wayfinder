//go:build !linux && !windows

package settings

// 平台相关部分(非 Linux/Windows,只用于开发):没有跨进程文件锁,写入只做进程内串行;不做目录 fsync。

import "context"

// lockFile 只检查 ctx;进程内串行由存储自己的信号量保证。
func lockFile(ctx context.Context, _ string) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return func() {}, nil
}

func syncDir(string) error { return nil }
