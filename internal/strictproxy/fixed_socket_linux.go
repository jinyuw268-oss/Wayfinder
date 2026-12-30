//go:build linux

package strictproxy

import (
	"context"
	"fmt"
	"golang.org/x/sys/unix"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
	"wayfinder/internal/strictprobe"
)

// Procfs must show that the actually started child owns the UDP listener
// and requested forward, not merely that some process shares its namespace.
// More than one matching listener (reuseport ambiguity) is ineligible.
func socketInode(data []byte, f fixedPurpose) (string, bool) {
	want := fmt.Sprintf("0100007F:%04X", f.port)
	state := "0A"
	if f.network == "udp" {
		state = "07"
	}
	match := ""
	for _, l := range strings.Split(string(data), "\n") {
		v := strings.Fields(l)
		if len(v) < 10 || v[1] != want {
			continue
		}
		// A connected TCP child and its TIME_WAIT entry share the listener's
		// local address. Only LISTEN rows can compete for a new connection.
		if f.network == "tcp" && v[3] != state {
			continue
		}
		if match != "" || v[3] != state || v[2] != "00000000:0000" {
			return "", false
		}
		n, e := strconv.ParseUint(v[9], 10, 64)
		if e != nil || n == 0 {
			return "", false
		}
		match = "socket:[" + v[9] + "]"
	}
	return match, match != ""
}

// A process or listener replaced at the same address is not the listener
// acquired for this round. Keep the kernel identities, not just a readiness bit.
type fixedSocketIdentity struct {
	process, exe, ns os.FileInfo
	udp, purpose     string
}

func (s fixedSocketIdentity) sameUDP(other fixedSocketIdentity) bool {
	return s.udp != "" && s.udp == other.udp &&
		s.process != nil && s.exe != nil && s.ns != nil &&
		other.process != nil && other.exe != nil && other.ns != nil &&
		os.SameFile(s.process, other.process) && os.SameFile(s.exe, other.exe) &&
		os.SameFile(s.ns, other.ns)
}

func (x *linuxInstance) fixedSocketIdentity(f fixedPurpose) (fixedSocketIdentity, bool) {
	var empty fixedSocketIdentity
	if x == nil || x.fixed == nil || x.driver == nil || x.proc == nil || x.proc.Process == nil || !x.Alive() {
		return empty, false
	}
	base := fmt.Sprintf("/proc/%d", x.proc.Process.Pid)
	process, e := os.Stat(base)
	if e != nil {
		return empty, false
	}
	// The child must be our kernel binary inside the actual named namespace.
	exe, e := os.Stat(base + "/exe")
	expected, e2 := os.Stat(x.driver.bin)
	if e != nil || e2 != nil || !os.SameFile(exe, expected) {
		return empty, false
	}
	ns, e := os.Stat(base + "/ns/net")
	named, e2 := os.Stat(filepath.Join("/var/run/netns", x.ns))
	if e != nil || e2 != nil || !os.SameFile(ns, named) {
		return empty, false
	}
	readOwnedListener := func(v fixedPurpose) (string, bool) {
		data, e := os.ReadFile(base + "/net/" + v.network)
		if e != nil {
			return "", false
		}
		return socketInode(data, v)
	}
	uf, ok := x.fixed.p.purpose(strictprobe.FixedSTUN)
	if !ok {
		return empty, false
	}
	udp, ok := readOwnedListener(uf)
	if !ok {
		return empty, false
	}
	purpose := udp
	if f != uf {
		purpose, ok = readOwnedListener(f)
		if !ok {
			return empty, false
		}
	}
	needs := map[string]bool{udp: true, purpose: true}
	ds, e := os.ReadDir(base + "/fd")
	if e != nil {
		return empty, false
	}
	for _, d := range ds {
		v, e := os.Readlink(base + "/fd/" + d.Name())
		if e == nil {
			delete(needs, v)
		}
	}
	after, e := os.Stat(base)
	if len(needs) != 0 || e != nil || !os.SameFile(process, after) || !x.Alive() {
		return empty, false
	}
	return fixedSocketIdentity{process: process, exe: exe, ns: ns, udp: udp, purpose: purpose}, true
}

