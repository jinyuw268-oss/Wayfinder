package tproxy

import (
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"strconv"
	"strings"

	"wayfinder/internal/model"
	"wayfinder/internal/settings"
)

// 取值范围。MTU 与 UDP 超时为 0 时表示用内核缺省(上游:MTU 65535,UDP 超时 5 分钟)。
const (
	minMTU           = 1280 // IPv6 要求的最小链路 MTU
	maxMTU           = 65535
	minUDPTimeoutSec = 10
	maxUDPTimeoutSec = 3600
	maxIfNameBytes   = 15 // Linux IFNAMSIZ 减去结尾的 0
)

var stacks = []string{"system", "gvisor", "mixed"}

// ifNameChars 网卡名只用字母、数字与 . _ -(Linux 另外禁止 / : 与空白)。
var ifNameChars = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// reservedIfNames 系统与 OpenWrt 常见组件使用的网卡名:回环、以太网、无线、网桥、拨号、隧道、容器等。
var reservedIfNames = regexp.MustCompile(`^(?i:lo|loopback|lan|wan6?|eth\d+(\..+)?|wlan\d+.*|phy\d+.*|br-.+|bond\d+|` +
	`pppoe-.+|ppp\d+|tun\d+|tap\d+|wg\d+|veth.+|docker\d+|ifb\d+|sit\d+|ip6tnl\d+|gre\d+|gretap\d+|erspan\d+|` +
	`usb\d+|wwan\d+|bat\d+|tailscale\d+|zt.+)$`)

// normalize 校验透明代理设置并返回规范化后的副本(端口写法去空白、去重)。
// 错误为 bad_request,写法见 badField。
func normalize(in settings.TProxy) (settings.TProxy, error) {
	out := in
	switch in.Mode {
	case model.TProxyAutoRedirect, model.TProxyTun, model.TProxyOff:
	default:
		return out, badField("mode", "取值须为 auto_redirect / tun / off，收到 %q", in.Mode)
	}

	switch in.PortFilter.Mode {
	case settings.PortsAll, settings.PortsWhitelist, settings.PortsBlacklist:
	default:
		return out, badField("portFilter.mode", "取值须为 all / whitelist / blacklist，收到 %q", in.PortFilter.Mode)
	}
	ports, err := normalizePorts(in.PortFilter.Ports)
	if err != nil {
		return out, err
	}
	if ports == "" && in.PortFilter.Mode != settings.PortsAll {
		return out, badField("portFilter.ports", "方式为 %s 时至少要填一个端口", in.PortFilter.Mode)
	}
	out.PortFilter.Ports = ports

	tun := in.Tun
	if err := checkIfName(tun.InterfaceName); err != nil {
		return out, err
	}
	if tun.MTU != 0 && (tun.MTU < minMTU || tun.MTU > maxMTU) {
		return out, badField("tun.mtu", "须在 %d–%d 之间（0 表示内核缺省），收到 %d", minMTU, maxMTU, tun.MTU)
	}
	if !contains(stacks, tun.Stack) {
		return out, badField("tun.stack", "取值须为 system / gvisor / mixed，收到 %q", tun.Stack)
	}
	if tun.Inet4Address == "" {
		return out, badField("tun.inet4Address", "不能为空")
	}
	p4, err := checkTunPrefix("tun.inet4Address", tun.Inet4Address, false)
	if err != nil {
		return out, err
	}
	out.Tun.Inet4Address = p4.String()
	if tun.Inet6Address == "" {
		if in.IPv6 {
			return out, badField("tun.inet6Address", "开启 IPv6 时不能为空")
		}
	} else {
		p6, err := checkTunPrefix("tun.inet6Address", tun.Inet6Address, true)
		if err != nil {
			return out, err
		}
		out.Tun.Inet6Address = p6.String()
	}
	if tun.UDPTimeoutSec != 0 && (tun.UDPTimeoutSec < minUDPTimeoutSec || tun.UDPTimeoutSec > maxUDPTimeoutSec) {
		return out, badField("tun.udpTimeoutSec", "须在 %d–%d 秒之间（0 表示内核缺省），收到 %d",
			minUDPTimeoutSec, maxUDPTimeoutSec, tun.UDPTimeoutSec)
	}
	return out, nil
}

// normalizePorts 校验端口写法「80,443,8000-8100」:端口 1–65535,段首不大于段尾;
// 分隔符可用半角 / 全角逗号与空白,输出为去重后的半角逗号分隔写法(保留原顺序,「a-a」写成「a」)。
func normalizePorts(s string) (string, error) {
	fields := strings.FieldsFunc(s, func(r rune) bool {
		return r == ',' || r == '\uFF0C' || r == ' ' || r == '\t' || r == '\n' || r == '\r' // '\uFF0C' 为全角逗号
	})
	seen := make(map[string]bool, len(fields))
	out := make([]string, 0, len(fields))
	for _, f := range fields {
		lo, hi, ok := strings.Cut(f, "-")
		start, err := portNumber(lo)
		if err != nil {
			return "", badField("portFilter.ports", "%q 不是合法的端口或端口段：%s", f, err.Error())
		}
		end := start
		if ok {
			if end, err = portNumber(hi); err != nil {
				return "", badField("portFilter.ports", "%q 不是合法的端口或端口段：%s", f, err.Error())
			}
			if start > end {
				return "", badField("portFilter.ports", "%q 的段首大于段尾", f)
			}
		}
		item := strconv.Itoa(start)
		if end != start {
			item += "-" + strconv.Itoa(end)
		}
		if !seen[item] {
			seen[item] = true
			out = append(out, item)
		}
	}
	return strings.Join(out, ","), nil
}

