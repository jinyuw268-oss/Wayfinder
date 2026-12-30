//go:build linux

package settings

import (
	"context"
	"errors"
	"golang.org/x/sys/unix"
	"os"
	"wayfinder/internal/model"
)

var errNoStrictObservation = errors.New("current local strict-device settings unavailable")

// WithStrictCheckDevice pins an existing, current fileStore snapshot for a
// short report-metadata operation only. Never creates a lock file, refreshes
// credentials, repairs a corrupt file, publishes an event, or changes a
// setting. Unknown, busy or externally replaced input is not sampled. The
// caller must not do I/O or reenter settings while invoking use.
func WithStrictCheckDevice(ctx context.Context, store Store, id string, use func(uint64, model.StrictDevice) error) error {
	fs, ok := store.(*fileStore)
	if !ok || fs == nil || ctx == nil || ctx.Err() != nil || use == nil || id == "" || len(id) > 200 {
		return errNoStrictObservation
	}
	select {
	case fs.op <- struct{}{}:
	default:
		return errNoStrictObservation
	}
	defer fs.unlockOp()
	fd, e := unix.Open(fs.lockPath, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if e != nil {
		return errNoStrictObservation
	}
	f := os.NewFile(uintptr(fd), "read-only settings lease")
	defer f.Close()
	fi, e := f.Stat()
	if e != nil || !fi.Mode().IsRegular() || unix.Flock(fd, unix.LOCK_SH|unix.LOCK_NB) != nil {
		return errNoStrictObservation
	}
	defer unix.Flock(fd, unix.LOCK_UN)
	snap := fs.snap.Load()
	if snap == nil || snap.doc == nil || snap.doc.Revision < 1 || snap.stamp == nil || snap.diskErr != nil {
		return errNoStrictObservation
	}
	current := func() bool {
		stamp, e := statFile(fs.path)
		l, le := os.Lstat(fs.lockPath)
		return ctx.Err() == nil && le == nil && l.Mode().IsRegular() && os.SameFile(fi, l) && e == nil && sameDisk(snap.stamp, stamp, e)
	}
	if !current() {
		return errNoStrictObservation
	}
	var found model.StrictDevice
	n := 0
	for _, device := range snap.doc.StrictDevices {
		if device.ID == id {
			found = device
			n++
		}
	}
	if n != 1 {
		return errNoStrictObservation
	}
	e = use(uint64(snap.doc.Revision), found)
	if e != nil {
		return e
	}
	if !current() {
		return errNoStrictObservation
	}
	return nil
}
