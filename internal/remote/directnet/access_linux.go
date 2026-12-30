//go:build linux

package directnet

import (
	"context"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// Access shares the exact configuration already checked by the owner.
func Access(issuer, dns string) (Network, error) {
	n, e := load()
	if e != nil || "https://"+n.host != issuer || n.dns.String() != dns {
		return Network{}, unavailable
	}
	bin, e := n.executable()
	if e != nil {
		return Network{}, unavailable
	}
	_ = bin.Close()
	return n, nil
}

// DialContext opens only the configured Access origin. The child creates
// the socket as wfaccess, then exits. TLS and all verification stay in the
// owning service. No listener or reusable local proxy is opened.
func (n Network) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	if ctx.Err() != nil || network != "tcp" || address != net.JoinHostPort(n.host, "443") || n.users.access.uid == 0 {
		return nil, unavailable
	}
	if actual, e := load(); e != nil || actual != n {
		return nil, unavailable
	}
	bin, e := n.executable()
	if e != nil {
		return nil, unavailable
	}
	defer bin.Close()
	pair, e := unix.Socketpair(unix.AF_UNIX, unix.SOCK_SEQPACKET|unix.SOCK_CLOEXEC, 0)
	if e != nil {
		return nil, unavailable
	}
	defer unix.Close(pair[0])
	child := os.NewFile(uintptr(pair[1]), "key-request")
	defer child.Close()
	if unix.SetsockoptInt(pair[0], unix.SOL_SOCKET, unix.SO_PASSCRED, 1) != nil ||
		unix.Sendmsg(pair[0], []byte(n.host+"\n"+n.dns.String()), nil, nil, unix.MSG_NOSIGNAL) != nil {
		return nil, unavailable
	}
	timeout, cancel := context.WithTimeout(ctx, 4500*time.Millisecond)
	defer cancel()
	cmd := exec.CommandContext(timeout, "/proc/self/fd/4", "product-key-dial")
	cmd.Env = []string{"HOME=/nonexistent", "LANG=C", "GODEBUG=netdns=go"}
	cmd.Dir = "/"
	cmd.ExtraFiles = []*os.File{child, bin}
	cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: n.users.access.uid, Gid: n.users.access.gid}}
	if cmd.Run() != nil || timeout.Err() != nil {
		return nil, unavailable
	}
	return receiveSocket(pair[0], cmd.Process.Pid, n.users.access)
}

func receiveSocket(fd, pid int, a account) (net.Conn, error) {
	var ack [2]byte
	control := make([]byte, unix.CmsgSpace(unix.SizeofUcred)+unix.CmsgSpace(4))
	length, size, flags, _, e := unix.Recvmsg(fd, ack[:], control, unix.MSG_DONTWAIT|unix.MSG_CMSG_CLOEXEC)
	if e != nil {
		return nil, unavailable
	}
	parts, e := unix.ParseSocketControlMessage(control[:size])
	var files []int
	defer func() {
		for _, v := range files {
			_ = unix.Close(v)
		}
	}()
	var verified bool
	for i := range parts {
		msg := &parts[i]
		switch msg.Header.Type {
		case unix.SCM_RIGHTS:
			fds, err := unix.ParseUnixRights(msg)
			if err == nil {
				files = append(files, fds...)
			}
		case unix.SCM_CREDENTIALS:
			cred, err := unix.ParseUnixCredentials(msg)
			verified = err == nil && int(cred.Pid) == pid && cred.Uid == a.uid && cred.Gid == a.gid
		}
	}
	if e != nil || length != 1 || ack[0] != 1 || flags&(unix.MSG_CTRUNC|unix.MSG_TRUNC) != 0 || !verified || len(parts) != 2 || len(files) != 1 {
		return nil, unavailable
	}
	sock := os.NewFile(uintptr(files[0]), "Access HTTPS")
	files = nil
	defer sock.Close()
	conn, err := net.FileConn(sock)
	if err != nil {
		return nil, unavailable
	}
	peer, ok := conn.RemoteAddr().(*net.TCPAddr)
	if !ok || peer.Port != 443 || !publicAddress(peer.AddrPort().Addr().Unmap()) {
		_ = conn.Close()
		return nil, unavailable
	}
	return conn, nil
}

func keyDestination(msg string) (string, netip.Addr, error) {
	host, raw, ok := strings.Cut(msg, "\n")
	dns, e := netip.ParseAddr(raw)
	if !ok || !issuerPattern.MatchString("https://"+host) || e != nil || !publicAddress(dns) || dns.String() != raw {
		return "", netip.Addr{}, unavailable
	}
	return host, dns, nil
}

// DialKeySocket accepts one request from its privileged parent, over a
// socket pair created before the child dropped credentials. There are no
// host, address or port options on the command line.
func DialKeySocket() error {
	const fd = 3
	peer, e := unix.GetsockoptUcred(fd, unix.SOL_SOCKET, unix.SO_PEERCRED)
	if e != nil || peer.Uid != 0 || int(peer.Pid) != os.Getppid() || os.Geteuid() == 0 || os.Getegid() == 0 {
		return unavailable
	}
	a, e := systemAccounts()
	if e != nil || int(a.access.uid) != os.Geteuid() || int(a.access.gid) != os.Getegid() {
		return unavailable
	}
	var msg [160]byte
	n, _, flags, _, e := unix.Recvmsg(fd, msg[:], nil, unix.MSG_DONTWAIT)
	if e != nil || flags&(unix.MSG_TRUNC|unix.MSG_CTRUNC) != 0 {
		return unavailable
	}
	host, ns, e := keyDestination(string(msg[:n]))
	if e != nil {
		return unavailable
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	resolver := &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
		if network != "udp" && network != "tcp" {
			return nil, unavailable
		}
		return (&net.Dialer{}).DialContext(ctx, network, netip.AddrPortFrom(ns, 53).String())
	}}
	ips, e := resolver.LookupNetIP(ctx, "ip", host+".")
	if e != nil || len(ips) == 0 || len(ips) > 32 {
		return unavailable
	}
	for _, ip := range ips {
		if !publicAddress(ip.Unmap()) {
			return unavailable
		}
	}
	for _, ip := range ips {
		c, err := (&net.Dialer{Timeout: time.Second}).DialContext(ctx, "tcp", net.JoinHostPort(ip.String(), "443"))
		if err != nil {
			continue
		}
		f, err := c.(*net.TCPConn).File()
		_ = c.Close()
		if err != nil {
			return unavailable
		}
		defer f.Close()
		if unix.Sendmsg(fd, []byte{1}, unix.UnixRights(int(f.Fd())), nil, unix.MSG_NOSIGNAL) != nil {
			return unavailable
		}
		return nil
	}
	return unavailable
}
