package dns

import (
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"strings"

	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/option"

	"wayfinder/internal/routing"
)

// 本地域名与私有地址反查(见 doc.go「本地域名与私有地址反查」):DNS 劫持开着时终端发给 dnsmasq 的查询也被内核
// 拿走,本地主机名(DHCP 主机名、dnsmasq 的本地域、/etc/hosts)与私有地址的反查只有路由器自己的 DNS 答得出,
// 所以这两类查询交给路由器自己的 DNS(dnsmasq,127.0.0.1:53),其余查询照旧由内核回答。不改 dnsmasq 的配置。

// tagDNSLAN 路由器自己的 DNS。标签在保留前缀 dns- 下,不会与节点、组、链的名字相撞。
const tagDNSLAN = "dns-lan"

// lanDNSServer / lanDNSPort 路由器自己的 DNS 的地址。
const (
	lanDNSServer = "127.0.0.1"
	lanDNSPort   = 53
)

// defaultLANDomain dnsmasq 的本地域在 OpenWrt 上的缺省值(读不到 /etc/config/dhcp 时用)。
const defaultLANDomain = "lan"

// dhcpConfigPath OpenWrt 的 dnsmasq 设置(UCI 文本),只读;测试里换成临时文件。
var dhcpConfigPath = "/etc/config/dhcp"

// lanZones 交给路由器自己的 DNS 回答的域名后缀;测试可替换。
var lanZones = readLANZones

// privateReverseZones 私有地址的反查区:IPv4 的 RFC 1918 私有段与链路本地段,IPv6 的本地唯一地址 fd00::/8 与
// 链路本地段 fe80::/10。都在 dnsmasq bogus-priv 自己回答的范围里(RFC 6303 的列表),不会被转给上游。
var privateReverseZones = func() []string {
	out := []string{"10.in-addr.arpa"}
	for i := 16; i <= 31; i++ {
		out = append(out, fmt.Sprintf("%d.172.in-addr.arpa", i))
	}
	return append(out, "168.192.in-addr.arpa", "254.169.in-addr.arpa",
		"d.f.ip6.arpa", "8.e.f.ip6.arpa", "9.e.f.ip6.arpa", "a.e.f.ip6.arpa", "b.e.f.ip6.arpa")
}()

// readLANZones 读 /etc/config/dhcp 里第一个 dnsmasq 段:本地域取 option domain(文件不存在或没有 dnsmasq 段时按
// OpenWrt 缺省的 lan;段里没写 domain 时不加);option boguspriv 为 0 时不加私有地址反查区:dnsmasq 会把它们转给上游,
// 经 DNS 劫持又回到内核,形成回环。文件读不出时记一条警告,按缺省处理。
func readLANZones() []string {
	domain, boguspriv := defaultLANDomain, true
	b, err := os.ReadFile(dhcpConfigPath)
	switch {
	case err == nil:
		if d, bp, ok := dnsmasqOptions(string(b)); ok {
			domain, boguspriv = d, bp
		}
	case !errors.Is(err, fs.ErrNotExist):
		slog.Warn("dns: dnsmasq settings unreadable, assuming the OpenWrt defaults", "file", dhcpConfigPath, "err", err)
	}
	var out []string
	if d, ok := routing.NormalizeDomain(domain); ok {
		out = append(out, d)
	}
	if boguspriv {
		out = append(out, privateReverseZones...)
	}
	return out
}

// dnsmasqOptions 从 UCI 文本里取第一个 config dnsmasq 段的 domain 与 boguspriv(段里没写 boguspriv 时按 OpenWrt 缺省
// 的开);没有 dnsmasq 段时 ok 为 false。
func dnsmasqOptions(text string) (domain string, boguspriv, ok bool) {
	boguspriv = true
	for _, line := range strings.Split(text, "\n") {
		f := strings.Fields(line)
		if len(f) == 0 || strings.HasPrefix(f[0], "#") {
			continue
		}
		switch f[0] {
		case "config":
			if ok {
				return domain, boguspriv, true // 只看第一个 dnsmasq 段
			}
			ok = len(f) > 1 && uciValue(f[1]) == "dnsmasq"
		case "option":
			if !ok || len(f) < 3 {
				continue
			}
			v := uciValue(strings.Join(f[2:], " "))
			switch f[1] {
			case "domain":
				domain = v
			case "boguspriv":
				boguspriv = v != "0"
			}
		}
	}
	return domain, boguspriv, ok
}

// uciValue 去掉 UCI 取值两边的引号。
func uciValue(s string) string {
	if len(s) >= 2 && (s[0] == '\'' || s[0] == '"') && s[len(s)-1] == s[0] {
		return s[1 : len(s)-1]
	}
	return s
}

// lanStep 本地域名与私有地址反查的落点;没有要交出去的后缀,或内核的 DNS 入站就在 127.0.0.1:53(这台服务器会指回
// 内核自己,形成回环)时返回 false。
func lanStep(dnsInboundPort int) (resolveStep, bool) {
	if dnsInboundPort == lanDNSPort {
		return resolveStep{}, false
	}
	zones := lanZones()
	if len(zones) == 0 {
		return resolveStep{}, false
	}
	return resolveStep{match: matchSet{suffixes: zones}, lan: true}, true
}

// lanServerOptions 路由器自己的 DNS:UDP 127.0.0.1:53,不经出站。
func lanServerOptions() option.DNSServerOptions {
	return option.DNSServerOptions{Type: C.DNSTypeUDP, Tag: tagDNSLAN, Options: option.RemoteDNSServerOptions{
		DNSServerAddressOptions: option.DNSServerAddressOptions{Server: lanDNSServer, ServerPort: lanDNSPort},
	}}
}
