//go:build linux

package productmaintenance

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	json "encoding/json/v2"
	"golang.org/x/sys/unix"
)

const (
	maxFrame = 8 << 10
	budget   = 1500 * time.Millisecond
)

type wireRequest struct {
	Version int             `json:"version"`
	Inspect *Request        `json:"inspect,omitempty"`
	Catalog *CatalogRequest `json:"catalog,omitempty"`
}

type wireReply struct {
	Version int      `json:"version"`
	Preview *Preview `json:"preview,omitempty"`
	Choices *Catalog `json:"choices,omitempty"`
}

// ServeTo places the preview in a separate trusted local socket. Merely
// importing the package opens no listener. Neither group peers nor arbitrary
// processes under other UIDs are trusted to use it.
func ServeTo(parent context.Context, explicitlyEnabled bool, run string, clientUID, clientGID uint32, svc *Service) (func() error, error) {
	if !explicitlyEnabled || os.Geteuid() != 0 || clientUID == 0 || clientUID > 1<<30 ||
		clientGID == 0 || clientGID > 1<<30 {
		return nil, ErrOff
	}
	return serve(parent, run, 0, clientUID, int(clientGID), svc)
}

// ReadGrantFile opens an owner-provisioned capability roster without
// following symlinks or blocking on a non-regular file.
func ReadGrantFile(path string, limit int) ([]byte, error) {
	if limit <= 0 || limit > 1<<20 || !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return nil, ErrOff
	}
	fd, e := unix.Open(path, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if e != nil {
		return nil, ErrOff
	}
	f := os.NewFile(uintptr(fd), "private preview grants")
	defer f.Close()
	before, e := f.Stat()
	if e != nil || !before.Mode().IsRegular() || before.Mode().Perm()&0077 != 0 ||
		before.Size() <= 0 || before.Size() > int64(limit) {
		return nil, ErrOff
	}
	d, e := io.ReadAll(io.LimitReader(f, int64(limit)+1))
	after, state := f.Stat()
	entry, pathState := os.Lstat(path)
	if e != nil || state != nil || pathState != nil || int64(len(d)) != before.Size() ||
		after.Size() != before.Size() || after.Mode() != before.Mode() || !after.ModTime().Equal(before.ModTime()) ||
		!os.SameFile(before, entry) || !os.SameFile(before, after) {
		return nil, ErrOff
	}
	return d, nil
}

func ownership(info os.FileInfo, user uint32, group int, perm os.FileMode) bool {
	if info == nil || info.Mode().Perm() != perm {
		return false
	}
	sys, ok := info.Sys().(*syscall.Stat_t)
	return ok && sys.Uid == user && (group < 0 || sys.Gid == uint32(group))
}

func peerIs(conn *net.UnixConn, uid uint32) bool {
	c, err := conn.SyscallConn()
	if err != nil {
		return false
	}
	match := false
	err = c.Control(func(fd uintptr) {
		credential, e := unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
		match = e == nil && credential != nil && credential.Uid == uid
	})
	return err == nil && match
}

