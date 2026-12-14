package wfconntrack

import (
	"net"
	"net/netip"
	"runtime"
	"strings"

	"github.com/sagernet/netlink"
	E "github.com/sagernet/sing/common/exceptions"

	"golang.org/x/sys/unix"
)

// ReleaseMark 删掉网络命名空间 netns(空串为当前命名空间)里连接标记等于 mark 的全部连接跟踪记录,
// 返回删掉的条数。
func ReleaseMark(netns string, mark uint32) (uint, error) {
	return release(netns, []netlink.InetFamily{unix.AF_INET, unix.AF_INET6}, flowMatcher(func(flow *netlink.ConntrackFlow) bool {
		return flow.Mark == mark
	}))
}

// ReleaseFlow 删掉 netns 里原方向与 flow 相同的连接跟踪记录,返回删掉的条数。
func ReleaseFlow(netns string, flow Flow) (uint, error) {
	family := netlink.InetFamily(unix.AF_INET)
	if flow.Source.Addr().Unmap().Is6() {
		family = unix.AF_INET6
	}
	return release(netns, []netlink.InetFamily{family}, flowMatcher(func(entry *netlink.ConntrackFlow) bool {
		return flow.matches(entry.Forward.Protocol,
			netip.AddrPortFrom(addrOf(entry.Forward.SrcIP), entry.Forward.SrcPort),
			netip.AddrPortFrom(addrOf(entry.Forward.DstIP), entry.Forward.DstPort))
	}))
}

type flowMatcher func(flow *netlink.ConntrackFlow) bool

func (m flowMatcher) MatchConntrackFlow(flow *netlink.ConntrackFlow) bool {
	return m(flow)
}

func addrOf(ip net.IP) netip.Addr {
	addr, _ := netip.AddrFromSlice(ip)
	return addr.Unmap()
}

func release(netns string, families []netlink.InetFamily, filter netlink.CustomConntrackFilter) (uint, error) {
	var released uint
	err := inNetworkNamespace(netns, func() error {
		handle, err := netlink.NewHandle(unix.NETLINK_NETFILTER)
		if err != nil {
			return E.Cause(err, "open conntrack netlink")
		}
		defer handle.Close()
		for _, family := range families {
			count, err := handle.ConntrackDeleteFilter(netlink.ConntrackTable, family, filter)
			released += count
			if err != nil {
				return E.Cause(err, "delete conntrack entries")
			}
		}
		return nil
	})
	return released, err
}

// inNetworkNamespace 在 netns 里执行 fn:名字不以 / 开头时按 /run/netns/<名字> 找。换过命名空间的线程不再交还
// 给调度器,随这个协程结束丢弃。
func inNetworkNamespace(netns string, fn func() error) error {
	if netns == "" {
		return fn()
	}
	path := netns
	if !strings.HasPrefix(path, "/") {
		path = "/run/netns/" + netns
	}
	result := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		fd, err := unix.Open(path, unix.O_RDONLY|unix.O_CLOEXEC, 0)
		if err != nil {
			result <- E.Cause(err, "open netns ", netns)
			return
		}
		defer unix.Close(fd)
		if err = unix.Setns(fd, unix.CLONE_NEWNET); err != nil {
			result <- E.Cause(err, "enter netns ", netns)
			return
		}
		result <- fn()
	}()
	return <-result
}
