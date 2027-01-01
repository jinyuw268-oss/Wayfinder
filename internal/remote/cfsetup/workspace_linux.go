//go:build linux && !android

package cfsetup

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"golang.org/x/sys/unix"
)

// A tmpfs workspace is never reused, even after a crash. The kernel holds
// the exclusive directory lock until both the parent and its CLI child exit.
// A marker binds this version, helper IDs, random name and exact inode.
const (
	taskPrefix = ".wayfinder-cf-v1-"
	taskMarker = ".wayfinder-private"
)

var taskName = regexp.MustCompile(`^\.wayfinder-cf-v1-[0-9a-f]{32}$`)
var partialArchive = regexp.MustCompile(`^\.archive-[0-9]{1,10}$`)

type workspace struct {
	parent, lock *os.File
	name         string
	dir          unix.Stat_t
	uid, gid     uint32
}

func tmpParent(path string, uid, gid uint32) (*os.File, error) {
	if os.Geteuid() != 0 || uid == 0 || gid == 0 || uid >= 65534 || gid >= 65534 || !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return nil, errUnavailable
	}
	fd, e := unix.Open(path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if e != nil {
		return nil, errUnavailable
	}
	var st unix.Stat_t
	var fs unix.Statfs_t
	if unix.Fstat(fd, &st) != nil || st.Uid != 0 || st.Mode&0022 != 0 && st.Mode&unix.S_ISVTX == 0 ||
		unix.Fstatfs(fd, &fs) != nil || fs.Type != unix.TMPFS_MAGIC {
		_ = unix.Close(fd)
		return nil, errUnavailable
	}
	return os.NewFile(uintptr(fd), path), nil
}

func subdir(parent int, name string) (*os.File, error) {
	fd, e := unix.Openat2(parent, name, &unix.OpenHow{
		Flags:   unix.O_RDONLY | unix.O_CLOEXEC | unix.O_DIRECTORY | unix.O_NOFOLLOW,
		Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_NO_XDEV,
	})
	if e != nil {
		return nil, errUnavailable
	}
	return os.NewFile(uintptr(fd), name), nil
}

func lockWorkspace(p *os.File, name string, uid, gid uint32) *workspace {
	if !taskName.MatchString(name) {
		return nil
	}
	f, e := subdir(int(p.Fd()), name)
	if e != nil {
		return nil
	}
	w := &workspace{parent: p, lock: f, name: name, uid: uid, gid: gid}
	fd := int(f.Fd())
	if unix.Fstat(fd, &w.dir) != nil || w.dir.Uid != 0 || (w.dir.Mode&07777 != 0700 && w.dir.Mode&07777 != 0711) ||
		unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB) != nil {
		_ = f.Close()
		return nil
	}
	return w
}

func (w *workspace) tag() string {
	return fmt.Sprintf("wayfinder/cfsetup/v1 %s %d:%d %d:%d\n", w.name, w.uid, w.gid, w.dir.Dev, w.dir.Ino)
}

