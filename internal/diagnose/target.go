package diagnose

import (
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"

	"wayfinder/internal/model"
	"wayfinder/internal/routing"
)

// maxQueryLen 推算与诊断输入的长度上限(字节)。
const maxQueryLen = 2048

// normalizeName 把一个主机名或关键字规范成内核比较用的形式(routing.NormalizeDomain:与规则里的写法同一种换算);
// 不合法时返回 false。
func normalizeName(s string) (string, bool) { return routing.NormalizeDomain(s) }

// normalizeDomain 规范化域名;最后一段全是数字的(多半是写错的 IP)不算域名。
func normalizeDomain(s string) (string, bool) {
	d, ok := normalizeName(s)
	if !ok {
		return "", false
	}
	last := d[strings.LastIndexByte(d, '.')+1:]
	if strings.Trim(last, "0123456789") == "" {
		return "", false
	}
	return d, true
}

// parseAddr 读取 IP 字面量(IPv6 可带方括号);带区域标识的不接受。
func parseAddr(s string) (netip.Addr, bool) {
	if strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]") {
		s = s[1 : len(s)-1]
	}
	a, err := netip.ParseAddr(s)
	if err != nil || a.Zone() != "" {
		return netip.Addr{}, false
	}
	return a.Unmap(), true
}

// parsePort 读取 1–65535 的端口。
func parsePort(s string) (uint16, bool) {
	n, err := strconv.ParseUint(s, 10, 16)
	if err != nil || n == 0 {
		return 0, false
	}
	return uint16(n), true
}

func defaultPort(scheme string) uint16 {
	switch scheme {
	case "http", "ws":
		return 80
	case "https", "wss":
		return 443
	}
	return 0
}

// leaseHostname 按 IP 或 MAC 从本机 DHCP 租约里取终端的主机名(用 routing.LeaseHostname,与分流判定取法相同);测试可替换。
var leaseHostname = routing.LeaseHostname

// applySource 把规则页请求里的来源终端填进推算对象:IP 为单个地址(不带区域),MAC 为 6 字节的以太网地址,至少给一个;
// 主机名按 IP 或 MAC 从本机 DHCP 租约里取(内核的 source_hostname 也只认租约)。src 为空时什么都不做,只按目标分流推算。
func applySource(t *routing.Target, src *model.RuleLookupSource) error {
	if src == nil {
		return nil
	}
	ipText, macText := strings.TrimSpace(src.IP), strings.TrimSpace(src.MAC)
	if ipText == "" && macText == "" {
		return badSourceField("source", "来源终端至少要给 IP 或 MAC")
	}
	if ipText != "" {
		ip, err := netip.ParseAddr(ipText)
		if err != nil || ip.Zone() != "" {
			return badSourceField("source.ip", "%q 不是单个 IP 地址（不能写网段或带网卡区域）", ipText)
		}
		t.SourceIP = ip.Unmap()
	}
	if macText != "" {
		mac, ok := routing.NormalizeMAC(macText)
		if !ok {
			return badSourceField("source.mac", "%q 不是合法的 MAC 地址（如 aa:bb:cc:dd:ee:ff）", macText)
		}
		t.SourceMAC = mac
	}
	t.SourceHostname = leaseHostname(t.SourceIP, t.SourceMAC)
	return nil
}

// badSourceField 来源终端写错时的 bad_request:消息为「字段:原因」,detail 为字段的 JSON 路径。
func badSourceField(field, format string, args ...any) error {
	return model.NewError(model.CodeBadRequest, field+":"+fmt.Sprintf(format, args...)).WithDetail(model.FieldDetail{Field: field})
}

// lookupQuery 规则页推算的对象。
type lookupQuery struct {
	// display 规范化后的写法,写进 RouteTrace.Target。
	display string
	target  routing.Target
}

