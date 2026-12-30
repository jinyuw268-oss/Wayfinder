//go:build windows

package trustprep

import (
	"os"
	"strings"

	"golang.org/x/sys/windows"
)

// Refuse trust storage until Windows access control checks are available.
func privateMode(_ os.FileMode, _ bool) bool { return false }
func isSamePath(a, b string) bool            { return strings.EqualFold(a, b) }
func takeLock(f *os.File) error {
	var ov windows.Overlapped
	if err := windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &ov); err != nil {
		return ErrUnsafe
	}
	return nil
}
func replaceDurable(src, dst string) error {
	a, err := windows.UTF16PtrFromString(src)
	if err != nil {
		return err
	}
	b, err := windows.UTF16PtrFromString(dst)
	if err != nil {
		return err
	}
	return windows.MoveFileEx(a, b, windows.MOVEFILE_REPLACE_EXISTING|windows.MOVEFILE_WRITE_THROUGH)
}

// Windows lacks the POSIX directory fsync operation. All starts remain disarmed;
// the replace operation itself requests write-through.
func syncParent(_ string) error { return nil }
