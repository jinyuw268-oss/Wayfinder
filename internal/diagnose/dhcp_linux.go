//go:build linux

package diagnose

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"os"
	"strconv"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"wayfinder/internal/model"
)

var dhcpServerBroadcast = &net.UDPAddr{IP: net.IPv4bcast, Port: 67}

// listenDHCP 在 0.0.0.0:port 上建 UDP 套接字,绑定到网卡 ifName 并允许广播。
// 套接字建在调用线程所在的网络命名空间里:模拟终端经 nsRunner 调用。
func listenDHCP(ifName string, port int) (*net.UDPConn, error) {
	lc := net.ListenConfig{Control: func(_, _ string, c syscall.RawConn) error {
		var serr error
		if err := c.Control(func(fd uintptr) {
			for _, opt := range []int{unix.SO_REUSEADDR, unix.SO_BROADCAST} {
				if serr = unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, opt, 1); serr != nil {
					return
				}
			}
			serr = unix.SetsockoptString(int(fd), unix.SOL_SOCKET, unix.SO_BINDTODEVICE, ifName)
		}); err != nil {
			return err
		}
		return serr
	}}
	pc, err := lc.ListenPacket(context.Background(), "udp4", net.JoinHostPort("0.0.0.0", strconv.Itoa(port)))
	if err != nil {
		return nil, err
	}
	return pc.(*net.UDPConn), nil
}

// dhcpClient 在一张网卡上做最小 DHCP 交换(DISCOVER / OFFER / REQUEST / ACK 与 RELEASE)。
// 方法都必须在已经进入目标命名空间的线程上调用(经 nsRunner)。
type dhcpClient struct {
	ifName string
	mac    net.HardwareAddr
	xid    uint32
}

// exchange 走一轮 DISCOVER → OFFER → REQUEST → ACK,返回租约;deadline 为整轮的截止时间。
// 发 REQUEST 之前调 requested(服务器给的地址与服务器标识):从那一刻起无论成败都要 RELEASE。
func (c dhcpClient) exchange(deadline time.Time, requested func(clientLease)) (clientLease, error) {
	conn, err := listenDHCP(c.ifName, 68)
	if err != nil {
		return clientLease{}, model.Errorf(model.CodeInternal, "模拟终端建 DHCP 套接字失败：%s", err.Error())
	}
	defer conn.Close()

	offer, err := c.transact(conn, c.message(dhcpDiscover, netip.Addr{}, nil), dhcpOffer, "OFFER", deadline)
	if err != nil {
		return clientLease{}, err
	}
	offered := leaseFrom(offer)
	requested(offered)
	req := c.message(dhcpRequest, netip.Addr{}, map[byte][]byte{
		optRequestedIP: as4(offered.ip),
		optServerID:    as4(offered.serverID),
	})
	ack, err := c.transact(conn, req, dhcpAck, "ACK", deadline)
	if err != nil {
		return clientLease{}, err
	}
	return leaseFrom(ack), nil
}

// errNoReply 这一次等待里没有收到想要的应答。
var errNoReply = errors.New("diagnose: no DHCP reply")

// transact 广播 msg 并等类型为 want 的应答;没等到就按 0.5s、1s、2s、4s… 的间隔重发(RFC 2131 4.1),
// 直到 deadline。网卡刚启用时的头一个报文可能被丢掉,不重发就会白等到超时。
func (c dhcpClient) transact(conn *net.UDPConn, msg dhcpMessage, want byte, wantName string, deadline time.Time) (dhcpMessage, error) {
	wait := 500 * time.Millisecond
	for {
		if err := c.send(conn, msg, dhcpServerBroadcast); err != nil {
			return dhcpMessage{}, err
		}
		until := time.Now().Add(wait)
		if until.After(deadline) {
			until = deadline
		}
		reply, err := c.await(conn, want, until)
		if !errors.Is(err, errNoReply) {
			return reply, err
		}
		if !time.Now().Before(deadline) {
			return dhcpMessage{}, model.Errorf(model.CodeTimeout, "模拟终端 DHCP 入网超时：没有等到 %s", wantName)
		}
		wait = min(wait*2, 4*time.Second)
	}
}

