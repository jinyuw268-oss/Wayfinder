//go:build linux

package changeplan

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// Lock order is engine, stager, sealed store. No user-provided callback is
// invoked with those locks held. An old filename alone never proves ownership.
func (s *ProductCredentialStager) reclaim(ctx context.Context, now time.Time, keep map[string]bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	box := s.box
	box.mu.Lock()
	defer box.mu.Unlock()
	if ctx.Err() != nil || !box.healthy() {
		return ErrStore
	}
	dfd := int(box.dir.Fd())
	fd, err := unix.Openat(dfd, ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return ErrStore
	}
	dir := os.NewFile(uintptr(fd), "product candidate inventory")
	names, err := dir.Readdirnames(credentialSlots*2 + 2)
	if dir.Close() != nil || err != nil && !errors.Is(err, io.EOF) || len(names) > credentialSlots*2+1 {
		return ErrStore
	}
	for _, name := range names {
		if ctx.Err() != nil {
			return ErrStore
		}
		ref, ok := strings.CutPrefix(name, "secret-")
		if !ok || !refCredential.MatchString(ref) || keep[ref] {
			continue
		}
		if item, exists := s.pending[ref]; exists && now.Before(item.expires) {
			continue
		}
		var before, after unix.Stat_t
		if unix.Fstatat(dfd, name, &before, unix.AT_SYMLINK_NOFOLLOW) != nil || before.Mode&unix.S_IFMT != unix.S_IFREG ||
			before.Mode&07777 != 0600 || before.Nlink != 1 || before.Uid != uint32(os.Geteuid()) {
			continue
		}
		written := time.Unix(int64(before.Mtim.Sec), int64(before.Mtim.Nsec))
		if !validClock(written) || now.Sub(written) < PreviewLifetime+TrialLifetime {
			continue
		}
		// Authentication binds the handle to an endpoint declared by this
		// owner. Foreign, incomplete and withdrawn records remain untouched.
		owned := false
		for endpoint := range s.groups {
			if box.useLocked(ctx, endpoint, ref, func([]byte) error { return nil }) == nil {
				owned = true
				break
			}
		}
		if !owned {
			continue
		}
		if ctx.Err() != nil || !box.healthy() || unix.Fstatat(dfd, name, &after, unix.AT_SYMLINK_NOFOLLOW) != nil ||
			before.Dev != after.Dev || before.Ino != after.Ino || before.Ctim != after.Ctim || before.Nlink != after.Nlink ||
			unix.Unlinkat(dfd, name, 0) != nil || box.dir.Sync() != nil {
			return ErrStore
		}
		delete(s.pending, ref)
	}
	return nil
}
