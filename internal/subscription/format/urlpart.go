package format

import (
	"encoding/base64"
	"net"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"
)

// 节点链接的宽松拆分。分享链接常有不规范的写法(名字里的空格与中文、密码里的特殊字符、
// 不合法的百分号序列),标准库 net/url 会整条拒绝,且它的错误信息带链接原文,所以这里自己拆。

// linkParts scheme://[userinfo@]host[:port][/path][?query][#name] 拆开后的各部分。
type linkParts struct {
	scheme  string
	rawUser string // 未解码的 userinfo
	hasUser bool
	host    string // 已解码,不带方括号
	port    string // 端口原文(hysteria2 可能是 "443,20000-30000")
	path    string // 未解码
	query   params
	name    string // 已解码、去掉两端空白的 #片段
}

// user 解码后的整个 userinfo。
func (lp linkParts) user() string { return unescape(lp.rawUser, false) }

// userPass 按第一个 ':' 拆开 userinfo 再分别解码(用户名里编码过的 ':' 不会被拆开)。
func (lp linkParts) userPass() (user, pass string, hasPass bool) {
	u, p, ok := strings.Cut(lp.rawUser, ":")
	return unescape(u, false), unescape(p, false), ok
}

// params 链接参数:键为小写,值已解码;同名参数取第一个。
type params map[string]string

// get 依次取第一个非空的参数值。
func (p params) get(keys ...string) string {
	for _, k := range keys {
		if v := p[k]; v != "" {
			return v
		}
	}
	return ""
}

// flag 参数是否为真(1 / true / yes / on)。
func (p params) flag(keys ...string) bool { return truthy(p.get(keys...)) }

// any 是否出现了其中任一参数(值可以为空)。
func (p params) any(keys ...string) bool {
	for _, k := range keys {
		if _, ok := p[k]; ok {
			return true
		}
	}
	return false
}

func truthy(s string) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

var errBadLink = reason("链接格式有误")

// linkScheme 取行首的 scheme(小写);行首不是 "scheme://" 时返回 false。
func linkScheme(line string) (string, bool) {
	i := strings.Index(line, "://")
	if i <= 0 || i > 32 {
		return "", false
	}
	for j := 0; j < i; j++ {
		c := line[j]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z':
		case j > 0 && (c >= '0' && c <= '9' || c == '+' || c == '.' || c == '-'):
		default:
			return "", false
		}
	}
	return strings.ToLower(line[:i]), true
}

// splitLink 拆分一条节点链接。只在结构上拆开,不判断协议细节。
func splitLink(s string) (linkParts, error) {
	var lp linkParts
	scheme, ok := linkScheme(s)
	if !ok {
		return lp, errBadLink
	}
	lp.scheme = scheme
	rest := s[len(scheme)+3:]
	rest, lp.name = cutName(rest)
	rest, lp.query = cutQuery(rest)
	// 与标准网址一致:主机部分到第一个 '/' 为止,其中最后一个 '@' 之前是 userinfo(密码里的 '@' 不必编码)。
	// 主机部分没有 '@' 而路径里有时,多半是密码里的 '/' 没编码,改按最后一个 '@' 划分。
	authority, path := rest, ""
	if j := strings.IndexByte(rest, '/'); j >= 0 {
		authority, path = rest[:j], rest[j:]
		if strings.IndexByte(authority, '@') < 0 && strings.IndexByte(path, '@') >= 0 {
			k := strings.LastIndexByte(rest, '@')
			authority, path = rest, ""
			if m := strings.IndexByte(rest[k:], '/'); m >= 0 {
				authority, path = rest[:k+m], rest[k+m:]
			}
		}
	}
	if j := strings.LastIndexByte(authority, '@'); j >= 0 {
		lp.rawUser, lp.hasUser = authority[:j], true
		authority = authority[j+1:]
	}
	lp.path = path
	host, port, err := splitHostPort(authority)
	if err != nil {
		return lp, err
	}
	lp.host, lp.port = host, port
	return lp, nil
}

