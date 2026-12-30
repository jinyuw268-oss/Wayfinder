//go:build linux

package trustprep

import (
	"os"

	"golang.org/x/sys/unix"
)

func privateMode(m os.FileMode, _ bool) bool { return m.Perm()&0o077 == 0 }
func isSamePath(a, b string) bool            { return a == b }
func takeLock(f *os.File) error {
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		return ErrUnsafe
	}
	return nil
}
func replaceDurable(src, dst string) error { return os.Rename(src, dst) }
func syncParent(dir string) error {
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}
