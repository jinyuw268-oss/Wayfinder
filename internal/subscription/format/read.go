package format

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

// Read 返回的错误是给用户看的原因:不带包名前缀,也不写「无法识别」,调用方会在前面加「内容无法识别」。
var (
	errEmpty   = errors.New("订阅内容为空，没有节点")
	errUnknown = errors.New("不是节点链接列表、Clash / Mihomo YAML、内核 JSON 或 SIP008")
)

// read 是 Read 的实现:先规范文本(BOM、换行、首尾空白),整段 base64 先解码,再按内容开头分派。
func read(content []byte) (Result, error) {
	text := normalizeText(content)
	if text == "" {
		return Result{}, errEmpty
	}
	if dec, ok := decodeWholeBase64(text); ok {
		if t := normalizeText([]byte(dec)); t != "" {
			text = t
		}
	}
	switch {
	case text[0] == '{':
		return readJSON([]byte(text))
	case hasClashProxies(text):
		return readClash(text)
	default:
		return readURIList(text)
	}
}

// normalizeText 去 UTF-8 BOM,不合法的 UTF-8 换成替换符,CRLF / CR 换成 LF,去首尾空白。
func normalizeText(b []byte) string {
	b = bytes.TrimPrefix(b, []byte("\xEF\xBB\xBF"))
	s := string(b)
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "\uFFFD")
	}
	if strings.IndexByte(s, '\r') >= 0 {
		s = strings.ReplaceAll(s, "\r\n", "\n")
		s = strings.ReplaceAll(s, "\r", "\n")
	}
	return strings.TrimSpace(s)
}

// decodeWholeBase64 整段内容只由 base64 字母表与空白组成、且解码后是文本时返回解码结果。
func decodeWholeBase64(s string) (string, bool) {
	for i := 0; i < len(s); i++ {
		if c := s[i]; !isBase64Char(c) && c != ' ' && c != '\t' && c != '\n' {
			return "", false
		}
	}
	dec, ok := decodeBase64Text(s)
	if !ok {
		return "", false
	}
	for _, r := range dec {
		if r < ' ' && r != '\t' && r != '\n' && r != '\r' || r == '\uFFFD' {
			return "", false
		}
	}
	return dec, true
}

// hasClashProxies 是否有顶格的 proxies: 键。
func hasClashProxies(s string) bool {
	return strings.HasPrefix(s, "proxies:") || strings.Contains(s, "\nproxies:")
}

// readJSON 读 JSON 对象:outbounds / endpoints 为内核 JSON,servers 为 SIP008。
func readJSON(b []byte) (Result, error) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(b, &top); err != nil {
		var se *json.SyntaxError
		if errors.As(err, &se) {
			line := bytes.Count(b[:min(int(se.Offset), len(b))], []byte("\n")) + 1
			return Result{}, fmt.Errorf("内容是 JSON 但格式有误（第 %d 行附近）", line)
		}
		return Result{}, errors.New("内容是 JSON 但不是对象")
	}
	_, hasOut := top["outbounds"]
	_, hasEP := top["endpoints"]
	if hasOut || hasEP {
		return readKernel(top)
	}
	if raw, ok := top["servers"]; ok {
		return readSIP008(raw)
	}
	return Result{}, errors.New("JSON 内容里没有 outbounds / endpoints（内核配置）或 servers（SIP008）列表")
}
