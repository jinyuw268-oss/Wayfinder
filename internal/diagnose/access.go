package diagnose

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"sync"
	"time"

	"wayfinder/internal/model"
)

// userAgent 诊断访问带的标识。
const userAgent = "Wayfinder-Diagnose/1"

// accessResult 一次真实 HTTP 访问的结果:拿到应答时有状态码,失败时有错误;延迟是到拿到应答头(或失败)为止。
type accessResult struct {
	status int
	delay  time.Duration
	err    *model.Error
}

// httpAccess 一次真实 HTTP 访问的拨号方式。证书照常校验(与浏览器看到的一致);不跟随跳转,原样体现首个应答。
type httpAccess struct {
	// dial 建连接,只会收到 IP 字面量的地址。
	dial dialFunc
	// addrs 不按 URL 的主机拨号,而是按序拨这些地址(DNS 一步给出的,或目标本身的 IP),端口取 URL 的;
	// 经代理访问时为空。
	addrs []netip.Addr
	// proxy 不为空时经该 HTTP 代理访问(内核诊断的回环混合入站),DNS 由代理完成。
	proxy *url.URL
}

// run 发起访问,阻塞到拿到应答头或失败。返回结果与 release:调用 release 才关掉应答体与 tr 记下的全部连接,
// 在那之前这次访问的连接一直开着(内核连接表里仍能看到)。
func (h httpAccess) run(ctx context.Context, method string, at accessTarget, tr *connTracker) (accessResult, func()) {
	transport := &http.Transport{
		DialContext: func(dctx context.Context, network, address string) (net.Conn, error) {
			targets, err := h.dialTargets(address)
			if err != nil {
				return nil, err
			}
			return tr.dial(ctx, dctx, network, targets, h.dial)
		},
		DisableCompression: true,
	}
	if h.proxy != nil {
		transport.Proxy = http.ProxyURL(h.proxy)
	}
	client := &http.Client{
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	var resp *http.Response
	release := func() {
		if resp != nil {
			_ = resp.Body.Close()
		}
		transport.CloseIdleConnections()
		tr.closeAll()
	}
	req, err := http.NewRequestWithContext(ctx, method, at.url.String(), nil)
	if err != nil {
		return accessResult{err: model.Errorf(model.CodeInternal, "构造请求失败：%s", err.Error())}, release
	}
	req.Header.Set("User-Agent", userAgent)
	start := time.Now()
	resp, err = client.Do(req)
	res := accessResult{delay: time.Since(start)}
	if err != nil {
		res.err = h.accessError(ctx, err, tr)
		return res, release
	}
	res.status = resp.StatusCode
	return res, release
}

// dialTargets 本次要按序拨的地址:有 addrs 时换成它们(端口取 address 的),否则就是 address 本身。
func (h httpAccess) dialTargets(address string) ([]string, error) {
	if len(h.addrs) == 0 {
		return []string{address}, nil
	}
	_, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(h.addrs))
	for _, a := range h.addrs {
		out = append(out, net.JoinHostPort(a.String(), port))
	}
	return out, nil
}

// accessError 把访问错误转成统一错误,原文进 message:超时为 timeout;
// 经回环入站访问却一条连接都没拨通为 kernel_unreachable;其余(拒绝连接、重置、证书不对等)为 unavailable。
func (h httpAccess) accessError(ctx context.Context, err error, tr *connTracker) *model.Error {
	switch {
	case isTimeout(ctx, err):
		return model.Errorf(model.CodeTimeout, "访问超时：%s", err.Error())
	case h.proxy != nil && tr.dialCount() == 0:
		return model.Errorf(model.CodeKernelUnreachable, "连不上内核回环入站 %s：%s", h.proxy.Host, err.Error())
	default:
		return model.Errorf(model.CodeUnavailable, "访问失败：%s", err.Error())
	}
}

// errAccessReleased 访问已结束后才拨通的连接(会被立即关掉)。
var errAccessReleased = errors.New("diagnose: access already released")

