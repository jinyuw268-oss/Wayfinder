//go:build linux

package producttelemetry

import (
	"context"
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

const requestWord = "status-v1\n"

func secureEntry(info os.FileInfo, uid uint32, gid int, mode os.FileMode) bool {
	if info == nil || info.Mode().Perm() != mode {
		return false
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Uid == uid && (gid < 0 || stat.Gid == uint32(gid))
}
func trustedPeer(conn *net.UnixConn, uid uint32) bool {
	control, e := conn.SyscallConn()
	if e != nil {
		return false
	}
	ok := false
	e = control.Control(func(fd uintptr) {
		peer, err := unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
		ok = err == nil && peer != nil && peer.Uid == uid
	})
	return e == nil && ok
}

func Serve(parent context.Context, run string, fetch Read) (func() error, error) {
	return serveTo(parent, run, uint32(os.Geteuid()), -1, fetch)
}

// ServeTo permits one explicit unprivileged UID on a root-owned socket.
// The product's group cannot modify the containing directory or replace it.
func ServeTo(parent context.Context, run string, clientUID, clientGID int, fetch Read) (func() error, error) {
	if os.Geteuid() != 0 || clientUID < 1 || clientGID < 1 || clientUID > 1<<30 || clientGID > 1<<30 {
		return nil, ErrOff
	}
	return serveTo(parent, run, uint32(clientUID), clientGID, fetch)
}

func serveTo(parent context.Context, run string, peer uint32, group int, fetch Read) (func() error, error) {
	if fetch == nil || parent.Err() != nil || !filepath.IsAbs(run) || len(run) > 80 {
		return nil, ErrOff
	}
	canon, e := filepath.EvalSymlinks(run)
	if e != nil {
		return nil, ErrOff
	}
	dir := filepath.Join(canon, RuntimeDirectory)
	dirMode, socketMode := os.FileMode(0700), os.FileMode(0600)
	if group >= 0 {
		dirMode, socketMode = 0710, 0660
	}
	e = os.Mkdir(dir, 0700)
	if e == nil && group >= 0 {
		if os.Chown(dir, os.Geteuid(), group) != nil || os.Chmod(dir, dirMode) != nil {
			return nil, ErrOff
		}
	}
	if e != nil && !os.IsExist(e) {
		return nil, ErrOff
	}
	fi, e := os.Lstat(dir)
	if e != nil || !fi.IsDir() || !secureEntry(fi, uint32(os.Geteuid()), group, dirMode) {
		return nil, ErrOff
	}
	socket := filepath.Join(dir, SocketName)
	if len(socket) > 103 {
		return nil, ErrOff
	}
	// Never remove or replace someone else's existing socket.
	if _, e = os.Lstat(socket); !os.IsNotExist(e) {
		return nil, ErrOff
	}
	l, e := net.ListenUnix("unix", &net.UnixAddr{Name: socket, Net: "unix"})
	if e != nil {
		return nil, ErrOff
	}
	if group >= 0 && os.Chown(socket, os.Geteuid(), group) != nil {
		_ = l.Close()
		return nil, ErrOff
	}
	if e = os.Chmod(socket, socketMode); e != nil {
		_ = l.Close()
		return nil, ErrOff
	}
	ctx, cancel := context.WithCancel(parent)
	stop := context.AfterFunc(ctx, func() { _ = l.Close() })
	closed := make(chan struct{})
	slots := make(chan struct{}, 4)
	var calls sync.WaitGroup
	go func() {
		defer close(closed)
		defer calls.Wait()
		for {
			conn, err := l.AcceptUnix()
			if err != nil {
				return
			}
			if !trustedPeer(conn, peer) {
				_ = conn.Close()
				continue
			}
			select {
			case slots <- struct{}{}:
				calls.Add(1)
				go func(c *net.UnixConn) {
					defer c.Close()
					defer func() { <-slots; calls.Done() }()
					serveSample(ctx, c, fetch)
				}(conn)
			default:
				_ = conn.Close()
			}
		}
	}()
	return func() error { cancel(); _ = l.Close(); stop(); <-closed; return nil }, nil
}

func serveSample(ctx context.Context, c *net.UnixConn, fetch Read) {
	deadline := time.Now().Add(2 * time.Second)
	_ = c.SetDeadline(deadline)
	var command [len(requestWord)]byte
	if _, e := io.ReadFull(c, command[:]); e != nil || string(command[:]) != requestWord {
		return
	}
	// No path, selector or action can come from the peer. An overlong
	// message is rejected; the caller half-closes the writing direction.
	var extra [1]byte
	if count, e := c.Read(extra[:]); count != 0 || e != io.EOF {
		return
	}
	scope, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	s, e := fetch(scope)
	if e != nil || scope.Err() != nil || !s.Bound(time.Now()) {
		return
	}
	b, e := json.Marshal(s)
	if e != nil || len(b) > maxWire {
		return
	}
	_, _ = c.Write(b)
}

func Reader(path string) (Read, error) {
	return ReaderFrom(path, os.Geteuid())
}

// ReaderFrom pins the publisher UID and verifies it both on disk and on
// the Unix peer. No TCP, redirects, or generic peer commands are supported.
func ReaderFrom(path string, expectedUID int) (Read, error) {
	if expectedUID < 0 || expectedUID > 1<<30 || !filepath.IsAbs(path) || filepath.Clean(path) != path || filepath.Base(path) != SocketName ||
		filepath.Base(filepath.Dir(path)) != RuntimeDirectory || len(path) > 103 {
		return nil, ErrOff
	}
	return func(ctx context.Context) (Snapshot, error) {
		if ctx.Err() != nil {
			return Snapshot{}, ErrOff
		}
		canon, e := filepath.EvalSymlinks(filepath.Dir(path))
		if e != nil || filepath.Base(canon) != RuntimeDirectory {
			return Snapshot{}, ErrOff
		}
		group := -1
		directoryMode, socketMode := os.FileMode(0700), os.FileMode(0600)
		if expectedUID != os.Geteuid() {
			group = os.Getegid()
			directoryMode, socketMode = 0710, 0660
		}
		parent, e := os.Lstat(canon)
		if e != nil || !parent.IsDir() || !secureEntry(parent, uint32(expectedUID), group, directoryMode) {
			return Snapshot{}, ErrOff
		}
		socket := filepath.Join(canon, SocketName)
		fi, e := os.Lstat(socket)
		if e != nil || fi.Mode()&os.ModeSocket == 0 || !secureEntry(fi, uint32(expectedUID), group, socketMode) {
			return Snapshot{}, ErrOff
		}
		c, e := (&net.Dialer{Timeout: time.Second}).DialContext(ctx, "unix", socket)
		if e != nil {
			return Snapshot{}, ErrOff
		}
		defer c.Close()
		u, ok := c.(*net.UnixConn)
		if !ok || !trustedPeer(u, uint32(expectedUID)) {
			return Snapshot{}, ErrOff
		}
		_ = u.SetDeadline(time.Now().Add(2 * time.Second))
		closeOnCancel := context.AfterFunc(ctx, func() { _ = u.Close() })
		defer closeOnCancel()
		if _, e = io.WriteString(u, requestWord); e != nil {
			return Snapshot{}, ErrOff
		}
		if e = u.CloseWrite(); e != nil {
			return Snapshot{}, ErrOff
		}
		b, e := io.ReadAll(io.LimitReader(u, maxWire+1))
		if e != nil || len(b) > maxWire || ctx.Err() != nil {
			return Snapshot{}, ErrOff
		}
		var sample Snapshot
		if e = json.Unmarshal(b, &sample, json.RejectUnknownMembers(true)); e != nil || !sample.Bound(time.Now()) {
			return Snapshot{}, ErrOff
		}
		return sample, nil
	}, nil
}