// cutName 去掉并返回 #片段(已解码、去两端空白)。
func cutName(s string) (string, string) {
	j := strings.IndexByte(s, '#')
	if j < 0 {
		return s, ""
	}
	return s[:j], cleanName(unescape(s[j+1:], false))
}

// cutQuery 去掉并返回 ?参数。
func cutQuery(s string) (string, params) {
	j := strings.IndexByte(s, '?')
	if j < 0 {
		return s, params{}
	}
	return s[:j], parseQuery(s[j+1:])
}

// splitHostPort 拆 host[:port];IPv6 必须带方括号。
func splitHostPort(hp string) (host, port string, err error) {
	if strings.HasPrefix(hp, "[") {
		end := strings.IndexByte(hp, ']')
		if end < 0 {
			return "", "", errBadLink
		}
		host, rest := hp[1:end], hp[end+1:]
		if rest == "" {
			return unescape(host, false), "", nil
		}
		if rest[0] != ':' {
			return "", "", errBadLink
		}
		return unescape(host, false), rest[1:], nil
	}
	if strings.Count(hp, ":") > 1 {
		return "", "", errBadLink
	}
	host, port, _ = strings.Cut(hp, ":")
	return unescape(host, false), port, nil
}

// parseQuery 读 a=b&c=d;'+' 按空格处理,不合法的百分号序列原样保留。
func parseQuery(raw string) params {
	p := params{}
	for raw != "" {
		var part string
		part, raw, _ = strings.Cut(raw, "&")
		if part == "" {
			continue
		}
		k, v, _ := strings.Cut(part, "=")
		k = strings.ToLower(strings.TrimSpace(unescape(k, true)))
		if _, dup := p[k]; dup || k == "" {
			continue
		}
		p[k] = unescape(v, true)
	}
	return p
}

func ishex(c byte) bool {
	return '0' <= c && c <= '9' || 'a' <= c && c <= 'f' || 'A' <= c && c <= 'F'
}

func unhex(c byte) byte {
	switch {
	case '0' <= c && c <= '9':
		return c - '0'
	case 'a' <= c && c <= 'f':
		return c - 'a' + 10
	default:
		return c - 'A' + 10
	}
}

// unescape 宽松的百分号解码;plusSpace 为真时 '+' 视为空格(查询参数)。结果保证是合法 UTF-8。
func unescape(s string, plusSpace bool) string {
	if strings.IndexByte(s, '%') < 0 && !(plusSpace && strings.IndexByte(s, '+') >= 0) {
		return strings.ToValidUTF8(s, "\uFFFD")
	}
	b := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '%' && i+2 < len(s) && ishex(s[i+1]) && ishex(s[i+2]):
			b = append(b, unhex(s[i+1])<<4|unhex(s[i+2]))
			i += 2
		case c == '+' && plusSpace:
			b = append(b, ' ')
		default:
			b = append(b, c)
		}
	}
	return strings.ToValidUTF8(string(b), "\uFFFD")
}

// escape 百分号编码链接的一个组成部分(userinfo、参数值、#名字):只留 A-Z a-z 0-9 - _ . ~。
func escape(s string) string {
	return strings.ReplaceAll(url.QueryEscape(s), "+", "%20")
}

// queryBuilder 按调用顺序拼参数,保证输出确定;空值不写。
type queryBuilder struct{ b strings.Builder }

func (q *queryBuilder) add(k, v string) {
	if v == "" {
		return
	}
	if q.b.Len() > 0 {
		q.b.WriteByte('&')
	}
	q.b.WriteString(k)
	q.b.WriteByte('=')
	q.b.WriteString(escape(v))
}

func (q *queryBuilder) flag(k string, on bool) {
	if on {
		q.add(k, "1")
	}
}

func (q *queryBuilder) String() string { return q.b.String() }

// hostPort 写成链接里的 host:port(IPv6 加方括号)。
func hostPort(host string, port uint16) string {
	return net.JoinHostPort(host, strconv.Itoa(int(port)))
}

