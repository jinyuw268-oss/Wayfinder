package backup

import (
	"strings"
	"unicode"

	"wayfinder/internal/settings"
)

// 内核按邻居表与 DHCP 租约识别终端时每条连接记一行(上游 sing-box v1.14.1 的 route/route.go):租约里查到主机名时
// 写成下面两种之一,同时查到 MAC 的带 MAC;没查到主机名时只有「found neighbor: <MAC>」,MAC 由 maskMACs 换掉。
//
//	found neighbor: <MAC>, hostname: <主机名>
//	found neighbor hostname: <主机名>
const (
	neighborLead     = "found neighbor"
	neighborMACLead  = ": "           // 第一种:「found neighbor」之后先是它,再是 MAC
	neighborMACName  = ", hostname: " // 第一种:MAC 之后、主机名之前
	neighborNameLead = " hostname: "  // 第二种:「found neighbor」之后、主机名之前
)

// maskNeighborHostnames 把 s 里内核这两种写法中的主机名换成 settings.Redacted,前后的文字保留。自由文本里不保留
// 终端的主机名,不论它是否配在终端策略里:主机名和 MAC 一样认得出设备,kernelConfig 段与配置预览也抹去
// source_hostname。主机名从「hostname: 」之后起,到第一个空白字符(或文本末尾)为止:
//   - 内核把主机名写在这一行的最后;面板把内核输出的最后几行连成启动失败的原因时用「 | 」隔开;
//   - 主机名是 DHCP 租约文件里按空白分开的一列:面板生成的配置只给 /tmp/dhcp.leases(见 internal/routing),
//     上游按 dnsmasq / odhcpd 的写法用 strings.Fields 读它,读出的主机名不含空白。
//
// 字样与上游的写法逐字相同才算(区分大小写);MAC 那一段不核对写法,只要不含空白与逗号。别处的 hostname 字样
// (设置的键名、规则说明、别的日志)不动。
func maskNeighborHostnames(s string) string {
	var b strings.Builder
	changed := false
	done := 0 // s[:done] 已写进 b
	for i := 0; ; {
		k := strings.Index(s[i:], neighborLead)
		if k < 0 {
			break
		}
		i += k + len(neighborLead)
		start := neighborNameAt(s, i)
		if start < 0 {
			continue
		}
		end := len(s)
		if n := strings.IndexFunc(s[start:], unicode.IsSpace); n >= 0 {
			end = start + n
		}
		if end == start {
			continue
		}
		b.WriteString(s[done:start])
		b.WriteString(settings.Redacted)
		i, done, changed = end, end, true
	}
	if !changed {
		return s
	}
	b.WriteString(s[done:])
	return b.String()
}

// neighborNameAt s[i:] 紧接在「found neighbor」之后:是带主机名的那两种写法时返回主机名的起点,否则返回 -1。
func neighborNameAt(s string, i int) int {
	if strings.HasPrefix(s[i:], neighborNameLead) {
		return i + len(neighborNameLead)
	}
	if !strings.HasPrefix(s[i:], neighborMACLead) {
		return -1
	}
	j := i + len(neighborMACLead)
	n := strings.IndexFunc(s[j:], func(r rune) bool { return r == ',' || unicode.IsSpace(r) })
	if n < 0 || !strings.HasPrefix(s[j+n:], neighborMACName) {
		return -1
	}
	return j + n + len(neighborMACName)
}
