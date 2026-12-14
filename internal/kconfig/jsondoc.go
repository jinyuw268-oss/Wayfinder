package kconfig

import (
	"bytes"
	stdjson "encoding/json"
	"errors"
	"io"
	"maps"
	"net/netip"
	"slices"
)

// 本文件:整体校验、去敏、热替换规划在编码后的配置 JSON 上共用的小工具。数字一律保持原文(json.Number)。

// decodeJSON 读取一个 JSON 对象。
func decodeJSON(raw []byte) (map[string]any, error) {
	v, err := decodeValue(raw)
	if err != nil {
		return nil, err
	}
	doc, ok := v.(map[string]any)
	if !ok {
		return nil, errors.New("kconfig: config is not a JSON object")
	}
	return doc, nil
}

// decodeValue 读取恰好一个 JSON 值,其后只允许空白。
func decodeValue(raw []byte) (any, error) {
	dec := stdjson.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("kconfig: unexpected data after the JSON value")
	}
	return v, nil
}

// encodeJSON 与 Marshal 的输出格式相同:键排序、两空格缩进、不转义 HTML。
func encodeJSON(doc map[string]any) ([]byte, error) {
	var out bytes.Buffer
	enc := stdjson.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(doc); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func objectAt(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

func objectsAt(v any) []map[string]any {
	list, _ := v.([]any)
	out := make([]map[string]any, 0, len(list))
	for _, it := range list {
		if m, ok := it.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

func stringAt(v any) string {
	s, _ := v.(string)
	return s
}

// stringsAt 取字符串或字符串数组:上游的 Listable 只有一项时编码成单个字符串。
func stringsAt(v any) []string {
	switch x := v.(type) {
	case string:
		return []string{x}
	case []any:
		out := make([]string, 0, len(x))
		for _, it := range x {
			if s, ok := it.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

func sortedKeys(m map[string]any) []string {
	return slices.Sorted(maps.Keys(m))
}

// isIPLiteral 报告 s 是否直接写的 IP 地址(不是域名)。
func isIPLiteral(s string) bool {
	_, err := netip.ParseAddr(s)
	return err == nil
}
