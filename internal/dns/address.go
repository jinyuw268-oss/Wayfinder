package dns

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strconv"
	"strings"

	C "github.com/sagernet/sing-box/constant"
	"golang.org/x/net/idna"
)

// serverAddr 一个 DNS 上游地址拆分后的各部分。
type serverAddr struct {
	// Type 上游传输类型:udp / tcp / tls / https / quic / h3 / dhcp / local。
	Type string
	// Host IP(规范写法)或域名(小写 ASCII);dhcp / local 为空。
	Host string
	// Port 0 表示用该类型的默认端口(udp / tcp 53,tls / quic 853,https / h3 443)。
	Port uint16
	// Path 只有 https / h3 有;空表示上游缺省的 /dns-query。
	Path string
	// Interface 只有 dhcp 有;空表示默认网卡。
	Interface string
}

// ip 返回 Host 对应的地址;Host 是域名或为空时返回零值。
func (a serverAddr) ip() netip.Addr {
	addr, err := netip.ParseAddr(a.Host)
	if err != nil {
		return netip.Addr{}
	}
	return addr
}

// hostIsDomain 报告上游是否以域名写成(连接前要先查询它的地址)。
func (a serverAddr) hostIsDomain() bool {
	return a.Host != "" && !a.ip().IsValid()
}

// effectivePort 返回实际连接的端口。
func (a serverAddr) effectivePort() uint16 {
	if a.Port != 0 {
		return a.Port
	}
	switch a.Type {
	case C.DNSTypeTLS, C.DNSTypeQUIC:
		return 853
	case C.DNSTypeHTTPS, C.DNSTypeHTTP3:
		return 443
	default:
		return 53
	}
}

var schemeTypes = map[string]string{
	"udp":   C.DNSTypeUDP,
	"tcp":   C.DNSTypeTCP,
	"tls":   C.DNSTypeTLS,
	"https": C.DNSTypeHTTPS,
	"quic":  C.DNSTypeQUIC,
	"h3":    C.DNSTypeHTTP3,
	"dhcp":  C.DNSTypeDHCP,
}

// parseServerAddress 按 settings.DNSServer 的写法拆分上游地址:
// 不带前缀为 UDP("223.5.5.5"、"223.5.5.5:5353"、"[2400:3200::1]:53"),
// 其余为 tcp:// tls:// https:// quic:// h3:// 加主机、可选端口(https / h3 还可带路径),
// "dhcp://auto" 或 "dhcp://<网卡名>",以及 "local"。返回的错误文案不带字段名,由调用方补上。
func parseServerAddress(raw string) (serverAddr, error) {
	if raw == "" {
		return serverAddr{}, fmt.Errorf("不能为空")
	}
	if strings.ContainsFunc(raw, func(r rune) bool { return r <= ' ' || r == 0x7f }) {
		return serverAddr{}, fmt.Errorf("不能含空白或控制字符")
	}
	if raw == C.DNSTypeLocal {
		return serverAddr{Type: C.DNSTypeLocal}, nil
	}
	scheme, rest, ok := strings.Cut(raw, "://")
	if !ok {
		return parseBareUDP(raw)
	}
	typ, known := schemeTypes[strings.ToLower(scheme)]
	if !known {
		return serverAddr{}, fmt.Errorf("不认识的前缀 %q（可用 udp:// tcp:// tls:// https:// quic:// h3:// dhcp://,或 local）", scheme+"://")
	}
	if typ == C.DNSTypeDHCP {
		return parseDHCP(rest)
	}
	u, err := url.Parse(typ + "://" + rest)
	if err != nil {
		return serverAddr{}, fmt.Errorf("写法不对：%s", shortURLError(err))
	}
	switch {
	case u.User != nil:
		return serverAddr{}, fmt.Errorf("不能带用户名或密码")
	case u.RawQuery != "" || u.ForceQuery:
		return serverAddr{}, fmt.Errorf("不能带查询参数(?…)")
	case u.Fragment != "" || strings.Contains(rest, "#"):
		return serverAddr{}, fmt.Errorf("不能带 #…")
	case u.Host == "":
		return serverAddr{}, fmt.Errorf("缺少主机")
	case strings.HasSuffix(u.Host, ":"):
		return serverAddr{}, fmt.Errorf("端口为空")
	}
	addr := serverAddr{Type: typ}
	if addr.Host, err = checkHost(u.Hostname()); err != nil {
		return serverAddr{}, err
	}
	if p := u.Port(); p != "" {
		if addr.Port, err = checkPort(p); err != nil {
			return serverAddr{}, err
		}
	}
	path := u.EscapedPath()
	switch typ {
	case C.DNSTypeHTTPS, C.DNSTypeHTTP3:
		if path != "" && path != "/" {
			addr.Path = path
		}
	default:
		if path != "" {
			return serverAddr{}, fmt.Errorf("%s 上游不能带路径", typ)
		}
	}
	return addr, nil
}