// minDialSlice 按序拨多个地址时每个地址至少分到的时间(同标准库 net.Dialer 的做法)。
const minDialSlice = 2 * time.Second

// connTracker 记下一次访问拨出的每条连接的本地端点(在内核连接表里认出这次访问用)与第一条连接的对端,
// 并把连接留到 closeAll 才真正关闭。
type connTracker struct {
	// dialed 每拨通一条连接发一个信号(满了不等)。
	dialed chan struct{}

	mu sync.Mutex
	// local 按拨通的先后排列;remote 为第一条连接的对端。
	local    []netip.AddrPort
	remote   netip.AddrPort
	held     []net.Conn
	dials    int
	released bool
}

func newConnTracker() *connTracker {
	return &connTracker{dialed: make(chan struct{}, 1)}
}

// dial 按序拨 targets,直到拨通一条;剩余时间均分给还没拨的地址(每个至少 minDialSlice),
// 一个不通的地址不会耗尽全部时间。拨号同时受 dctx(HTTP 客户端给的)与 ctx(这次访问的)约束。
func (t *connTracker) dial(ctx, dctx context.Context, network string, targets []string, dial dialFunc) (net.Conn, error) {
	dctx, cancel := context.WithCancel(dctx)
	defer cancel()
	stop := context.AfterFunc(ctx, cancel)
	defer stop()
	deadline, hasDeadline := ctx.Deadline()
	var lastErr error
	for i, a := range targets {
		actx, acancel := dctx, context.CancelFunc(func() {})
		if left := len(targets) - i; hasDeadline && left > 1 {
			actx, acancel = context.WithTimeout(dctx, max(time.Until(deadline)/time.Duration(left), minDialSlice))
		}
		conn, err := dial(actx, network, a)
		acancel()
		if err != nil {
			lastErr = err
			continue
		}
		return t.hold(conn)
	}
	return nil, lastErr
}

func (t *connTracker) hold(conn net.Conn) (net.Conn, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.released {
		_ = conn.Close()
		return nil, errAccessReleased
	}
	if la, ok := conn.LocalAddr().(*net.TCPAddr); ok {
		ap := la.AddrPort()
		t.local = append(t.local, netip.AddrPortFrom(ap.Addr().Unmap(), ap.Port()))
	}
	if ra, ok := conn.RemoteAddr().(*net.TCPAddr); ok && !t.remote.IsValid() {
		ap := ra.AddrPort()
		t.remote = netip.AddrPortFrom(ap.Addr().Unmap(), ap.Port())
	}
	t.held = append(t.held, conn)
	t.dials++
	select {
	case t.dialed <- struct{}{}:
	default:
	}
	return &heldConn{Conn: conn}, nil
}

// endpoints 已拨通连接的本地端点(源地址 + 源端口)。
func (t *connTracker) endpoints() []netip.AddrPort {
	t.mu.Lock()
	defer t.mu.Unlock()
	return slices.Clone(t.local)
}

// first 第一条拨通的连接的本地端点与对端;一条都没拨通时为零值。
func (t *connTracker) first() (local, remote netip.AddrPort) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.local) > 0 {
		local = t.local[0]
	}
	return local, t.remote
}

func (t *connTracker) dialCount() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.dials
}

// closeAll 关掉全部连接;之后才拨通的连接会被立即关掉。
func (t *connTracker) closeAll() {
	t.mu.Lock()
	held := t.held
	t.held, t.released = nil, true
	t.mu.Unlock()
	for _, c := range held {
		_ = c.Close()
	}
}

// heldConn 让 HTTP 客户端的 Close 只打断进行中的读写(截止时间设到过去,TLS 握手等因此能按时取消),
// 套接字留到 connTracker.closeAll 才关:访问出错后连接仍在内核连接表里,便于观察。
type heldConn struct {
	net.Conn
}

func (c *heldConn) Close() error {
	return c.Conn.SetDeadline(time.Unix(1, 0))
}
