//go:build windows

package settings

// 平台相关部分（Windows）：改名覆盖遇到目标文件正被打开时重试，见 rename.go。

import (
	"errors"
	"os"
	"syscall"
	"time"
)

// winerror.h 里的两个错误码，标准库 syscall 没有定义。
const (
	errorSharingViolation syscall.Errno = 32 // ERROR_SHARING_VIOLATION
	errorLockViolation    syscall.Errno = 33 // ERROR_LOCK_VIOLATION
)

// renameOver 把 oldpath 改名覆盖到 newpath。
func renameOver(oldpath, newpath string) error {
	return retryRename(oldpath, newpath, os.Rename, renameBusy, time.Sleep)
}

// renameBusy 报告改名失败是不是因为文件正被别处打开或锁住（access denied、sharing violation、lock violation）。
func renameBusy(err error) bool {
	return errors.Is(err, syscall.ERROR_ACCESS_DENIED) ||
		errors.Is(err, errorSharingViolation) ||
		errors.Is(err, errorLockViolation)
}
