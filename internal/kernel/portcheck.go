package kernel

import (
	"fmt"
	"io/fs"
	"net"
	"strconv"
	"strings"

	"wayfinder/internal/model"
)

// probePortBind 绑定一次判断端口是否可用,随即释放。
func probePortBind(network, addr string) error {
	if network == "udp" {
		c, err := net.ListenPacket("udp", addr)
		if err != nil {
			return err
		}
		return c.Close()
	}
	l, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	return l.Close()
}

// pickLoopbackPort 向系统要一个回环上的空闲端口。
func pickLoopbackPort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}

// portsNotHeldBy 新配置要监听、而当前进程没在用的端口(按协议与端口号比较,不看监听地址);cur 为 nil 时即全部。
func portsNotHeldBy(view configView, cur *runningKernel) []portUse {
	if cur == nil {
		return view.Ports
	}
	held := map[string]bool{}
	for _, u := range cur.view.Ports {
		if _, p, err := net.SplitHostPort(u.Addr); err == nil {
			held[u.Network+" "+p] = true
		}
	}
	var out []portUse
	for _, u := range view.Ports {
		if _, p, err := net.SplitHostPort(u.Addr); err != nil || !held[u.Network+" "+p] {
			out = append(out, u)
		}
	}
	return out
}

// checkPortsFree 启动前确认内核要监听的端口都可用;第一个不可用的返回 conflict,写明哪个端口,
// 能从 /proc 查到占用进程就带上进程名。
func (m *Manager) checkPortsFree(uses []portUse) *model.Error {
	for _, u := range uses {
		err := m.probePort(u.Network, u.Addr)
		if err == nil {
			continue
		}
		_, p, _ := net.SplitHostPort(u.Addr)
		port, _ := strconv.Atoi(p)
		label := fmt.Sprintf("端口 %d（%s，%s）", port, u.What, strings.ToUpper(u.Network))
		if !isAddrInUse(err) {
			return model.Errorf(model.CodeConflict, "%s无法监听：%s", label, clipReason(err.Error(), 200))
		}
		msg := label + "已被占用"
		if owner := portOwner(m.procFS, u.Network, port); owner != "" {
			msg += "，占用进程：" + owner
		}
		return model.NewError(model.CodeConflict, msg)
	}
	return nil
}

// portOwner 从 /proc 查占用该端口的进程(TCP 只看监听中的套接字),返回「进程名(PID n)」;查不到返回空串。
// fsys 的根对应系统根目录。
func portOwner(fsys fs.FS, network string, port int) string {
	if fsys == nil || port <= 0 {
		return ""
	}
	tables := []string{"proc/net/tcp", "proc/net/tcp6"}
	if network == "udp" {
		tables = []string{"proc/net/udp", "proc/net/udp6"}
	}
	sockets := map[string]bool{}
	for _, name := range tables {
		data, err := fs.ReadFile(fsys, name)
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(data), "\n")[1:] {
			f := strings.Fields(line)
			if len(f) < 10 {
				continue
			}
			i := strings.LastIndexByte(f[1], ':')
			if i < 0 {
				continue
			}
			p, err := strconv.ParseUint(f[1][i+1:], 16, 16)
			if err != nil || int(p) != port {
				continue
			}
			if network != "udp" && f[3] != "0A" { // 0A 即 LISTEN
				continue
			}
			if f[9] != "0" {
				sockets["socket:["+f[9]+"]"] = true
			}
		}
	}
	if len(sockets) == 0 {
		return ""
	}
	procs, err := fs.ReadDir(fsys, "proc")
	if err != nil {
		return ""
	}
	for _, d := range procs {
		pid := d.Name()
		if !isPIDName(pid) {
			continue
		}
		fds, err := fs.ReadDir(fsys, "proc/"+pid+"/fd")
		if err != nil {
			continue
		}
		for _, fd := range fds {
			target, err := fs.ReadLink(fsys, "proc/"+pid+"/fd/"+fd.Name())
			if err != nil || !sockets[target] {
				continue
			}
			comm, _ := fs.ReadFile(fsys, "proc/"+pid+"/comm")
			if name := strings.TrimSpace(string(comm)); name != "" {
				return fmt.Sprintf("%s(PID %s)", name, pid)
			}
			return "PID " + pid
		}
	}
	return ""
}

// isPIDName /proc 下的目录名是否是进程号。
func isPIDName(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}
