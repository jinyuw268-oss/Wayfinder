package backup

import (
	"strings"

	"wayfinder/internal/settings"
)

// macLen MAC 地址字面量的字节数:6 组、每组 2 位十六进制,组间 5 个分隔符。
const macLen = 6*2 + 5

// maskMACs 把 s 里的 MAC 地址字面量换成 settings.Redacted,前后的文字保留。自由文本里不保留任何 MAC,不论它是否配在
// 终端策略里:排查用不到,终端策略的结构在 settings 段(MAC 逐项打码)。内核按 MAC 识别终端时每条连接都记一行
// 「router: found neighbor: 02:77:00:00:00:51」(用 net.HardwareAddr 写出:小写、冒号分隔),没配终端策略的终端也记。
// 怎样认出 MAC 见 macAt。
func maskMACs(s string) string {
	var b strings.Builder
	changed := false
	done := 0 // s[:done] 已写进 b
	for i := 0; i+macLen <= len(s); {
		if !macAt(s, i) {
			i++
			continue
		}
		b.WriteString(s[done:i])
		b.WriteString(settings.Redacted)
		i += macLen
		done, changed = i, true
	}
	if !changed {
		return s
	}
	b.WriteString(s[done:])
	return b.String()
}

// macAt 报告 s[i:i+macLen] 是否是 MAC 地址字面量:6 组、每组 2 位十六进制(不分大小写),组间是同一个分隔符
// (冒号或连字符)。是更长序列的一部分的不算:
//   - 前后紧挨着十六进制位(组更长);
//   - 前后再接一个同样的分隔符与十六进制位(组更多:7 组及以上的序列、EUI-64 写法、IPv6 地址),除非那几位十六进制
//     属于别的名字:前面的紧挨着字母、下划线或点(「mac:…」「192.0.2.50:…」),后面的紧挨着字母或下划线(「…:error」);
//   - 冒号写法前后紧挨着 ::(IPv6 地址的省略写法)。
//
// 分隔符另一侧不是十六进制位的照样算,如「地址: 原因」「键:地址」与「->」两边。点分写法(0277.0000.0051)与不带
// 分隔符的写法不认:内核与面板都不这样写出 MAC。
func macAt(s string, i int) bool {
	if i+macLen > len(s) {
		return false
	}
	sep := s[i+2]
	if sep != ':' && sep != '-' {
		return false
	}
	for k := i; k < i+macLen; k += 3 {
		if !hexByte(s[k]) || !hexByte(s[k+1]) || (k+2 < i+macLen && s[k+2] != sep) {
			return false
		}
	}
	return !macExtendsLeft(s, i, sep) && !macExtendsRight(s, i+macLen, sep)
}

// macExtendsLeft 报告从 s[i] 起的 MAC 字面量是否接着前面的序列(规则见 macAt)。
func macExtendsLeft(s string, i int, sep byte) bool {
	if i == 0 {
		return false
	}
	if hexByte(s[i-1]) {
		return true
	}
	if s[i-1] != sep {
		return false
	}
	k := i - 1 // 分隔符前紧挨着的十六进制位从 s[k] 起
	for k > 0 && hexByte(s[k-1]) {
		k--
	}
	if k == i-1 {
		return sep == ':' && k > 0 && s[k-1] == ':'
	}
	return k == 0 || !(wordByte(s[k-1]) || s[k-1] == '.')
}

// macExtendsRight 报告到 s[j] 为止的 MAC 字面量是否连着后面的序列(规则见 macAt)。
func macExtendsRight(s string, j int, sep byte) bool {
	if j == len(s) {
		return false
	}
	if hexByte(s[j]) {
		return true
	}
	if s[j] != sep {
		return false
	}
	k := j + 1 // 分隔符后紧挨着的十六进制位到 s[k] 为止
	for k < len(s) && hexByte(s[k]) {
		k++
	}
	if k == j+1 {
		return sep == ':' && k < len(s) && s[k] == ':'
	}
	return k == len(s) || !wordByte(s[k])
}

// hexByte 报告 c 是否是十六进制数字(不分大小写)。
func hexByte(c byte) bool {
	return '0' <= c && c <= '9' || 'a' <= c && c <= 'f' || 'A' <= c && c <= 'F'
}