// parseLookupQuery 把规则页的输入拆成推算对象:带协议的 URL 取主机与端口;IP(可带端口);
// 含点的按域名;不含点的按关键字。
func parseLookupQuery(raw string) (lookupQuery, error) {
	q := strings.TrimSpace(raw)
	switch {
	case q == "":
		return lookupQuery{}, model.NewError(model.CodeBadRequest, "query 不能为空：请输入域名、IP、URL 或关键字")
	case len(q) > maxQueryLen:
		return lookupQuery{}, model.Errorf(model.CodeBadRequest, "query 过长：不能超过 %d 字节", maxQueryLen)
	}
	host, portText := q, ""
	var port uint16
	if strings.Contains(q, "://") {
		u, err := url.Parse(q)
		if err != nil || u.Hostname() == "" {
			return lookupQuery{}, model.NewError(model.CodeBadRequest, "query 不是合法的 URL：缺少主机名或格式不对")
		}
		host, portText = u.Hostname(), u.Port()
		port = defaultPort(strings.ToLower(u.Scheme))
	} else if h, p, err := net.SplitHostPort(q); err == nil {
		host, portText = h, p
	}
	if portText != "" {
		p, ok := parsePort(portText)
		if !ok {
			return lookupQuery{}, model.Errorf(model.CodeBadRequest, "query 的端口不合法：%q（应为 1–65535）", portText)
		}
		port = p
	}
	withPort := func(h string) string {
		if port == 0 {
			return h
		}
		return net.JoinHostPort(h, strconv.Itoa(int(port)))
	}
	if ip, ok := parseAddr(host); ok {
		return lookupQuery{display: withPort(ip.String()), target: routing.Target{IP: ip, Port: port, Network: "tcp"}}, nil
	}
	if strings.Contains(host, ".") {
		d, ok := normalizeDomain(host)
		if !ok {
			return lookupQuery{}, model.Errorf(model.CodeBadRequest, "query 不是合法的域名或 IP:%q", host)
		}
		return lookupQuery{display: withPort(d), target: routing.Target{Domain: d, Port: port, Network: "tcp"}}, nil
	}
	kw, ok := normalizeName(host)
	if !ok {
		return lookupQuery{}, model.Errorf(model.CodeBadRequest, "query 不是合法的关键字：%q（只能含字母、数字、连字符与下划线）", host)
	}
	return lookupQuery{display: kw, target: routing.Target{Keyword: kw, Port: port, Network: "tcp"}}, nil
}

// accessTarget 真实路由诊断要访问的地址。
type accessTarget struct {
	// url 规范化后的访问地址(只有 http / https)。
	url *url.URL
	// domain / ip 二选一:主机是域名时为规范化的域名,是 IP 时为地址。
	domain string
	ip     netip.Addr
	port   uint16
}

// parseDiagnoseTarget 规范化诊断目标:域名、IP 或完整 URL;只给主机名时按 https:// 访问。
func parseDiagnoseTarget(raw string) (accessTarget, error) {
	s := strings.TrimSpace(raw)
	switch {
	case s == "":
		return accessTarget{}, model.NewError(model.CodeBadRequest, "target 不能为空：请输入域名、IP 或完整 URL")
	case len(s) > maxQueryLen:
		return accessTarget{}, model.Errorf(model.CodeBadRequest, "target 过长：不能超过 %d 字节", maxQueryLen)
	}
	if !strings.Contains(s, "://") {
		if a, err := netip.ParseAddr(s); err == nil && a.Is6() {
			s = "[" + s + "]"
		}
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil {
		return accessTarget{}, model.NewError(model.CodeBadRequest, "target 不是合法的 URL")
	}
	u.Scheme = strings.ToLower(u.Scheme)
	if u.Scheme != "http" && u.Scheme != "https" {
		return accessTarget{}, model.Errorf(model.CodeBadRequest, "target 只支持 http:// 或 https://,收到 %q", u.Scheme+"://")
	}
	if u.User != nil {
		return accessTarget{}, model.NewError(model.CodeBadRequest, "target 不能带用户名或密码")
	}
	host := u.Hostname()
	if host == "" {
		return accessTarget{}, model.NewError(model.CodeBadRequest, "target 缺少主机名")
	}
	at := accessTarget{port: defaultPort(u.Scheme)}
	portText := u.Port()
	if portText != "" {
		p, ok := parsePort(portText)
		if !ok {
			return accessTarget{}, model.Errorf(model.CodeBadRequest, "target 的端口不合法：%q（应为 1–65535）", portText)
		}
		at.port = p
	}
	var hostText string
	if ip, ok := parseAddr(host); ok {
		at.ip, hostText = ip, ip.String()
	} else if d, ok := normalizeDomain(host); ok {
		at.domain, hostText = d, d
	} else {
		return accessTarget{}, model.Errorf(model.CodeBadRequest, "target 的主机不是合法的域名或 IP:%q", host)
	}
	if portText != "" {
		u.Host = net.JoinHostPort(hostText, strconv.Itoa(int(at.port)))
	} else if at.ip.Is6() {
		u.Host = "[" + hostText + "]"
	} else {
		u.Host = hostText
	}
	u.Fragment, u.RawFragment = "", ""
	if u.Path == "" {
		u.Path = "/"
	}
	at.url = u
	return at, nil
}

// normalizeMethod 访问方法:GET(默认)或 HEAD。
func normalizeMethod(m string) (string, error) {
	switch strings.ToUpper(strings.TrimSpace(m)) {
	case "", http.MethodGet:
		return http.MethodGet, nil
	case http.MethodHead:
		return http.MethodHead, nil
	}
	return "", model.Errorf(model.CodeBadRequest, "method 只能是 GET 或 HEAD，收到 %q", m)
}

// validateMode 诊断方式必须是三种之一。
func validateMode(m model.DiagnoseMode) error {
	switch m {
	case model.DiagnoseSelf, model.DiagnoseVirtualClient, model.DiagnoseKernel:
		return nil
	}
	return model.Errorf(model.CodeBadRequest, "mode 必须是 self / virtual_client / kernel，收到 %q", string(m))
}
