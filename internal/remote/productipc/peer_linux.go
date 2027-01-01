package productipc

import (
	"net"

	"golang.org/x/sys/unix"
)

const Directory = "/var/run/wayfinder-remote-product"
const Session = Directory + "/session.sock"
const Setup = Directory + "/setup.sock"

// Peer authenticates the actual connected Unix socket, independently of
// request headers or the ownership of the socket's directory entry.
func Peer(conn net.Conn, uid int) bool {
	u, ok := conn.(*net.UnixConn)
	if !ok || uid < 0 {
		return false
	}
	fd, err := u.SyscallConn()
	if err != nil {
		return false
	}
	var verified bool
	err = fd.Control(func(n uintptr) {
		p, e := unix.GetsockoptUcred(int(n), unix.SOL_SOCKET, unix.SO_PEERCRED)
		verified = e == nil && p != nil && p.Pid > 0 && int(p.Uid) == uid
	})
	return err == nil && verified
}