func serve(parent context.Context, run string, user, peer uint32, group int, svc *Service) (func() error, error) {
	if svc == nil || parent.Err() != nil || !filepath.IsAbs(run) {
		return nil, ErrOff
	}
	root, err := filepath.EvalSymlinks(run)
	if err != nil {
		return nil, ErrOff
	}
	dir := filepath.Join(root, RuntimeDirectory)
	path := filepath.Join(dir, SocketName)
	if len(path) > 103 {
		return nil, ErrOff
	}
	dirMode, socketMode := os.FileMode(0700), os.FileMode(0600)
	if group >= 0 {
		dirMode, socketMode = 0710, 0660
	}
	if err = os.Mkdir(dir, 0700); err == nil && group >= 0 {
		if os.Chown(dir, int(user), group) != nil || os.Chmod(dir, dirMode) != nil {
			return nil, ErrOff
		}
	} else if err != nil && !errors.Is(err, os.ErrExist) {
		return nil, ErrOff
	}
	if item, e := os.Lstat(dir); e != nil || !item.IsDir() || !ownership(item, user, group, dirMode) {
		return nil, ErrOff
	}
	if _, err = os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		return nil, ErrOff
	}
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return nil, ErrOff
	}
	// net.ListenUnix cleans its own pathname by default; turn that off before
	// any operation that may outlive the inode originally acquired here.
	listener.SetUnlinkOnClose(false)
	owned, err := os.Lstat(path)
	if err != nil {
		_ = listener.Close()
		return nil, ErrOff
	}
	removeOwned := func() error {
		item, e := os.Lstat(path)
		if errors.Is(e, os.ErrNotExist) {
			return nil
		}
		if e != nil || !os.SameFile(item, owned) {
			return ErrOff
		}
		return os.Remove(path)
	}
	if (group >= 0 && os.Chown(path, int(user), group) != nil) || os.Chmod(path, socketMode) != nil {
		_ = listener.Close()
		_ = removeOwned()
		return nil, ErrOff
	}
	if info, e := os.Lstat(path); e != nil || !os.SameFile(info, owned) ||
		info.Mode()&os.ModeSocket == 0 || !ownership(info, user, group, socketMode) {
		_ = listener.Close()
		_ = removeOwned()
		return nil, ErrOff
	}
	ctx, cancel := context.WithCancel(parent)
	var closeOnce sync.Once
	var shutdownErr error
	closeListener := func() {
		closeOnce.Do(func() {
			cancel()
			_ = listener.Close()
			shutdownErr = removeOwned()
		})
	}
	stopParent := context.AfterFunc(parent, closeListener)
	done := make(chan struct{})
	go func() {
		defer close(done)
		accepts := make(chan struct{}, 8)
		for {
			conn, e := listener.AcceptUnix()
			if e != nil {
				return
			}
			if !peerIs(conn, peer) {
				_ = conn.Close()
				continue
			}
			select {
			case accepts <- struct{}{}:
				go func() {
					defer func() { <-accepts }()
					respond(ctx, conn, svc)
				}()
			default:
				_ = conn.Close()
			}
		}
	}()
	return func() error {
		stopParent()
		closeListener()
		<-done
		return shutdownErr
	}, nil
}

func receive[T any](c *net.UnixConn, v *T) error {
	data, e := io.ReadAll(io.LimitReader(c, maxFrame+1))
	if e != nil || len(data) == 0 || len(data) > maxFrame ||
		json.Unmarshal(data, v, json.RejectUnknownMembers(true)) != nil {
		return ErrOff
	}
	return nil
}

func respond(parent context.Context, conn *net.UnixConn, svc *Service) {
	defer conn.Close()
	ctx, cancel := context.WithTimeout(parent, budget)
	defer cancel()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	if err := conn.SetDeadline(time.Now().Add(budget)); err != nil {
		return
	}
	var incoming wireRequest
	if receive(conn, &incoming) != nil || incoming.Version != version ||
		(incoming.Inspect == nil) == (incoming.Catalog == nil) {
		return
	}
	reply := wireReply{Version: version}
	if incoming.Inspect != nil {
		p, err := svc.Preview(ctx, *incoming.Inspect)
		if err != nil || ctx.Err() != nil {
			return
		}
		reply.Preview = &p
	} else {
		options, err := svc.Catalog(ctx, *incoming.Catalog)
		if err != nil || ctx.Err() != nil {
			return
		}
		reply.Choices = &options
	}
	out, err := json.Marshal(reply)
	if err == nil && len(out) <= maxFrame {
		_, _ = conn.Write(out)
	}
}

// Client pins the actual socket owner to the local privileged Wayfinder
// runtime, not to a URL, process string, or configuration sent by the APK.
func Client(enabled bool, path string, gid uint32) (func(context.Context, Request) (Preview, error), error) {
	if !enabled || gid == 0 || gid > 1<<30 {
		return nil, ErrOff
	}
	return client(path, 0, int(gid), 0710, 0660)
}

