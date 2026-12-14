package backup

import (
	"net/netip"
	"strings"

	"wayfinder/internal/kconfig"
	"wayfinder/internal/settings"
)

// cgnat 运营商级 NAT 的共享地址段(RFC 6598):不是公网地址,旁路由的上级网络常用它,排查要用。
var cgnat = netip.MustParsePrefix("100.64.0.0/10")

// minFakeIPBits 当作 FakeIP 地址段保留时的最短前缀长度。DNS 设置的校验不接受更短的段,生成配置时也会拒绝;
// 更短的只会是没有生效的取值(如恢复备份时带进来、还没下发成功的),不能因此放过大片公网地址。
const minFakeIPBits = 8

// publicIPMasker 自由文本里 IP 地址的抹法:IPv4 与 IPv6 地址(带方括号、带端口、IPv4 映射的写法都算)以及反查名
// 换算出的地址,是公网地址或在地址表 addrs 里的,换成 settings.Redacted,方括号、端口与前后的文字保留。节点域名经
// DNS 查询得到的地址不在地址表里(地址表只收订阅与节点里写的地址),内核日志的应答与拨号记录里却有,靠这一步抹掉。
// 地址表里的地址按规范写法已由 kconfig.AddressTable.MaskText 换掉;它找不到的写法(没压缩的 IPv6、IPv4 映射)
// 与反查名在这一步换,私有地址也换。
//
// 下列地址不算公网,不在地址表里时原样保留(排查要用):私有网段(10.0.0.0/8、172.16.0.0/12、192.168.0.0/16 与
// IPv6 唯一本地地址 fc00::/7)、回环、链路本地、组播、未指定地址与广播地址、CGNAT(100.64.0.0/10),以及生效中的
// FakeIP 地址段(doc 里 FakeIP 开着时的 inet4Range / inet6Range;前缀短于 minFakeIPBits 的不算)。doc 为 nil 时
// 没有 FakeIP 段。另外保留 kept 里的地址:诊断导出 settings 段原样给出的 DNS 服务器 IP(见 dnsServerIPs),那一段
// 本来就给出它们,日志里再打码没有保密作用,只会看不出是哪个上游超时。
// 怎样在文字里认出地址见 maskIPs。
func publicIPMasker(doc *settings.Document, kept []netip.Addr, addrs kconfig.AddressTable) func(string) string {
	var fake []netip.Prefix
	if doc != nil && doc.DNS.FakeIP.Enabled {
		for _, r := range []string{doc.DNS.FakeIP.Inet4Range, doc.DNS.FakeIP.Inet6Range} {
			if p, err := netip.ParsePrefix(strings.TrimSpace(r)); err == nil && p.Bits() >= minFakeIPBits {
				fake = append(fake, p.Masked())
			}
		}
	}
	keepSet := make(map[netip.Addr]bool, len(kept))
	for _, a := range kept {
		keepSet[a.Unmap()] = true
	}
	keep := func(a netip.Addr) bool {
		a = a.Unmap()
		if addrs.HasIP(a) {
			return false
		}
		if !a.IsGlobalUnicast() || a.IsPrivate() || cgnat.Contains(a) || keepSet[a] {
			return true
		}
		for _, p := range fake {
			if p.Contains(a) {
				return true
			}
		}
		return false
	}
	return func(s string) string { return maskIPs(s, keep) }
}

// dnsServerIPs 诊断导出 settings 段给出的 DNS 服务器(代理、直连与节点专用)里用 IP 写的地址(写法见 dnsServerIP)。
// red 是 settings 段去敏后的设置(redactedSettings 的结果):与节点或订阅地址相同、被地址表换掉的地址在其中已是
// 占位值,不算,日志里也照样打码。red 为 nil(settings 段取不到)时返回 nil。
func dnsServerIPs(red *settings.Document) []netip.Addr {
	if red == nil {
		return nil
	}
	var out []netip.Addr
	for _, list := range [][]settings.DNSServer{red.DNS.ProxyServers, red.DNS.DirectServers, red.DNS.NodeServers} {
		for _, s := range list {
			if a, ok := dnsServerIP(s.Address); ok {
				out = append(out, a)
			}
		}
	}
	return out
}