// release 发 RELEASE。addrSet 为真(终端网卡上已经配好租约地址)且服务器标识在终端网段里时,按 RFC 2131
// 单播给服务器,发送出错再广播;其余情况直接广播:没有地址时单播报文的源地址是 0.0.0.0,服务器会当成非法来源丢掉;
// 服务器标识不在终端网段(经中继分配)而默认路由还没配好时,绑定了网卡的套接字会把它当成同一链路上的地址去找,
// 报文悄悄丢掉。这两种情况发送方都看不到错误,广播则由服务器或中继收到。
func (c dhcpClient) release(l clientLease, addrSet bool) error {
	conn, err := listenDHCP(c.ifName, 68)
	if err != nil {
		return err
	}
	defer conn.Close()
	msg := c.message(dhcpRelease, l.ip, map[byte][]byte{optServerID: as4(l.serverID)})
	onLink := l.serverID.Is4() && netip.PrefixFrom(l.ip, l.mask).Masked().Contains(l.serverID)
	if !addrSet || !onLink {
		return c.send(conn, msg, dhcpServerBroadcast)
	}
	uerr := c.send(conn, msg, net.UDPAddrFromAddrPort(netip.AddrPortFrom(l.serverID, 67)))
	if uerr == nil {
		return nil
	}
	if berr := c.send(conn, msg, dhcpServerBroadcast); berr != nil {
		return errors.Join(uerr, berr)
	}
	return nil
}

// message 构造客户端报文,都带客户端标识。DISCOVER / REQUEST 另带请求参数并要求服务器广播应答(终端还没有地址);
// RELEASE 按 RFC 2131 表 5 不带请求参数、flags 为 0。
func (c dhcpClient) message(msgType byte, ciaddr netip.Addr, opts map[byte][]byte) dhcpMessage {
	all := map[byte][]byte{optClientID: append([]byte{dhcpHTypeEth}, macBytes(c.mac)...)}
	var flags uint16
	if msgType != dhcpRelease {
		all[optParamList] = dhcpParamList
		flags = dhcpFlagBroadcast
	}
	for k, v := range opts {
		all[k] = v
	}
	return dhcpMessage{
		op:      dhcpOpRequest,
		xid:     c.xid,
		flags:   flags,
		ciaddr:  ciaddr,
		mac:     c.mac,
		msgType: msgType,
		options: all,
	}
}

func (c dhcpClient) send(conn *net.UDPConn, msg dhcpMessage, to *net.UDPAddr) error {
	if _, err := conn.WriteToUDP(msg.encode(), to); err != nil {
		return model.Errorf(model.CodeUnavailable, "模拟终端发 DHCP 报文失败：%s", err.Error())
	}
	return nil
}

// await 读报文直到拿到 xid 匹配、类型为 want 的应答;到 until 还没有时返回 errNoReply,NAK 报错。
func (c dhcpClient) await(conn *net.UDPConn, want byte, until time.Time) (dhcpMessage, error) {
	if err := conn.SetReadDeadline(until); err != nil {
		return dhcpMessage{}, model.Errorf(model.CodeInternal, "模拟终端设置 DHCP 时限失败：%s", err.Error())
	}
	buf := make([]byte, 1500)
	for {
		n, _, err := conn.ReadFromUDP(buf)
		if errors.Is(err, os.ErrDeadlineExceeded) {
			return dhcpMessage{}, errNoReply
		}
		if err != nil {
			return dhcpMessage{}, model.Errorf(model.CodeInternal, "模拟终端读 DHCP 报文失败：%s", err.Error())
		}
		msg, err := decodeDHCP(buf[:n])
		if err != nil || msg.op != dhcpOpReply || msg.xid != c.xid {
			continue
		}
		switch msg.msgType {
		case want:
			return msg, nil
		case dhcpNak:
			return dhcpMessage{}, model.NewError(model.CodeUnavailable, "模拟终端 DHCP 入网失败：服务器拒绝了请求（NAK）")
		}
	}
}
