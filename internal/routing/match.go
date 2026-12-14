package routing

import (
	"fmt"
	"net"
	"net/netip"
	"path"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/net/idna"
)

// 本文件是分流匹配用到的写法检查与比较:端口与端口段、域名、IP 段、MAC、主机名通配。
// 生成配置、保存时校验与 Explain 推算都只经这里,保证三处的写法规则一致。

// portRange 一个端口或端口段(lo == hi 时是单个端口)。
type portRange struct{ lo, hi uint16 }

func (r portRange) contains(p uint16) bool { return p >= r.lo && p <= r.hi }

// String 返回设置里的写法:"443" 或 "8000-8100"。
func (r portRange) String() string {
	if r.lo == r.hi {
		return strconv.Itoa(int(r.lo))
	}
	return fmt.Sprintf("%d-%d", r.lo, r.hi)
}

// parsePortSpec 读取 "443" 或 "8000-8100";端口取 1–65535,段的起点不得大于终点。
func parsePortSpec(s string) (portRange, error) {
	s = strings.TrimSpace(s)
	lo, hi, isRange := strings.Cut(s, "-")
	a, err := parsePort(lo)
	if err != nil {
		return portRange{}, err
	}
	if !isRange {
		return portRange{a, a}, nil
	}
	b, err := parsePort(hi)
	if err != nil {
		return portRange{}, err
	}
	if a > b {
		return portRange{}, fmt.Errorf("端口段起点 %d 大于终点 %d", a, b)
	}
	return portRange{a, b}, nil
}

func parsePort(s string) (uint16, error) {
	s = strings.TrimSpace(s)
	n, err := strconv.ParseUint(s, 10, 16)
	if err != nil || n == 0 {
		return 0, fmt.Errorf("端口应为 1–65535 的整数：%q", s)
	}
	return uint16(n), nil
}

// parsePortList 读取逗号分隔的端口与端口段,如 "80,443,8000-8100"(进内核端口的写法);空串返回空列表。
func parsePortList(s string) ([]portRange, error) {
	var out []portRange
	for item := range strings.SplitSeq(s, ",") {
		if strings.TrimSpace(item) == "" {
			continue
		}
		r, err := parsePortSpec(item)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, nil
}

func portListString(rs []portRange) string {
	parts := make([]string, len(rs))
	for i, r := range rs {
		parts[i] = r.String()
	}
	return strings.Join(parts, ",")
}

// parsePrefixOrAddr 读取 IP 段或单个 IP(单个 IP 换算成 /32 或 /128),与内核 ip_cidr 的写法一致;
// 段换成网络地址的写法(如 "10.1.2.3/8" 换成 "10.0.0.0/8")。
func parsePrefixOrAddr(s string) (netip.Prefix, error) {
	s = strings.TrimSpace(s)
	if p, err := netip.ParsePrefix(s); err == nil {
		if p.Addr().Is4In6() && p.Bits() >= 96 {
			p = netip.PrefixFrom(p.Addr().Unmap(), p.Bits()-96)
		}
		return p.Masked(), nil
	}
	a, err := netip.ParseAddr(s)
	if err != nil {
		return netip.Prefix{}, fmt.Errorf("不是 IP 或 IP 段：%q", s)
	}
	a = a.Unmap()
	return netip.PrefixFrom(a, a.BitLen()), nil
}

// idnaProfile 域名规范化:按查询用途做映射(大小写、全角字母与全角句号「。」等)并把国际化域名转成 Punycode。
// 不检查连字符位置("r3---sn-xxx" 这类 CDN 主机名很常见),不按严格主机名规则(允许下划线,ASCII 字符另由
// normalizeDomain 检查)。内核拿到的查询名都是这样映射过的,规则里的写法要按同样的方式换算才对得上。
var idnaProfile = idna.New(
	idna.MapForLookup(),
	idna.BidiRule(),
	idna.Transitional(false),
	idna.CheckHyphens(false),
	idna.StrictDomainName(false),
	idna.VerifyDNSLength(true),
)

// normalizeDomain 把域名换成内核比较用的形式:去空白、去掉末尾的点,按 idnaProfile 映射并换成 Punycode、转小写;
// 每段只能是字母、数字、- 与 _,段长 1–63,总长不超过 253。routing / dns / tproxy / diagnose 共用这一份(见 shared.go 的 NormalizeDomain)。
func normalizeDomain(s string) (string, bool) {
	s = strings.TrimSuffix(strings.TrimSpace(s), ".")
	if s == "" {
		return "", false
	}
	s, err := idnaProfile.ToASCII(s)
	if err != nil {
		return "", false
	}
	s = strings.ToLower(s)
	if len(s) > 253 {
		return "", false
	}
	for label := range strings.SplitSeq(s, ".") {
		if label == "" || len(label) > 63 {
			return "", false
		}
		for i := 0; i < len(label); i++ {
			c := label[i]
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
				return "", false
			}
		}
	}
	return s, true
}