func client(path string, uid uint32, group int, dm, sm os.FileMode) (func(context.Context, Request) (Preview, error), error) {
	call, e := clientRPC(path, uid, group, dm, sm)
	if e != nil {
		return nil, e
	}
	return func(ctx context.Context, req Request) (Preview, error) {
		if !req.Valid() {
			return Preview{}, ErrOff
		}
		out, err := call(ctx, wireRequest{Version: version, Inspect: &req})
		if err != nil || out.Preview == nil || out.Choices != nil || !out.Preview.ValidFor(req) {
			return Preview{}, ErrOff
		}
		return *out.Preview, nil
	}, nil
}

// CatalogClient uses the same privileged peer as Client, but accepts only the
// separate read-only catalog response and never treats it as a preview.
func CatalogClient(enabled bool, path string, gid uint32) (func(context.Context, CatalogRequest) (Catalog, error), error) {
	if !enabled || gid == 0 || gid > 1<<30 {
		return nil, ErrOff
	}
	return catalogClient(path, 0, int(gid), 0710, 0660)
}

func catalogClient(path string, uid uint32, group int, dm, sm os.FileMode) (func(context.Context, CatalogRequest) (Catalog, error), error) {
	call, e := clientRPC(path, uid, group, dm, sm)
	if e != nil {
		return nil, e
	}
	return func(ctx context.Context, in CatalogRequest) (Catalog, error) {
		if !in.Valid() {
			return Catalog{}, ErrOff
		}
		out, err := call(ctx, wireRequest{Version: version, Catalog: &in})
		if err != nil || out.Choices == nil || out.Preview != nil || !out.Choices.ValidFor(in) {
			return Catalog{}, ErrOff
		}
		return *out.Choices, nil
	}, nil
}

func clientRPC(path string, uid uint32, group int, dm, sm os.FileMode) (func(context.Context, wireRequest) (wireReply, error), error) {
	parent := filepath.Dir(path)
	can, err := filepath.EvalSymlinks(parent)
	if err != nil || !filepath.IsAbs(path) || filepath.Base(parent) != RuntimeDirectory ||
		filepath.Base(path) != SocketName || filepath.Base(can) != RuntimeDirectory {
		return nil, ErrOff
	}
	canon := filepath.Join(can, SocketName)
	if len(canon) > 103 {
		return nil, ErrOff
	}
	return func(ctx context.Context, req wireRequest) (wireReply, error) {
		if ctx.Err() != nil {
			return wireReply{}, ErrOff
		}
		if file, err := os.Lstat(can); err != nil || !file.IsDir() || !ownership(file, uid, group, dm) {
			return wireReply{}, ErrOff
		}
		if file, err := os.Lstat(canon); err != nil || file.Mode()&os.ModeSocket == 0 || !ownership(file, uid, group, sm) {
			return wireReply{}, ErrOff
		}
		call, stop := context.WithTimeout(ctx, budget)
		defer stop()
		c, err := (&net.Dialer{}).DialContext(call, "unix", canon)
		if err != nil {
			return wireReply{}, ErrOff
		}
		defer c.Close()
		u, ok := c.(*net.UnixConn)
		if !ok || !peerIs(u, uid) || u.SetDeadline(time.Now().Add(budget)) != nil {
			return wireReply{}, ErrOff
		}
		closeAt := context.AfterFunc(call, func() { _ = u.Close() })
		defer closeAt()
		data, err := json.Marshal(req)
		if err != nil || len(data) > maxFrame {
			return wireReply{}, ErrOff
		}
		if n, e := u.Write(data); e != nil || n != len(data) || u.CloseWrite() != nil {
			return wireReply{}, ErrOff
		}
		var out wireReply
		if receive(u, &out) != nil || call.Err() != nil || out.Version != version {
			return wireReply{}, ErrOff
		}
		return out, nil
	}, nil
}
