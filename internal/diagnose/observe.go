package diagnose

import (
	"context"
	"net/netip"
	"slices"
	"strconv"
	"time"

	"wayfinder/internal/ports"
)

// observation 一次真实访问与访问期间对内核连接表的观察。
type observation struct {
	access accessResult
	// local / remote 这次访问第一条拨通的连接的本地端点与对端(经代理访问时对端是代理);一条都没拨通时为零值。
	local, remote netip.AddrPort
	// found 在内核连接表里找到了这次访问的连接 conn。
	found bool
	conn  ports.ClashConnection
}

// watchAccess 发起访问(时限 timeout),并在访问期间轮询内核连接表认出这次访问:每拨通一条连接立即查一次,
// 此后每 interval 查一次,拿到应答头后(连接仍开着)再查一次。clash 为 nil(内核不在跑)时不查。
// 连接表一次都没读成功时返回最后一次读取的错误,不把「没读到」当成「没找到」。
func watchAccess(ctx context.Context, clash ports.Clash, h httpAccess, method string, at accessTarget, interval, timeout time.Duration) (observation, error) {
	tr := newConnTracker()
	type outcome struct {
		res     accessResult
		release func()
	}
	done := make(chan outcome, 1)
	actx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	go func() {
		res, release := h.run(actx, method, at, tr)
		done <- outcome{res, release}
	}()

	w := connWatcher{clash: clash, port: at.port}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	var out outcome
	for waiting := true; waiting; {
		select {
		case out = <-done:
			waiting = false
		case <-tr.dialed:
			w.poll(ctx, tr)
		case <-ticker.C:
			w.poll(ctx, tr)
		}
	}
	w.poll(ctx, tr)
	out.release()
	if clash != nil && !w.read {
		return observation{}, w.err
	}
	local, remote := tr.first()
	return observation{access: out.res, local: local, remote: remote, found: w.found, conn: w.conn}, nil
}

// connWatcher 轮询内核连接表,记下第一条属于这次访问的连接。
type connWatcher struct {
	clash ports.Clash
	// port 这次访问的目标端口。
	port uint16
	// read 至少读成功过一次;err 最近一次读取失败的原因。
	read bool
	err  error
	// found 已找到;conn 为那条连接。
	found bool
	conn  ports.ClashConnection
}

func (w *connWatcher) poll(ctx context.Context, tr *connTracker) {
	if w.clash == nil || w.found {
		return
	}
	snap, err := w.clash.Connections(ctx)
	if err != nil {
		w.err = err
		return
	}
	w.read = true
	local := tr.endpoints()
	for _, c := range snap.Connections {
		if matchConn(c.Metadata, local, w.port) {
			w.found, w.conn = true, c
			return
		}
	}
}

// matchConn 报告连接表里的一条连接是不是这次访问拨出的:源地址与源端口是本次某条连接的本地端点,且目标端口一致。
// 本地端点在本机(或模拟终端的命名空间)里同一时刻唯一,透明代理与回环入站都原样保留它,所以不必再比对目标主机。
func matchConn(md ports.ClashConnectionMeta, local []netip.AddrPort, port uint16) bool {
	src, err := netip.ParseAddr(md.SourceIP)
	if err != nil {
		return false
	}
	sp, err := strconv.ParseUint(md.SourcePort, 10, 16)
	if err != nil {
		return false
	}
	dp, err := strconv.ParseUint(md.DestinationPort, 10, 16)
	if err != nil || uint16(dp) != port {
		return false
	}
	return slices.Contains(local, netip.AddrPortFrom(src.Unmap(), uint16(sp)))
}