// parsePort 读 1–65535 的端口。
func parsePort(s string) (uint16, bool) {
	s = strings.TrimSpace(s)
	if s == "" || len(s) > 5 {
		return 0, false
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 1 || n > 65535 {
		return 0, false
	}
	return uint16(n), true
}

// portRange 端口区间(含两端)。
type portRange struct{ from, to uint16 }

// parsePortRanges 读 "443,20000-30000" 形式的端口列表(分隔符 ',' 或 '/',区间用 '-' 或 ':')。
func parsePortRanges(s string) ([]portRange, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, false
	}
	var out []portRange
	for _, part := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == '/' }) {
		part = strings.TrimSpace(part)
		a, b, isRange := strings.Cut(part, "-")
		if !isRange {
			a, b, isRange = strings.Cut(part, ":")
		}
		from, ok := parsePort(a)
		if !ok {
			return nil, false
		}
		to := from
		if isRange {
			if to, ok = parsePort(b); !ok || to < from {
				return nil, false
			}
		}
		out = append(out, portRange{from, to})
	}
	return out, len(out) > 0
}

// kernelPorts 写成内核 server_ports 的 "from:to" 形式。
func kernelPorts(rs []portRange) []string {
	out := make([]string, len(rs))
	for i, r := range rs {
		out[i] = strconv.Itoa(int(r.from)) + ":" + strconv.Itoa(int(r.to))
	}
	return out
}

// fromKernelPorts 读内核 server_ports;格式不对返回 false。
func fromKernelPorts(list []string) ([]portRange, bool) {
	out := make([]portRange, 0, len(list))
	for _, s := range list {
		a, b, ok := strings.Cut(strings.TrimSpace(s), ":")
		if !ok {
			return nil, false
		}
		from, ok1 := parsePort(a)
		to, ok2 := parsePort(b)
		if !ok1 || !ok2 || to < from {
			return nil, false
		}
		out = append(out, portRange{from, to})
	}
	return out, true
}

// portList 写成 "443,20000-30000"(链接的 mport 与 Clash 的 ports)。
func portList(rs []portRange) string {
	parts := make([]string, len(rs))
	for i, r := range rs {
		if r.from == r.to {
			parts[i] = strconv.Itoa(int(r.from))
		} else {
			parts[i] = strconv.Itoa(int(r.from)) + "-" + strconv.Itoa(int(r.to))
		}
	}
	return strings.Join(parts, ",")
}

func isBase64Char(c byte) bool {
	return 'A' <= c && c <= 'Z' || 'a' <= c && c <= 'z' || '0' <= c && c <= '9' ||
		c == '+' || c == '/' || c == '-' || c == '_' || c == '='
}

// decodeBase64Bytes 宽松的 base64 解码:标准或 URL 安全字母表、可无填充、可含空白;两种字母表混用视为失败。
func decodeBase64Bytes(s string) ([]byte, bool) {
	compact := make([]byte, 0, len(s))
	urlSafe, std := false, false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			continue
		case !isBase64Char(c):
			return nil, false
		case c == '-' || c == '_':
			urlSafe = true
		case c == '+' || c == '/':
			std = true
		}
		compact = append(compact, c)
	}
	for len(compact) > 0 && compact[len(compact)-1] == '=' {
		compact = compact[:len(compact)-1]
	}
	if len(compact) == 0 || urlSafe && std {
		return nil, false
	}
	enc := base64.RawStdEncoding
	if urlSafe {
		enc = base64.RawURLEncoding
	}
	out := make([]byte, enc.DecodedLen(len(compact)))
	n, err := enc.Decode(out, compact)
	if err != nil {
		return nil, false
	}
	return out[:n], true
}

// decodeBase64Text 解码为文本;结果不是合法 UTF-8 时视为失败。
func decodeBase64Text(s string) (string, bool) {
	b, ok := decodeBase64Bytes(s)
	if !ok || !utf8.Valid(b) {
		return "", false
	}
	return string(b), true
}
