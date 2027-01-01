//go:build linux

package directnet

import (
	"net/netip"
	"os"
	"runtime"
	"strconv"
	"syscall"

	"golang.org/x/sys/unix"
)

// OpenWrt normally points /etc/resolv.conf at /tmp/resolv.conf. Hide that
// target only inside the connector's own mount namespace. Even when the
// host file is missing, no host directory or resolver file is written.
func connectorDNS(ns netip.Addr) error {
	link, e := os.Readlink("/etc/resolv.conf")
	if e != nil || (link != "/tmp/resolv.conf" && link != "../tmp/resolv.conf") || !publicAddress(ns) {
		return unavailable
	}
	var tmp unix.Stat_t
	if unix.Lstat("/tmp", &tmp) != nil || tmp.Mode&unix.S_IFMT != unix.S_IFDIR || tmp.Uid != 0 {
		return unavailable
	}
	if unix.Unshare(unix.CLONE_NEWNS) != nil || unix.Mount("", "/", "", unix.MS_PRIVATE|unix.MS_REC, "") != nil ||
		unix.Mount("tmpfs", "/tmp", "tmpfs", unix.MS_NOSUID|unix.MS_NODEV|unix.MS_NOEXEC, "mode=0755,size=1m") != nil {
		return unavailable
	}
	resolv := "nameserver " + ns.String() + "\n"
	f, err := os.OpenFile("/tmp/resolv.conf", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return unavailable
	}
	_, e = f.WriteString(resolv)
	modeErr := f.Chmod(0644)
	if f.Close() != nil || e != nil || modeErr != nil {
		return unavailable
	}
	raw, err := os.ReadFile("/etc/resolv.conf")
	if err != nil || string(raw) != resolv {
		return unavailable
	}
	return nil
}

// StartConnector only runs as the process created for the managed tunnel.
// It replaces itself after setting up DNS and dropping all root identities.
func StartConnector(readyPort string) error {
	n, err := load()
	if err != nil {
		return err
	}
	path := "/usr/bin/cloudflared"
	if n.phone {
		path = ConnectorPath
	}
	bin, err := secureFile(path, 0755)
	if err != nil {
		return unavailable
	}
	defer bin.Close()
	if n.phone && !verifiedConnector(bin) {
		return unavailable
	}
	var magic [4]byte
	if _, err = bin.ReadAt(magic[:], 0); err != nil || string(magic[:]) != "\x7fELF" {
		return unavailable
	}
	args := []string{"cloudflared", "tunnel", "--no-autoupdate"}
	if readyPort != "" {
		port, ok := numeric(readyPort)
		if !ok || port < 1024 || port > 65535 || port == 24876 {
			return unavailable
		}
		args = append(args, "--metrics", "127.0.0.1:"+readyPort)
	}
	args = append(args, "run", "--token-file", "/etc/wayfinder-owner-tunnel/token")
	// Never return this thread to the Go scheduler after changing its
	// namespace. The command exits immediately on any setup failure.
	runtime.LockOSThread()
	if connectorDNS(n.dns) != nil {
		return unavailable
	}
	a := n.users.connector
	uid, gid := int(a.uid), int(a.gid)
	if unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0) != nil || unix.Setgroups(nil) != nil ||
		unix.Setresgid(gid, gid, gid) != nil || unix.Setresuid(uid, uid, uid) != nil ||
		os.Geteuid() != uid || os.Getuid() != uid || os.Getegid() != gid || os.Getgid() != gid || os.Chdir("/") != nil {
		return unavailable
	}
	if groups, e := os.Getgroups(); e != nil || len(groups) != 0 {
		return unavailable
	}
	env := []string{"HOME=/nonexistent", "PATH=/usr/bin:/bin", "LANG=C", "GODEBUG=netdns=go"}
	if syscall.Exec("/proc/self/fd/"+strconv.Itoa(int(bin.Fd())), args, env) != nil {
		return unavailable
	}
	return nil
}
