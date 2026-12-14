package diagnose

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"strings"

	mdns "github.com/miekg/dns"

	"wayfinder/internal/model"
)

// dialFunc 建一条到 network/address 的连接;address 一律是 IP 字面量加端口(模拟终端在命名空间里拨号,
// 只有字面量地址才保证套接字建在命名空间里)。
type dialFunc func(ctx context.Context, network, address string) (net.Conn, error)

// dnsResult 一次域名查询(按策略查 A / AAAA)的结果。
type dnsResult struct {
	// addrs 应答里的地址,按查询顺序去重。
	addrs []netip.Addr
	// answers 应答文本(用于展示),如 "A 93.184.216.34"、"CNAME example.net"。
	answers []string
	// rcode 应答码文字:有一种记录类型不是 NOERROR 时取它(如 NXDOMAIN),否则 NOERROR。
	rcode string
}

func (r *dnsResult) addRcode(rcode int) {
	if r.rcode == "" || r.rcode == mdns.RcodeToString[mdns.RcodeSuccess] {
		r.rcode = rcodeText(rcode)
	}
}

func (r *dnsResult) addAddr(kind string, a netip.Addr) {
	a = a.Unmap()
	if !slices.Contains(r.addrs, a) {
		r.addrs = append(r.addrs, a)
	}
	r.answers = append(r.answers, kind+" "+a.String())
}

// answerAddrs 从应答文本(「A <地址>」「AAAA <地址>」)里取出地址,保持顺序;其余类型跳过。
func answerAddrs(answers []string) []netip.Addr {
	var out []netip.Addr
	for _, s := range answers {
		kind, v, ok := strings.Cut(s, " ")
		if !ok || (kind != "A" && kind != "AAAA") {
			continue
		}
		if a, err := netip.ParseAddr(v); err == nil {
			out = append(out, a.Unmap())
		}
	}
	return out
}

func rcodeText(rcode int) string {
	if s, ok := mdns.RcodeToString[rcode]; ok {
		return s
	}
	return "RCODE" + strconv.Itoa(rcode)
}

// queryTypes 按 DNS 策略(settings.DNS.Strategy)给出要查的记录类型与顺序。
func queryTypes(strategy string) []uint16 {
	switch strings.ToLower(strings.TrimSpace(strategy)) {
	case "ipv4_only":
		return []uint16{mdns.TypeA}
	case "ipv6_only":
		return []uint16{mdns.TypeAAAA}
	case "prefer_ipv6":
		return []uint16{mdns.TypeAAAA, mdns.TypeA}
	default:
		return []uint16{mdns.TypeA, mdns.TypeAAAA}
	}
}

// queryDirect 经 dial 向 server(IP:端口)查询 name 的地址记录(按 strategy 取舍)。
// 应答码为 NXDOMAIN 或没有地址不算错误(结果里没有地址);其他错误一律是 *model.Error。
func queryDirect(ctx context.Context, dial dialFunc, server, name, strategy string) (dnsResult, error) {
	var res dnsResult
	for _, qtype := range queryTypes(strategy) {
		reply, err := exchangeUDP(ctx, dial, server, name, qtype)
		if err != nil {
			return dnsResult{}, err
		}
		if reply.Rcode != mdns.RcodeSuccess && reply.Rcode != mdns.RcodeNameError {
			return dnsResult{}, model.Errorf(model.CodeUnavailable, "DNS %s 查询 %s 返回 %s", server, name, rcodeText(reply.Rcode))
		}
		res.addRcode(reply.Rcode)
		for _, rr := range reply.Answer {
			switch v := rr.(type) {
			case *mdns.A:
				if a, ok := netip.AddrFromSlice(v.A); ok {
					res.addAddr("A", a)
				}
			case *mdns.AAAA:
				if a, ok := netip.AddrFromSlice(v.AAAA); ok {
					res.addAddr("AAAA", a)
				}
			case *mdns.CNAME:
				res.answers = append(res.answers, "CNAME "+strings.TrimSuffix(v.Target, "."))
			}
		}
	}
	return res, nil
}

// exchangeUDP 发一次 UDP 查询并等应答;时限取 ctx 的截止时间。
func exchangeUDP(ctx context.Context, dial dialFunc, server, name string, qtype uint16) (*mdns.Msg, error) {
	conn, err := dial(ctx, "udp", server)
	if err != nil {
		return nil, dnsNetError(ctx, server, err)
	}
	defer conn.Close()
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	msg := new(mdns.Msg)
	msg.SetQuestion(mdns.Fqdn(name), qtype)
	msg.RecursionDesired = true
	co := &mdns.Conn{Conn: conn}
	if err := co.WriteMsg(msg); err != nil {
		return nil, dnsNetError(ctx, server, err)
	}
	for {
		reply, err := co.ReadMsg()
		if err != nil {
			return nil, dnsNetError(ctx, server, err)
		}
		if reply.Id == msg.Id {
			return reply, nil
		}
	}
}

// noAddrError DNS 应答里没有地址时 DNS 一步的错误。
func noAddrError(name string, res dnsResult) *model.Error {
	return model.Errorf(model.CodeNotFound, "DNS 查询 %s 没有拿到地址（应答码 %s）", name, res.rcode)
}

// dnsNetError 把 DNS 查询的网络错误转成统一错误:超时为 timeout,其余为 unavailable(原文进 message)。
func dnsNetError(ctx context.Context, server string, err error) *model.Error {
	if isTimeout(ctx, err) {
		return model.Errorf(model.CodeTimeout, "DNS %s 查询超时：%s", server, err.Error())
	}
	return model.Errorf(model.CodeUnavailable, "DNS %s 查询失败：%s", server, err.Error())
}

// isTimeout 报告错误是否是超时(含 ctx 到期)。
func isTimeout(ctx context.Context, err error) bool {
	var ne net.Error
	return errors.Is(err, context.DeadlineExceeded) || errors.Is(err, os.ErrDeadlineExceeded) ||
		errors.As(err, &ne) && ne.Timeout() || errors.Is(ctx.Err(), context.DeadlineExceeded)
}