// dnsServerIP 一个 DNS 服务器地址(settings.DNSServer 的写法)里用 IP 写的主机:裸写的「223.5.5.5」「223.5.5.5:53」
// 「2400:3200::1」「[2400:3200::1]:53」,以及带前缀的「tls://1.1.1.1:853」「https://[2606:4700:4700::1111]/dns-query」
// 等(前缀之后、路径之前的部分)。用域名写的、dhcp://、local 与读不出的返回 false。
func dnsServerIP(addr string) (netip.Addr, bool) {
	host := addr
	if _, rest, ok := strings.Cut(addr, "://"); ok {
		host = rest
		if i := strings.IndexAny(host, "/?#"); i >= 0 {
			host = host[:i]
		}
	}
	if a, err := netip.ParseAddr(host); err == nil {
		return a.Unmap(), true
	}
	if ap, err := netip.ParseAddrPort(host); err == nil {
		return ap.Addr().Unmap(), true
	}
	if h, ok := strings.CutPrefix(host, "["); ok {
		if h, ok := strings.CutSuffix(h, "]"); ok {
			if a, err := netip.ParseAddr(h); err == nil {
				return a.Unmap(), true
			}
		}
	}
	return netip.Addr{}, false
}

// maskIPs 把 s 里 keep 不保留的 IP 地址换成 settings.Redacted。IP 字面量只由十六进制数字、点与冒号组成:逐段取
// 这样的连续字符,在段里找地址(找法见 findIP),找到且不保留的换掉。反查名按换算出的地址判断,要换时换掉的仍是
// 写出来的那几段:IPv4 反查名(见 reverseName)的前四段是倒着写的,按倒过来的地址判断,成为「******.in-addr.arpa」;
// IPv6 反查名(见 ip6Labels)末尾的 32 段半字节换算成地址(见 reverse6),成为「******.ip6.arpa」。不足 32 段的
// IPv6 网段反查原样,哪怕其中几段读起来像 IPv4 地址。
func maskIPs(s string, keep func(netip.Addr) bool) string {
	var b strings.Builder
	changed := false
	done := 0 // s[:done] 已写进 b
	replace := func(from, to int) {
		b.WriteString(s[done:from])
		b.WriteString(settings.Redacted)
		done, changed = to, true
	}
	for i := 0; i < len(s); {
		if !ipByte(s[i]) {
			i++
			continue
		}
		j := i + 1
		for j < len(s) && ipByte(s[j]) {
			j++
		}
		switch n := ip6Labels(s, i, j); {
		case n >= 32:
			if from := j - 64; !keep(reverse6(s[from:j])) {
				replace(from, j-1)
			}
		case n > 0:
			// 不足 32 段的 IPv6 网段反查,原样
		default:
			if from, to, a, ok := findIP(s, i, j); ok {
				if a.Is4() && reverseName(s, to) {
					a = reverse4(a)
				}
				if !keep(a) {
					replace(from, to)
				}
			}
		}
		i = j
	}
	if !changed {
		return s
	}
	b.WriteString(s[done:])
	return b.String()
}

// findIP 在 s[i:j](一段十六进制数字、点与冒号)里找 IP 字面量,返回它在 s 里的起止位置与地址:
//   - 段前紧挨着字母或下划线时(如 go1.2.3.4,或 remote:203.0.113.5 里取到的 e:203.0.113.5),段的开头是名字的
//     一部分,不从头找;
//   - 从头找不到(或不从头找)时,再从段里第一个单独的冒号(不是 IPv6 的 ::)之后找一次,如 add:203.0.113.5。
//
// 每次怎样找见 ipAt。
func findIP(s string, i, j int) (int, int, netip.Addr, bool) {
	if i == 0 || !wordByte(s[i-1]) {
		if from, to, a, ok := ipAt(s, i, j); ok {
			return from, to, a, true
		}
	}
	if k := strings.IndexByte(s[i:j], ':'); k >= 0 && (i+k+1 >= j || s[i+k+1] != ':') {
		return ipAt(s, i+k+1, j)
	}
	return 0, 0, netip.Addr{}, false
}

// ipAt 从 s[from] 起、到 s[to] 为止找 IP 字面量。先跳过开头的点(如省略号 ...203.0.113.5),然后依次看:整段是地址;
// 去掉末尾的点与冒号(句末、「地址: 原因」)后是地址;第一个冒号之前是 IPv4 地址(「IPv4:端口」)。整段是地址时,
// 段后紧挨着字母或下划线就不算(如 1.2.3.4ms,是别的名字)。开头单独的冒号由 findIP 跳过。
func ipAt(s string, from, to int) (int, int, netip.Addr, bool) {
	for from < to && s[from] == '.' {
		from++
	}
	if a, err := netip.ParseAddr(s[from:to]); err == nil {
		if to < len(s) && wordByte(s[to]) {
			return 0, 0, netip.Addr{}, false
		}
		return from, to, a, true
	}
	end := to
	for end > from && (s[end-1] == '.' || s[end-1] == ':') {
		end--
	}
	if end < to {
		if a, err := netip.ParseAddr(s[from:end]); err == nil {
			return from, end, a, true
		}
	}
	if k := strings.IndexByte(s[from:to], ':'); k > 0 {
		if a, err := netip.ParseAddr(s[from : from+k]); err == nil && a.Is4() {
			return from, from + k, a, true
		}
	}
	return 0, 0, netip.Addr{}, false
}

