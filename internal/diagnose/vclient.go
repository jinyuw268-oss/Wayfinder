package diagnose

import (
	"context"
	"net"
	"net/netip"

	"wayfinder/internal/model"
)

// vcParams 模拟局域网终端一次入网的输入。
type vcParams struct {
	// localAddrs 本机地址:判断 DHCP 给的网关是不是本机、找改指的目标。
	localAddrs []netip.Addr
}

// vcSession 一次模拟终端入网后的产物。
type vcSession struct {
	client model.VirtualClient
	// dnsServer 终端用的 DNS(IP:端口);DHCP 没下发且没有改指时为空。
	dnsServer string
	// dial 在终端的命名空间里拨号,只接受 IP 字面量地址。
	dial  dialFunc
	notes []model.TraceNote
	// cleanup 发 DHCP RELEASE、删掉 veth 与命名空间;无论诊断成败都要调。
	cleanup func()
}

// vcBackend 模拟终端所需的系统操作。Linux 实现建命名空间 / veth 并经 DHCP 入网;其他平台返回 not_supported。
type vcBackend interface {
	run(ctx context.Context, p vcParams) (*vcSession, error)
}

// traceNoteDetail not_supported 等错误携带的说明码(前端映射文案)。
type traceNoteDetail struct {
	Notes []model.TraceNote `json:"notes"`
}

// notSupportedVC 构造带 NoteVirtualClientLimit 的 not_supported 错误。
func notSupportedVC(format string, args ...any) *model.Error {
	return model.Errorf(model.CodeNotSupported, format, args...).
		WithDetail(traceNoteDetail{Notes: []model.TraceNote{{Code: model.NoteVirtualClientLimit}}})
}

// virtualClient 模拟局域网终端诊断:同一时刻只允许一个(并发请求回 conflict)。
// 入网后在终端的命名空间里做 DNS 查询与访问,判入口与出口的方法同面板自测;结束时无论成败都清理。
func (s *service) virtualClient(ctx context.Context, method string, at accessTarget) (model.RouteTrace, *model.VirtualClient, error) {
	if !s.vcMu.TryLock() {
		return model.RouteTrace{}, nil, model.NewError(model.CodeConflict, "已有一个模拟局域网终端诊断在进行，请稍后再试")
	}
	defer s.vcMu.Unlock()

	snap, err := s.snapshot(ctx)
	if err != nil {
		return model.RouteTrace{}, nil, err
	}
	sess, err := s.vc.run(ctx, vcParams{localAddrs: s.localAddrs()})
	if err != nil {
		return model.RouteTrace{}, nil, err
	}
	defer sess.cleanup()

	// 终端的租约地址读不出时为零值,probe 改用这次连接的本地地址(在终端的命名空间里两者相同)。
	sourceIP, _ := netip.ParseAddr(sess.client.IP)
	trace, err := s.probe(ctx, snap, method, at, liveProbe{
		query: func(ctx context.Context, name string) (dnsResult, error) {
			if sess.dnsServer == "" {
				return dnsResult{}, model.NewError(model.CodeUnavailable, "模拟终端没有 DNS 服务器：DHCP 没有下发")
			}
			// 模拟终端只用 IPv4(命名空间里关了 IPv6),只查 A 记录。
			return queryDirect(ctx, sess.dial, sess.dnsServer, name, "ipv4_only")
		},
		server:    sess.dnsServer,
		access:    httpAccess{dial: sess.dial},
		sourceIP:  sourceIP,
		sourceMAC: sess.client.MAC,
	})
	if err != nil {
		return model.RouteTrace{}, nil, err
	}
	merged := notes(sess.notes)
	for _, n := range trace.Notes {
		merged.add(n.Code, n.Params)
	}
	trace.Notes = merged
	return trace, &sess.client, nil
}

// pickLANAddr 从本机地址里挑一个与 client 同网段的 IPv4 地址(作为改指后的网关 / DNS)。
func pickLANAddr(localAddrs []netip.Addr, client netip.Addr, mask int) (netip.Addr, bool) {
	if !client.Is4() {
		return netip.Addr{}, false
	}
	prefix, err := client.Prefix(mask)
	if err != nil {
		return netip.Addr{}, false
	}
	for _, a := range localAddrs {
		if a.Is4() && prefix.Contains(a) {
			return a, true
		}
	}
	return netip.Addr{}, false
}

// randomLocalMAC 生成一个本地管理(locally administered)、单播的随机 MAC。
func randomLocalMAC(r func([]byte) (int, error)) (net.HardwareAddr, error) {
	mac := make([]byte, 6)
	if _, err := r(mac); err != nil {
		return nil, err
	}
	mac[0] = (mac[0] | 0x02) &^ 0x01 // 本地管理位置 1,单播位清 0
	return net.HardwareAddr(mac), nil
}