func portNumber(s string) (int, error) {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil {
		return 0, errors.New("须为数字") // 只作原因拼进 portFilter.ports 的消息
	}
	if n < 1 || n > 65535 {
		return 0, errors.New("端口须在 1–65535 之间")
	}
	return n, nil
}

func checkIfName(name string) error {
	switch {
	case name == "":
		return badField("tun.interfaceName", "不能为空")
	case len(name) > maxIfNameBytes:
		return badField("tun.interfaceName", "不能超过 %d 字节，%q 有 %d 字节", maxIfNameBytes, name, len(name))
	case name == "." || name == ".." || !ifNameChars.MatchString(name):
		return badField("tun.interfaceName", "%q 不合法：只能用字母、数字与 . _ -", name)
	case reservedIfNames.MatchString(name):
		return badField("tun.interfaceName", "%q 与系统常见网卡名冲突，请换一个名字", name)
	}
	return nil
}

// checkTunPrefix 校验 tun 地址:合法前缀、地址族正确、不是回环 / 组播 / 链路本地 / 未指定地址,
// 地址本身不是网络号,且段内还有下一个地址(内核用它作 tun 上的 DNS 地址)。
func checkTunPrefix(field, s string, v6 bool) (netip.Prefix, error) {
	p, err := netip.ParsePrefix(strings.TrimSpace(s))
	if err != nil {
		return p, badField(field, "%q 不是合法的地址前缀（如 172.31.254.1/30）", s)
	}
	a := p.Addr()
	if a.Is4() == v6 || a.Is4In6() || a.Zone() != "" {
		family := "IPv4"
		if v6 {
			family = "IPv6"
		}
		return p, badField(field, "%q 须为 %s 地址前缀", s, family)
	}
	if a.IsLoopback() || a.IsMulticast() || a.IsUnspecified() || a.IsLinkLocalUnicast() {
		return p, badField(field, "%q 不能用回环、组播、链路本地或未指定地址", s)
	}
	if a == p.Masked().Addr() || !p.Contains(a.Next()) {
		return p, badField(field, "%q 须为段内的主机地址，且段内还要留出下一个地址（前缀长度 IPv4 不超过 30、IPv6 不超过 126）", s)
	}
	return p, nil
}

// checkFakeIPOverlap 核对 tun 地址所在的段不与 DNS 设置里开启的 FakeIP 地址段重叠(dns 包保存 FakeIP 时做反方向的核对)。
// FakeIP 关着时不核对:留着的旧地址段不生效,开启时由 dns 包核对。地址段为空或写法不合法时不在这里报错:tun 地址已由
// normalize 校验,FakeIP 段由 dns 包校验。
func checkFakeIPOverlap(tun settings.TunParams, f settings.FakeIP) error {
	if !f.Enabled {
		return nil
	}
	for _, c := range []struct{ field, addr, fake string }{
		{"tun.inet4Address", tun.Inet4Address, f.Inet4Range},
		{"tun.inet6Address", tun.Inet6Address, f.Inet6Range},
	} {
		if c.addr == "" || c.fake == "" {
			continue
		}
		p, err := netip.ParsePrefix(c.addr)
		if err != nil {
			continue
		}
		r, err := netip.ParsePrefix(c.fake)
		if err == nil && p.Masked().Overlaps(r) {
			return badField(c.field, "%s 与 DNS 设置里的 FakeIP 地址段 %s 重叠，请换一个段", c.addr, c.fake)
		}
	}
	return nil
}

// checkEntryWhitelist 与 routing、dns 的保存校验对称:目标分流的入口模式为白名单时,开启透明代理(mode 不为 off)要求
// FakeIP 与 DNS 劫持都开着。否则按域名走代理的网站拿不到 FakeIP 地址,不在进内核集合里,在入口被放行、不进内核。
func checkEntryWhitelist(mode model.TProxyMode, doc *settings.Document) error {
	if mode == model.TProxyOff || doc.Routing.EntryMode != model.EntryWhitelist {
		return nil
	}
	switch {
	case !doc.DNS.FakeIP.Enabled:
		return badField("mode", "目标分流的入口模式是白名单，开启透明代理前要先在 DNS 设置里开启 FakeIP（否则按域名走代理的网站拿到真实地址，在入口被放行、不进内核）；或先把入口模式改成黑名单")
	case !doc.DNS.Hijack:
		return badField("mode", "目标分流的入口模式是白名单，开启透明代理前要先在 DNS 设置里开启 DNS 劫持（否则终端的 DNS 查询不进内核、拿不到 FakeIP 地址）；或先把入口模式改成黑名单")
	}
	return nil
}

// badField bad_request:消息为「字段:原因」,detail 为 model.FieldDetail(出错字段在请求体里的 JSON 路径,
// 如 "tun.inet4Address";routing、dns 同一写法)。
func badField(field, format string, args ...any) error {
	return model.NewError(model.CodeBadRequest, field+":"+fmt.Sprintf(format, args...)).
		WithDetail(model.FieldDetail{Field: field})
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