// reverseSuffix IPv4 反查名的后缀:地址 a.b.c.d 的 DNS 反查名写作「d.c.b.a.in-addr.arpa」。
const reverseSuffix = ".in-addr.arpa"

// reverseName 报告 s[to:] 是否是 IPv4 反查名的后缀(见 arpaSuffix),to 是前四段之后的位置。
// 前四段由 findIP 找出;不足四段的网段反查(如 168.192.in-addr.arpa)找不出地址,原样留着。
func reverseName(s string, to int) bool { return arpaSuffix(s, to, reverseSuffix) }

// reverse4 把 IPv4 地址的四段倒过来:反查名「d.c.b.a.in-addr.arpa」的前四段按写出来的顺序读是 d.c.b.a,
// 它对应的地址是 a.b.c.d。a 须是 IPv4 地址。
func reverse4(a netip.Addr) netip.Addr {
	b := a.As4()
	return netip.AddrFrom4([4]byte{b[3], b[2], b[1], b[0]})
}

// ip6Suffix IPv6 反查名的后缀:地址的 32 个半字节从最低位起倒着写,各占一段,以点相连,再接「.ip6.arpa」。
// 取到的半字节那一段已含最后那个点,所以这里不带开头的点。
const ip6Suffix = "ip6.arpa"

// ip6Labels 看段 s[i:j] 是不是以 IPv6 反查名的半字节部分结尾:段后紧接着 ip6Suffix(规则见 arpaSuffix),段末是一串
// 「<一位十六进制数字>.」,每段只有一位。返回这串的段数,多于 32 段时按末尾 32 段换算地址。不足 32 段时这串须占满
// 整段(段首可以是一个冒号,如 addr:8.b.d.0.1.0.0.2.ip6.arpa),否则返回 0,由调用方按地址字面量找(如
// 2001:db8::5.ip6.arpa 里的 IPv6 地址)。
func ip6Labels(s string, i, j int) int {
	if !arpaSuffix(s, j, ip6Suffix) {
		return 0
	}
	n, p := 0, j
	for p-2 >= i && s[p-1] == '.' && hexByte(s[p-2]) && (p == 2 || !labelByte(s[p-3])) {
		n, p = n+1, p-2
	}
	if n < 32 && p != i && (p != i+1 || s[i] != ':') {
		return 0
	}
	return n
}

// reverse6 把 IPv6 反查名末尾的 32 段半字节换算成地址:r 是这 32 段(每段一位十六进制数字加一个点,共 64 个字符),
// 第 k 段是地址从低位数起的第 k 个半字节。
func reverse6(r string) netip.Addr {
	var b [16]byte
	for k := range 32 {
		v := hexVal(r[2*k])
		pos := 31 - k // 从高位数起的第几个半字节
		if pos%2 == 0 {
			v <<= 4
		}
		b[pos/2] |= v
	}
	return netip.AddrFrom16(b)
}

// arpaSuffix 报告 s[at:] 是否以反查名的后缀 suffix 开头(不分大小写),其后可有一个末尾的点,再往后不紧挨着字母、
// 数字、- 或 _(那是更长的名字,如 in-addr.arpa.example.com)。
func arpaSuffix(s string, at int, suffix string) bool {
	end := at + len(suffix)
	if end > len(s) || !strings.EqualFold(s[at:end], suffix) {
		return false
	}
	if end < len(s) && s[end] == '.' {
		end++
	}
	return end == len(s) || !labelByte(s[end])
}

// labelByte 报告 c 是否可能出现在域名的一段里:ASCII 字母、数字、- 与 _。
func labelByte(c byte) bool {
	return wordByte(c) || '0' <= c && c <= '9' || c == '-'
}

// ipByte 报告 c 是否可能出现在 IP 字面量里:十六进制数字、点与冒号。
func ipByte(c byte) bool { return hexByte(c) || c == '.' || c == ':' }

// hexVal 十六进制数字 c 的值;c 须是十六进制数字(见 hexByte)。
func hexVal(c byte) byte {
	switch {
	case c <= '9':
		return c - '0'
	case c >= 'a':
		return c - 'a' + 10
	default:
		return c - 'A' + 10
	}
}

// wordByte 报告 c 是否是 ASCII 字母或下划线:IP 字面量前后紧挨着它们时,是别的名字的一部分。
func wordByte(c byte) bool {
	return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || c == '_'
}
