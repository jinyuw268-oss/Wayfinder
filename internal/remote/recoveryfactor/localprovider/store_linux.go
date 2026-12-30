//go:build linux

package localprovider

import (
	"context"
	json "encoding/json/v2"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/unix"
)

const stateName = "factor-registry.json"
const markerName = ".factor-transaction"
const tempName = ".factor-next"
const lockName = ".factor-writer"
const stateLimit = 64 << 10

type directoryStore struct {
	path string
	dir  *os.File
	lock *os.File
}

// Open must explicitly provision a separate private directory; it never
// initializes missing data in an existing directory. The exclusive writer,
// descriptor-bound writes, atomic rename and sync marker protect the
// monotonic counter across restart. A dirty marker requires local repair.
func Open(ctx context.Context, explicit, initialize bool, path string, profile Profile, approve LocalApproval) (*Provider, error) {
	if !explicit || !profile.valid() || approve == nil || ctx.Err() != nil ||
		!filepath.IsAbs(path) || filepath.Clean(path) != path {
		return nil, ErrDenied
	}
	if initialize {
		if !approve(ctx, LocalAction{Operation: "initialize", RouterID: profile.RouterID}) || ctx.Err() != nil {
			return nil, ErrDenied
		}
		if os.Mkdir(path, 0700) != nil || syncDirectory(filepath.Dir(path)) != nil {
			return nil, ErrUnavailable
		}
	}
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, ErrUnavailable
	}
	dir := os.NewFile(uintptr(fd), "independent recovery factor directory")
	d := &directoryStore{path: path, dir: dir}
	ok := false
	defer func() {
		if !ok {
			_ = d.close()
		}
	}()
	if !d.sameDirectory() {
		return nil, ErrUnavailable
	}
	lfd, err := unix.Openat(fd, lockName, unix.O_RDWR|unix.O_CREAT|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0600)
	if err != nil {
		return nil, ErrUnavailable
	}
	d.lock = os.NewFile(uintptr(lfd), "independent recovery factor writer")
	if !privateFile(lfd) || unix.Flock(lfd, unix.LOCK_EX|unix.LOCK_NB) != nil {
		return nil, ErrUnavailable
	}
	var initial state
	if initialize {
		initial = state{1, profile.scope(), 1, make(map[string]record)}
		if !d.absent(stateName) || d.save(initial) != nil {
			return nil, ErrUnavailable
		}
	} else if initial, err = d.load(); err != nil || !checkState(initial, profile.scope()) {
		return nil, ErrUnavailable
	}
	if ctx.Err() != nil {
		return nil, ErrDenied
	}
	ok = true
	return &Provider{profile: profile, disk: d, data: initial, approve: approve,
		pending: make(map[string]pending), now: time.Now}, nil
}

func syncDirectory(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return ErrUnavailable
	}
	defer f.Close()
	return f.Sync()
}

func (d *directoryStore) sameDirectory() bool {
	var live, original unix.Stat_t
	return unix.Lstat(d.path, &live) == nil && unix.Fstat(int(d.dir.Fd()), &original) == nil &&
		live.Dev == original.Dev && live.Ino == original.Ino && live.Uid == uint32(os.Geteuid()) &&
		live.Mode&unix.S_IFMT == unix.S_IFDIR && live.Mode&07777 == 0700 && live.Nlink > 0
}

func privateFile(fd int) bool {
	var s unix.Stat_t
	return unix.Fstat(fd, &s) == nil && s.Uid == uint32(os.Geteuid()) && s.Nlink == 1 &&
		s.Mode&unix.S_IFMT == unix.S_IFREG && s.Mode&07777 == 0600
}

func (d *directoryStore) absent(name string) bool {
	var stat unix.Stat_t
	return errors.Is(unix.Fstatat(int(d.dir.Fd()), name, &stat, unix.AT_SYMLINK_NOFOLLOW), unix.ENOENT)
}

func (d *directoryStore) healthy() bool {
	if !d.sameDirectory() || d.lock == nil || !privateFile(int(d.lock.Fd())) {
		return false
	}
	var live, opened unix.Stat_t
	return unix.Fstat(int(d.lock.Fd()), &opened) == nil &&
		unix.Fstatat(int(d.dir.Fd()), lockName, &live, unix.AT_SYMLINK_NOFOLLOW) == nil &&
		live.Dev == opened.Dev && live.Ino == opened.Ino
}

func (d *directoryStore) load() (state, error) {
	var out state
	if !d.healthy() || !d.absent(markerName) || !d.absent(tempName) {
		return out, ErrUnavailable
	}
	fd, err := unix.Openat(int(d.dir.Fd()), stateName, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return out, ErrUnavailable
	}
	f := os.NewFile(uintptr(fd), "independent recovery factor state")
	defer f.Close()
	if !privateFile(fd) {
		return out, ErrUnavailable
	}
	data, err := io.ReadAll(io.LimitReader(f, stateLimit+1))
	if err != nil || len(data) > stateLimit || json.Unmarshal(data, &out, json.RejectUnknownMembers(true)) != nil {
		return out, ErrUnavailable
	}
	return out, nil
}

func (d *directoryStore) intact(want state) bool {
	onDisk, err := d.load()
	return err == nil && onDisk.Version == want.Version && onDisk.Scope == want.Scope &&
		onDisk.Revision == want.Revision && onDisk.Records != nil && maps.Equal(onDisk.Records, want.Records)
}

func (d *directoryStore) create(name string, v []byte) error {
	fd, err := unix.Openat(int(d.dir.Fd()), name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if err != nil {
		return ErrUnavailable
	}
	f := os.NewFile(uintptr(fd), "independent recovery factor write")
	n, w := f.Write(v)
	err = errors.Join(w, f.Sync(), f.Close())
	if err != nil || n != len(v) {
		return ErrUnavailable
	}
	return nil
}

func (d *directoryStore) save(data state) error {
	v, err := json.Marshal(data)
	if err != nil || len(v) > stateLimit || !d.healthy() || !d.absent(markerName) || !d.absent(tempName) {
		return ErrUnavailable
	}
	dir := int(d.dir.Fd())
	if d.create(markerName, []byte("independent recovery factor write in progress\n")) != nil || d.dir.Sync() != nil ||
		d.create(tempName, v) != nil || !d.healthy() ||
		unix.Renameat(dir, tempName, dir, stateName) != nil || d.dir.Sync() != nil ||
		unix.Unlinkat(dir, markerName, 0) != nil || d.dir.Sync() != nil {
		return ErrUnavailable
	}
	return nil
}

func (d *directoryStore) close() error {
	if d.lock != nil {
		return errors.Join(d.lock.Close(), d.dir.Close())
	}
	return d.dir.Close()
}