// normalizeSuffix 域名后缀:写法同域名,可以带一个前导点(".example.com" 只命中子域名)。
func normalizeSuffix(s string) (string, bool) {
	s = strings.TrimSpace(s)
	dot := strings.HasPrefix(s, ".")
	d, ok := normalizeDomain(strings.TrimPrefix(s, "."))
	if !ok {
		return "", false
	}
	if dot {
		return "." + d, true
	}
	return d, true
}

// normalizeKeyword 域名关键字:小写,不含空白;空串表示不合法。
func normalizeKeyword(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if strings.ContainsFunc(s, func(r rune) bool { return r <= ' ' || r == 0x7f }) {
		return ""
	}
	return s
}

// kernelPortRange 内核 port_range 的写法:"8000:8100"。
func kernelPortRange(r portRange) string {
	return fmt.Sprintf("%d:%d", r.lo, r.hi)
}

// suffixMatch 内核 domain_suffix 的语义:"example.com" 命中它自己与全部子域名;".example.com" 只命中子域名。
func suffixMatch(domain, suffix string) bool {
	if strings.HasPrefix(suffix, ".") {
		return strings.HasSuffix(domain, suffix)
	}
	return domain == suffix || strings.HasSuffix(domain, "."+suffix)
}

// normalizeMAC 把 MAC 换成内核比较用的小写冒号写法;只接受 6 字节的以太网地址。
func normalizeMAC(s string) (string, bool) {
	hw, err := net.ParseMAC(strings.TrimSpace(s))
	if err != nil || len(hw) != 6 {
		return "", false
	}
	return hw.String(), true
}

// validHostnamePattern 主机名或带 * 通配的主机名:字母、数字、. - _ 与 *。
func validHostnamePattern(s string) bool {
	if s == "" || len(s) > 253 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.' || c == '*') {
			return false
		}
	}
	return true
}

// globMatch 主机名通配:* 匹配任意一串字符,不区分大小写。pattern 已经过 validHostnamePattern。
func globMatch(pattern, s string) bool {
	ok, err := path.Match(strings.ToLower(pattern), strings.ToLower(s))
	return err == nil && ok
}

// expandHostnames 把终端策略的主机名换算成内核 source_hostname 用的精确名。内核只做精确比较,
// 所以:带 * 的写法按 hosts(DHCP 租约里的主机名)展开成命中的名字;不带 * 的写法保留原样,
// 另外加上与它仅大小写不同的租约主机名。结果去重、保持先后顺序。
func expandHostnames(patterns, hosts []string) []string {
	var out []string
	add := func(h string) {
		if !slices.Contains(out, h) {
			out = append(out, h)
		}
	}
	for _, p := range patterns {
		if strings.Contains(p, "*") {
			for _, h := range hosts {
				if globMatch(p, h) {
					add(h)
				}
			}
			continue
		}
		add(p)
		for _, h := range hosts {
			if strings.EqualFold(h, p) {
				add(h)
			}
		}
	}
	return out
}