func (w *workspace) marked() bool {
	fd, e := unix.Openat(int(w.lock.Fd()), taskMarker, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if e != nil {
		return false
	}
	f := os.NewFile(uintptr(fd), taskMarker)
	defer f.Close()
	var st unix.Stat_t
	if unix.Fstat(fd, &st) != nil || st.Uid != 0 || st.Mode != unix.S_IFREG|0600 || st.Nlink != 1 || st.Dev != w.dir.Dev {
		return false
	}
	data, e := io.ReadAll(io.LimitReader(f, 256))
	return e == nil && string(data) == w.tag()
}

func beginWorkspace(path string, uid, gid uint32) (*workspace, error) {
	p, e := tmpParent(path, uid, gid)
	if e != nil {
		return nil, errUnavailable
	}
	var nonce [16]byte
	rand.Read(nonce[:])
	name := taskPrefix + hex.EncodeToString(nonce[:])
	base := int(p.Fd())
	if unix.Mkdirat(base, name, 0700) != nil {
		_ = p.Close()
		return nil, errUnavailable
	}
	w := lockWorkspace(p, name, uid, gid)
	if w != nil {
		fd, e := unix.Openat(int(w.lock.Fd()), taskMarker, unix.O_WRONLY|unix.O_CLOEXEC|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW, 0600)
		if e == nil {
			f := os.NewFile(uintptr(fd), taskMarker)
			_, e = f.WriteString(w.tag())
			if f.Close() == nil && e == nil && w.marked() {
				return w, nil
			}
			_ = unix.Unlinkat(int(w.lock.Fd()), taskMarker, 0)
		}
		_ = w.lock.Close()
	}
	_ = unix.Unlinkat(base, name, unix.AT_REMOVEDIR)
	_ = p.Close()
	return nil, errUnavailable
}

func (w *workspace) close() bool {
	defer w.parent.Close()
	defer w.lock.Close()
	return w.remove()
}

// The only unprivileged writable subtree is the isolated CLI home.
func (w *workspace) member(path string, st unix.Stat_t) bool {
	dir := st.Mode&unix.S_IFMT == unix.S_IFDIR
	if st.Dev != w.dir.Dev || st.Mode&07022 != 0 || !dir && (st.Mode&unix.S_IFMT != unix.S_IFREG || st.Nlink != 1) {
		return false
	}
	if strings.HasPrefix(path, "home/") || path == "home" && st.Uid == w.uid {
		return st.Uid == w.uid && st.Gid == w.gid && (path != "home" || dir && st.Mode&0777 == 0700)
	}
	if st.Uid != 0 {
		return false
	}
	if dir {
		// A crash can also interrupt the mkdir/chown pair.
		return path == "home" || path == "package" || path == "package/bin" || path == "package/dist"
	}
	if path == "package/package.json" || path == "package/bin/cf" || chunkName.MatchString(path) || partialArchive.MatchString(path) {
		return true
	}
	for _, pkg := range packages {
		for _, target := range pkg.files {
			if path == target {
				return true
			}
		}
	}
	return false
}

// Validate everything before the first unlink. Walk again using opened
// directory descriptors, never following links or crossing mount points.
func (w *workspace) walk(dir int, prefix string, remove bool, left *int) bool {
	if strings.Count(prefix, "/") > 12 {
		return false
	}
	d, e := subdir(dir, ".")
	if e != nil {
		return false
	}
	defer d.Close()
	names, e := d.Readdirnames(*left + 1)
	if e != nil && e != io.EOF || len(names) > *left {
		return false
	}
	*left -= len(names)
	for _, name := range names {
		if prefix == "" && name == taskMarker {
			continue
		}
		var st unix.Stat_t
		if unix.Fstatat(dir, name, &st, unix.AT_SYMLINK_NOFOLLOW) != nil || !w.member(prefix+name, st) {
			return false
		}
		flags := 0
		if st.Mode&unix.S_IFMT == unix.S_IFDIR {
			child, e := subdir(dir, name)
			if e != nil {
				return false
			}
			ok := w.walk(int(child.Fd()), prefix+name+"/", remove, left)
			_ = child.Close()
			if !ok {
				return false
			}
			flags = unix.AT_REMOVEDIR
		}
		if remove && unix.Unlinkat(dir, name, flags) != nil {
			return false
		}
	}
	return true
}

func (w *workspace) remove() bool {
	base, fd := int(w.parent.Fd()), int(w.lock.Fd())
	matches := func() bool {
		var st unix.Stat_t
		return unix.Fstatat(base, w.name, &st, unix.AT_SYMLINK_NOFOLLOW) == nil && st.Dev == w.dir.Dev && st.Ino == w.dir.Ino && st.Uid == 0 && st.Mode&0022 == 0 && w.marked()
	}
	for _, remove := range []bool{false, true} {
		remaining := 2048
		if !matches() || !w.walk(fd, "", remove, &remaining) {
			return false
		}
	}
	return matches() && unix.Unlinkat(fd, taskMarker, 0) == nil && unix.Unlinkat(base, w.name, unix.AT_REMOVEDIR) == nil
}

// CleanupInterrupted is called after validating the dedicated service account.
// Ignore unrelated names, invalid markers and locked sessions. Never execute
// anything from a stale workspace or use an interrupted grant for logout.
func CleanupInterrupted(uid, gid uint32) error {
	return reapWorkspaces("/tmp", uid, gid)
}

func reapWorkspaces(path string, uid, gid uint32) error {
	p, e := tmpParent(path, uid, gid)
	if e != nil {
		return errUnavailable
	}
	defer p.Close()
	var issue error
	for {
		names, e := p.Readdirnames(64)
		for _, name := range names {
			w := lockWorkspace(p, name, uid, gid)
			if w == nil {
				continue
			}
			if w.marked() && !w.remove() {
				issue = errUnavailable
			}
			_ = w.lock.Close()
		}
		if e == io.EOF {
			return issue
		}
		if e != nil {
			return errUnavailable
		}
	}
}
