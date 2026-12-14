package kconfig

import (
	"bytes"
	"context"
	stdjson "encoding/json"
	"fmt"
	"slices"

	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing/common/json"

	"wayfinder/internal/model"
)

// Config 生成中的内核配置。Options 直接用上游 option 类型;扩展字段经 Extend 登记。
type Config struct {
	Options option.Options
	ext     []Extension
}

// New 返回空配置。
func New() *Config {
	return &Config{}
}

// TargetKind 扩展字段所在对象的种类。
type TargetKind string

const (
	TargetRoot      TargetKind = "root"       // 顶层对象
	TargetInbound   TargetKind = "inbound"    // inbounds[] 里标签为 Tag 的对象
	TargetOutbound  TargetKind = "outbound"   // outbounds[] 里标签为 Tag 的对象
	TargetEndpoint  TargetKind = "endpoint"   // endpoints[] 里标签为 Tag 的对象
	TargetDNSServer TargetKind = "dns_server" // dns.servers[] 里标签为 Tag 的对象
)

// Extension 一个内核扩展字段:上游 option 类型里没有、需要内核具备 Capability 才能识别的字段。
// 例:urltest 组的可接受状态码 → {Capability: expected_status, Kind: outbound, Tag: "自动选择",
// Path: ["expected_status"], Value: "200-299"}。
type Extension struct {
	Capability model.KernelCapability
	Kind       TargetKind
	// Tag 目标对象的标签;Kind 为 root 时为空。
	Tag string
	// Path 目标对象内的键路径,中间层不存在时自动建对象。
	Path  []string
	Value any
}

// Extend 登记扩展字段。调用方应先确认 Input.Has(e.Capability);Marshal 不再按能力过滤。
func (c *Config) Extend(e Extension) {
	c.ext = append(c.ext, e)
}

// Extensions 返回已登记的扩展字段(副本)。
func (c *Config) Extensions() []Extension {
	return slices.Clone(c.ext)
}

// Marshal 输出内核可直接加载的 JSON:先按上游类型编码(需要 context 以处理按类型区分的选项),
// 再合并扩展字段,最后以排序后的键、两空格缩进输出,保证同样的输入得到逐字节相同的结果。
func Marshal(ctx context.Context, c *Config) ([]byte, error) {
	raw, err := json.MarshalContext(ctx, &c.Options)
	if err != nil {
		return nil, fmt.Errorf("kconfig: encode options: %w", err)
	}
	dec := stdjson.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var doc map[string]any
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("kconfig: normalize: %w", err)
	}
	for _, e := range c.ext {
		if err := applyExtension(doc, e); err != nil {
			return nil, err
		}
	}
	var out bytes.Buffer
	enc := stdjson.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(doc); err != nil {
		return nil, fmt.Errorf("kconfig: encode: %w", err)
	}
	return out.Bytes(), nil
}

func applyExtension(doc map[string]any, e Extension) error {
	if len(e.Path) == 0 {
		return fmt.Errorf("kconfig: extension for %s %q has empty path", e.Kind, e.Tag)
	}
	var target map[string]any
	switch e.Kind {
	case TargetRoot:
		target = doc
	case TargetInbound:
		target = findTagged(doc["inbounds"], e.Tag)
	case TargetOutbound:
		target = findTagged(doc["outbounds"], e.Tag)
	case TargetEndpoint:
		target = findTagged(doc["endpoints"], e.Tag)
	case TargetDNSServer:
		if dns, ok := doc["dns"].(map[string]any); ok {
			target = findTagged(dns["servers"], e.Tag)
		}
	default:
		return fmt.Errorf("kconfig: unknown extension target %q", e.Kind)
	}
	if target == nil {
		return fmt.Errorf("kconfig: extension target %s %q not found", e.Kind, e.Tag)
	}
	for _, key := range e.Path[:len(e.Path)-1] {
		next, ok := target[key].(map[string]any)
		if !ok {
			next = map[string]any{}
			target[key] = next
		}
		target = next
	}
	target[e.Path[len(e.Path)-1]] = e.Value
	return nil
}

func findTagged(list any, tag string) map[string]any {
	items, _ := list.([]any)
	for _, it := range items {
		if m, ok := it.(map[string]any); ok && m["tag"] == tag {
			return m
		}
	}
	return nil
}
