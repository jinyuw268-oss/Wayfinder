//go:build linux

package runtime

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	json "encoding/json/v2"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
	"wayfinder/internal/remote"
	gate "wayfinder/internal/remote/productdiagnosticgate"
	"wayfinder/internal/remote/trustprep"
)

// Local owner approval is immutable for the entire child lifetime. A file
// replacement revokes the live grant, it never retargets an in-flight probe.
type fixedNativeApproval struct {
	Router      string    `json:"router"`
	Node        string    `json:"node"`
	Target      string    `json:"target"`
	Revision    uint64    `json:"revision"`
	Proxy       string    `json:"proxy"`
	ProxyName   string    `json:"proxyName"`
	Destination string    `json:"destination"`
	ServerName  string    `json:"serverName"`
	Path        string    `json:"path"`
	Until       time.Time `json:"until"`
}
type nativeFixedOwner struct {
	approved       fixedNativeApproval
	approvalPath   string
	approvalDigest [32]byte
	instance, seal string
	life           context.Context
	stop           context.CancelFunc
	conn           net.Conn
	control        sync.Mutex
	dead           atomic.Bool
	done           chan struct{}
}

func launchNativeFixed(parent context.Context, bin, approval, router string) (*nativeFixedOwner, error) {
	raw, e := readRemoteOwnerFile(approval)
	var a fixedNativeApproval
	if e != nil || len(raw) > 4096 || json.Unmarshal(raw, &a, json.RejectUnknownMembers(true)) != nil ||
		a.Router != router || !strictWriteOpaque.MatchString(a.Node) || !strictWriteOpaque.MatchString(a.Target) ||
		a.Revision == 0 || !time.Now().Before(a.Until) || !filepath.IsAbs(bin) || filepath.Clean(bin) != bin {
		return nil, gate.ErrUnavailable
	}
	// Execute the opened binary itself, not a pathname re-resolved after approval.
	dir, e := openStrictWriteOwnerDirectory(filepath.Dir(bin), false)
	if e != nil {
		return nil, gate.ErrUnavailable
	}
	defer unix.Close(dir)
	fd, e := unix.Openat(dir, filepath.Base(bin), unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
	if e != nil {
		return nil, gate.ErrUnavailable
	}
	file := os.NewFile(uintptr(fd), "kernel")
	defer file.Close()
	var st unix.Stat_t
	if unix.Fstat(fd, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Uid != 0 || st.Mode&0022 != 0 || st.Mode&0100 == 0 {
		return nil, gate.ErrUnavailable
	}
	var nonce [32]byte
	if _, e = rand.Read(nonce[:]); e != nil {
		return nil, gate.ErrUnavailable
	}
	childID := hex.EncodeToString(nonce[:])
	seal := sha256.Sum256([]byte(fmt.Sprintf("wf-fixed-https-v1\x00%s\x00%s\x00%s\x00%s\x00%s\x00%d", a.Proxy, a.ProxyName, a.Destination, a.ServerName, a.Path, a.Revision)))
	instance := sha256.Sum256(append([]byte("wf-fixed-instance-v1\x001\x00"+childID+"\x00"), seal[:]...))
	cfg, e := json.Marshal(map[string]any{"log": map[string]bool{"disabled": true}, "outbounds": []any{
		map[string]any{"type": "wayfinder-fixed-https", "tag": "wf-fixed", "proxy": a.Proxy, "proxy_name": a.ProxyName, "destination": a.Destination, "server_name": a.ServerName, "path": a.Path, "revision": a.Revision, "instance": childID},
	}, "route": map[string]string{"final": "wf-fixed"}})
	if e != nil {
		return nil, gate.ErrUnavailable
	}
	pair, e := unix.Socketpair(unix.AF_UNIX, unix.SOCK_SEQPACKET|unix.SOCK_CLOEXEC, 0)
	if e != nil {
		return nil, gate.ErrUnavailable
	}
	local, child := os.NewFile(uintptr(pair[0]), "fixed-owner"), os.NewFile(uintptr(pair[1]), "fixed-child")
	defer child.Close()
	conn, e := net.FileConn(local)
	local.Close()
	if e != nil {
		return nil, gate.ErrUnavailable
	}
	ctx, stop := context.WithDeadline(parent, a.Until)
	o := &nativeFixedOwner{approved: a, approvalPath: approval, approvalDigest: sha256.Sum256(raw), instance: hex.EncodeToString(instance[:]), seal: hex.EncodeToString(seal[:]), life: ctx, stop: stop, conn: conn, done: make(chan struct{})}
	cmd := exec.CommandContext(ctx, "/proc/self/fd/4", "run", "-c", "stdin")
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	cmd.Env = []string{"WAYFINDER_FIXED_OWNER_V1=3"}
	cmd.ExtraFiles = []*os.File{child, file}
	cmd.Stdin = bytes.NewReader(cfg)
	if cmd.Start() != nil {
		conn.Close()
		stop()
		return nil, gate.ErrUnavailable
	}
	child.Close()
	go func() { _ = cmd.Wait(); o.revoke(); close(o.done) }()
	var hello [65]byte
	_ = conn.SetDeadline(time.Now().Add(4 * time.Second))
	n, e := conn.Read(hello[:])
	if e != nil || n != 64 || !bytes.Equal(instance[:], hello[:32]) || !bytes.Equal(seal[:], hello[32:64]) || !o.current(ctx) {
		_ = o.close()
		return nil, gate.ErrUnavailable
	}
	return o, nil
}
func (o *nativeFixedOwner) revoke() {
	if o.dead.CompareAndSwap(false, true) {
		o.stop()
		_ = o.conn.Close()
	}
}
func (o *nativeFixedOwner) close() error { o.revoke(); <-o.done; return nil }
func (o *nativeFixedOwner) current(ctx context.Context) bool {
	if ctx == nil || ctx.Err() != nil || o.dead.Load() || o.life.Err() != nil {
		return false
	}
	raw, e := readRemoteOwnerFile(o.approvalPath)
	if e != nil || sha256.Sum256(raw) != o.approvalDigest || !time.Now().Before(o.approved.Until) {
		o.revoke()
		return false
	}
	return !o.dead.Load() && o.life.Err() == nil && ctx.Err() == nil
}
func (o *nativeFixedOwner) capture(ctx context.Context, s gate.Scope) (gate.ApprovedNode, error) {
	a := o.approved
	if s.Router != a.Router || s.ProfileRevision != a.Revision || s.TargetID != a.Target || s.Generation == 0 || !o.current(ctx) {
		return gate.ApprovedNode{}, gate.ErrUnavailable
	}
	return gate.ApprovedNode{Scope: s, NodeInstanceDigest: o.instance, DestinationSeal: o.seal}, nil
}
func (o *nativeFixedOwner) ProductFixedDiagnostic(ctx context.Context, router string, trust *trustprep.Store) (*remote.ProductFixedDiagnosticProfile, *remote.DiagnosticAttestationOwner, error) {
	if trust == nil || o.approved.Router != router || !o.current(ctx) {
		return nil, nil, gate.ErrUnavailable
	}
	return &remote.ProductFixedDiagnosticProfile{Node: o.approved.Node, Target: o.approved.Target, Revision: o.approved.Revision, Capture: o.capture, Transport: o}, nil, nil
}

func (o *nativeFixedOwner) DoFixedHEAD(parent context.Context, n gate.ApprovedNode, before func() bool) (int, error) {
	if before == nil || !o.control.TryLock() {
		return 0, gate.ErrUnavailable
	}
	defer o.control.Unlock()
	ctx, cancel := context.WithTimeout(parent, 1500*time.Millisecond)
	defer cancel()
	if live, e := o.capture(ctx, n.Scope); e != nil || live != n {
		return 0, gate.ErrUnavailable
	}
	var req [33]byte
	var reply [35]byte
	req[0] = 'M'
	if _, e := rand.Read(req[1:]); e != nil {
		return 0, gate.ErrUnavailable
	}
	end, _ := ctx.Deadline()
	if o.conn.SetDeadline(end) != nil {
		return 0, gate.ErrUnavailable
	}
	// A cancelled or ambiguous handoff permanently retires this child. No
	// subsequent request can accidentally consume its late reply or permission.
	stopped := context.AfterFunc(ctx, o.revoke)
	clean := false
	defer func() {
		if !stopped() || !clean {
			o.revoke()
		}
	}()
	if written, e := o.conn.Write(req[:]); e != nil || written != len(req) {
		return 0, gate.ErrUnavailable
	}
	size, e := o.conn.Read(reply[:])
	// The session check may block. Re-read local approval after it returns
	// and before granting the child its one network operation.
	if e != nil || size != 33 || reply[0] != 'R' || !bytes.Equal(req[1:], reply[1:33]) || !o.current(ctx) || !before() || !o.current(ctx) {
		return 0, gate.ErrUnavailable
	}
	req[0] = 'G'
	if written, e := o.conn.Write(req[:]); e != nil || written != len(req) {
		return 0, gate.ErrUnavailable
	}
	size, e = o.conn.Read(reply[:])
	if e != nil || size != 34 || !bytes.Equal(req[1:], reply[2:34]) || !o.current(ctx) {
		return 0, gate.ErrUnavailable
	}
	clean = true
	status := int(binary.BigEndian.Uint16(reply[:2]))
	if status < 200 || status >= 300 {
		return 0, gate.ErrUnavailable
	}
	return status, nil
}
