//go:build linux

package strictfield

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// Peer is a private, role-specific SOCK_SEQPACKET observer. A forwarded
// browser request cannot choose a path, credential, operation or recipient.
type Peer struct {
	file     string
	role     string
	identity os.FileInfo
	mu       sync.Mutex
	pid      int32
}

var errObserver = errors.New("independent protected observer unavailable")

func privateFile(info os.FileInfo, mode os.FileMode) bool {
	if info == nil || info.Mode().Type() != mode || info.Mode().Perm()&0077 != 0 {
		return false
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && st.Uid == 0
}

// OpenPeers requires provisioned independent processes. Pin every role to
// its original socket inode and SO_PEERCRED identity for this server lifetime.
func OpenPeers(ctx context.Context, dir string, roles ...string) (map[string]*Peer, error) {
	info, e := os.Lstat(dir)
	if e != nil || !filepath.IsAbs(dir) || filepath.Clean(dir) != dir || !privateFile(info, os.ModeDir) {
		return nil, errObserver
	}
	real, e := filepath.EvalSymlinks(dir)
	if e != nil || real != dir {
		return nil, errObserver
	}
	peers := make(map[string]*Peer)
	used := make(map[int32]bool)
	for _, role := range roles {
		switch role {
		case "gateway", "endpoint", "intake", "pair-review", "pair-witness", "drills":
		default:
			return nil, errObserver
		}
		path := filepath.Join(dir, role+".sock")
		info, e = os.Lstat(path)
		if e != nil || !privateFile(info, os.ModeSocket) {
			return nil, errObserver
		}
		p := &Peer{file: path, role: role, identity: info}
		var ack struct{ Role string }
		if p.Call(ctx, "identify", struct{}{}, &ack) != nil || ack.Role != role || used[p.pid] {
			return nil, errObserver
		}
		used[p.pid] = true
		peers[role] = p
	}
	return peers, nil
}

// Each reply must answer this request once. Failures do not fall back to
// transport over IP or to a user-controlled local evidence file.
func (p *Peer) Call(ctx context.Context, op string, input, result any) error {
	if p == nil || ctx == nil || ctx.Err() != nil || op == "" || result == nil {
		return errObserver
	}
	wait := 1500 * time.Millisecond
	if op == "witness" {
		wait = 3500 * time.Millisecond
	}
	if op == "review" || op == "return" {
		wait = 60 * time.Second
	}
	call, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	before, e := os.Lstat(p.file)
	if e != nil || !privateFile(before, os.ModeSocket) || !os.SameFile(before, p.identity) {
		return errObserver
	}
	conn, e := (&net.Dialer{}).DialContext(call, "unixpacket", p.file)
	if e != nil {
		return errObserver
	}
	defer conn.Close()
	stop := context.AfterFunc(call, func() { _ = conn.Close() })
	defer stop()
	deadline, _ := call.Deadline()
	if conn.SetDeadline(deadline) != nil {
		return errObserver
	}
	raw, e := conn.(*net.UnixConn).SyscallConn()
	if e != nil {
		return errObserver
	}
	var peer *unix.Ucred
	if raw.Control(func(fd uintptr) { peer, _ = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED) }) != nil || peer == nil || peer.Uid != 0 || peer.Pid <= 1 || int(peer.Pid) == os.Getpid() {
		return errObserver
	}
	p.mu.Lock()
	if p.pid == 0 {
		p.pid = peer.Pid
	}
	ok := p.pid == peer.Pid
	p.mu.Unlock()
	if !ok {
		return errObserver
	}
	var nonce [16]byte
	rand.Read(nonce[:])
	payload, e := json.Marshal(struct {
		Version         int
		Role, Operation string
		Nonce           [16]byte
		Body            any
	}{1, p.role, op, nonce, input})
	if e != nil || len(payload) > 32768 {
		return errObserver
	}
	defer clear(payload)
	if n, e := conn.Write(payload); e != nil || n != len(payload) {
		return errObserver
	}
	buf := make([]byte, 32769)
	defer clear(buf)
	n, e := conn.Read(buf)
	if e != nil || n <= 0 || n > 32768 || call.Err() != nil {
		return errObserver
	}
	var reply struct {
		Version         int
		Role, Operation string
		Nonce           [16]byte
		Body            json.RawMessage
	}
	if !onlyJSON(buf[:n], &reply) || reply.Version != 1 || reply.Role != p.role || reply.Operation != op || reply.Nonce != nonce || !onlyJSON(reply.Body, result) {
		return errObserver
	}
	after, e := os.Lstat(p.file)
	if e != nil || !os.SameFile(before, after) || !privateFile(after, os.ModeSocket) || call.Err() != nil {
		return errObserver
	}
	return nil
}
func onlyJSON(buf []byte, out any) bool {
	if len(buf) == 0 || bytes.Equal(bytes.TrimSpace(buf), []byte("null")) {
		return false
	}
	d := json.NewDecoder(bytes.NewReader(buf))
	d.DisallowUnknownFields()
	return d.Decode(out) == nil && d.Decode(new(json.RawMessage)) == io.EOF
}