func parseBareUDP(raw string) (serverAddr, error) {
	addr := serverAddr{Type: C.DNSTypeUDP}
	host := raw
	if _, err := netip.ParseAddr(raw); err != nil && strings.ContainsAny(raw, ":[]") {
		h, p, err := net.SplitHostPort(raw)
		if err != nil {
			return serverAddr{}, fmt.Errorf("写法不对：IPv6 带端口时写成 [地址]：端口")
		}
		if addr.Port, err = checkPort(p); err != nil {
			return serverAddr{}, err
		}
		host = h
	}
	var err error
	if addr.Host, err = checkHost(host); err != nil {
		return serverAddr{}, err
	}
	return addr, nil
}

func parseDHCP(rest string) (serverAddr, error) {
	addr := serverAddr{Type: C.DNSTypeDHCP}
	if rest == "auto" {
		return addr, nil
	}
	if rest == "" || len(rest) > 15 || rest == "." || rest == ".." {
		return serverAddr{}, fmt.Errorf("dhcp:// 后面写 auto 或网卡名（1–15 个字符）")
	}
	for _, r := range rest {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("._-@", r)) {
			return serverAddr{}, fmt.Errorf("网卡名 %q 含不允许的字符", rest)
		}
	}
	addr.Interface = rest
	return addr, nil
}

// checkHost 核对主机:IP(不带区域、不能是未指定或组播地址)或完整域名;返回规范写法。
func checkHost(host string) (string, error) {
	if host == "" {
		return "", fmt.Errorf("缺少主机")
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		switch {
		case addr.Zone() != "":
			return "", fmt.Errorf("IPv6 地址不能带 %%网卡")
		case addr.IsUnspecified():
			return "", fmt.Errorf("%s 不是可用的服务器地址", host)
		case addr.IsMulticast():
			return "", fmt.Errorf("%s 是组播地址", host)
		}
		return addr.Unmap().String(), nil
	}
	ascii, err := idna.Lookup.ToASCII(strings.TrimSuffix(host, "."))
	if err != nil {
		return "", fmt.Errorf("%q 既不是 IP 也不是合法域名", host)
	}
	if err := checkDomainName(ascii); err != nil {
		return "", fmt.Errorf("%q %v", host, err)
	}
	return ascii, nil
}

// checkDomainName 核对 ASCII 域名:至少两段,每段 1–63 个字母、数字或连字符且不以连字符开头结尾,
// 总长不超过 253,末段不能全是数字(那是写错的 IP)。
func checkDomainName(name string) error {
	if len(name) > 253 {
		return fmt.Errorf("域名过长")
	}
	labels := strings.Split(name, ".")
	if len(labels) < 2 {
		return fmt.Errorf("须是完整域名（如 dns.google）")
	}
	for _, l := range labels {
		if l == "" || len(l) > 63 || l[0] == '-' || l[len(l)-1] == '-' {
			return fmt.Errorf("域名的每一段须为 1–63 个字符且不以连字符开头或结尾")
		}
		for i := 0; i < len(l); i++ {
			c := l[i]
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
				return fmt.Errorf("域名含不允许的字符")
			}
		}
	}
	last := labels[len(labels)-1]
	if strings.Trim(last, "0123456789") == "" {
		return fmt.Errorf("不是合法的 IP 地址")
	}
	return nil
}

func checkPort(p string) (uint16, error) {
	n, err := strconv.ParseUint(p, 10, 16)
	if err != nil || n == 0 {
		return 0, fmt.Errorf("端口 %q 须在 1–65535 之间", p)
	}
	return uint16(n), nil
}

func shortURLError(err error) string {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err.Error()
	}
	return err.Error()
}
