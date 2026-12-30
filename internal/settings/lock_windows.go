//go:build windows

package settings

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"golang.org/x/sys/windows"
)

const lockRetryInterval = 10 * time.Millisecond

// lockFile locks the first byte of the separate, possibly empty settings.lock
// file. Every native Windows writer opens its own handle to that same file.
// Never truncate or remove the lock file to signal unlock.
func lockFile(ctx context.Context, path string) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, fmt.Errorf("打开设置锁文件失败：%w", err)
	}

	// os.OpenFile opens a synchronous handle. The range starts at offset 0;
	// Windows permits locking this byte even on a newly created empty file.
	h := windows.Handle(f.Fd())
	for {
		if err := ctx.Err(); err != nil {
			_ = f.Close()
			return nil, err
		}
		var offset windows.Overlapped
		err = windows.LockFileEx(h, windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &offset)
		if err == nil {
			release := func() {
				var offset windows.Overlapped
				_ = windows.UnlockFileEx(h, 0, 1, 0, &offset)
				_ = f.Close()
			}
			if err := ctx.Err(); err != nil {
				release()
				return nil, err
			}
			return release, nil
		}
		if !errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
			_ = f.Close()
			return nil, fmt.Errorf("取得设置文件锁失败：%w", err)
		}
		t := time.NewTimer(lockRetryInterval)
		select {
		case <-ctx.Done():
			t.Stop()
			_ = f.Close()
			return nil, ctx.Err()
		case <-t.C:
		}
	}
}

// Windows has no portable equivalent to Unix fsync on a directory. This
// matches the previous Windows behavior; it is not a crash-durability claim.
func syncDir(string) error { return nil }