// The socket retains the selected namespace after the creating thread
// returns to its own. Restore before handing off the descriptor, including
// when this worker happened to run on the process leader.
func (x *linuxInstance) fixedDial(ctx context.Context, f fixedPurpose, valid func() bool) (net.Conn, error) {
	if !valid() || !x.Alive() {
		return nil, errCheckBinding
	}
	return dialOwnedLoopback(ctx, x.proc.Process.Pid, x.ns, f, valid)
}

func dialOwnedLoopback(ctx context.Context, pid int, namespace string, f fixedPurpose, valid func() bool) (net.Conn, error) {
	if ctx == nil || ctx.Err() != nil || pid <= 0 || !valid() {
		return nil, errCheckBinding
	}
	ns, e := os.Open(fmt.Sprintf("/proc/%d/ns/net", pid))
	if e != nil {
		return nil, errCheckBinding
	}
	defer ns.Close()
	opened, e := ns.Stat()
	named, e2 := os.Stat(filepath.Join("/var/run/netns", namespace))
	if e != nil || e2 != nil || !os.SameFile(opened, named) || !valid() {
		return nil, errCheckBinding
	}
	type result struct {
		fd int
		e  error
	}
	ch := make(chan result, 1)
	go func() {
		runtime.LockOSThread()
		original, err := os.Open("/proc/thread-self/ns/net")
		if err != nil {
			runtime.UnlockOSThread()
			ch <- result{-1, err}
			return
		}
		defer original.Close()
		if e := unix.Setns(int(ns.Fd()), unix.CLONE_NEWNET); e != nil {
			runtime.UnlockOSThread()
			ch <- result{-1, e}
			return
		}
		typ := unix.SOCK_STREAM
		if f.network == "udp" {
			typ = unix.SOCK_DGRAM
		}
		fd, e := unix.Socket(unix.AF_INET, typ|unix.SOCK_CLOEXEC|unix.SOCK_NONBLOCK, 0)
		if e == nil {
			e = unix.SetsockoptString(fd, unix.SOL_SOCKET, unix.SO_BINDTODEVICE, "lo")
		}
		if restore := unix.Setns(int(original.Fd()), unix.CLONE_NEWNET); restore != nil {
			// Exit while locked: a thread in an unconfirmed namespace must
			// never return to the scheduler, even after a socket error.
			if fd >= 0 {
				_ = unix.Close(fd)
			}
			ch <- result{-1, restore}
			return
		}
		runtime.UnlockOSThread()
		ch <- result{fd, e}
	}()
	r := <-ch
	if r.fd >= 0 {
		defer unix.Close(r.fd)
	}
	if r.e != nil || !valid() {
		return nil, errCheckBinding
	}
	e = unix.Connect(r.fd, &unix.SockaddrInet4{Port: f.port, Addr: [4]byte{127, 0, 0, 1}})
	if e == unix.EINPROGRESS {
		poll := []unix.PollFd{{Fd: int32(r.fd), Events: unix.POLLOUT}}
		deadline, ok := ctx.Deadline()
		if !ok {
			return nil, errCheckBinding
		}
		for {
			if !valid() || !time.Now().Before(deadline) {
				return nil, errCheckBinding
			}
			n, err := unix.Poll(poll, 20)
			if err == unix.EINTR {
				continue
			}
			if err != nil {
				return nil, err
			}
			if n > 0 {
				break
			}
		}
		so, err := unix.GetsockoptInt(r.fd, unix.SOL_SOCKET, unix.SO_ERROR)
		if err != nil || so != 0 {
			return nil, errCheckBinding
		}
	} else if e != nil {
		return nil, e
	}
	dup, e := unix.FcntlInt(uintptr(r.fd), unix.F_DUPFD_CLOEXEC, 0)
	if e != nil {
		return nil, e
	}
	file := os.NewFile(uintptr(dup), "fixed-owner")
	defer file.Close()
	c, e := net.FileConn(file)
	if e != nil {
		return nil, e
	}
	// Validate the dedicated transport endpoint before the fixed owner exposes
	// the separately configured logical peer to the protocol parser.
	if f.network == "udp" {
		from, ok := c.RemoteAddr().(*net.UDPAddr)
		if !ok || from.AddrPort() != netip.AddrPortFrom(netip.AddrFrom4([4]byte{127, 0, 0, 1}), uint16(f.port)) || !valid() {
			_ = c.Close()
			return nil, errCheckBinding
		}
	}
	return c, nil
}
