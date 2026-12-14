package format

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/sagernet/sing-box/option"
	singjson "github.com/sagernet/sing/common/json"

	"wayfinder/internal/model"
)

// Kind 识别出的内容格式。
type Kind string

const (
	KindURIList Kind = "uri"     // 节点链接列表(每行一条,可整体 base64 编码)
	KindClash   Kind = "clash"   // Clash / Mihomo YAML 的 proxies 列表
	KindSingBox Kind = "singbox" // 内核 JSON 的 outbounds / endpoints 列表
	KindSIP008  Kind = "sip008"  // SIP008 JSON 的 servers 列表
)

// Entry 一个可用的节点。
type Entry struct {
	// Name 节点在内容里的原始名;内容没给名字时由读取方生成("<协议> <服务器>:<端口>")。
	Name string
	Type model.NodeType
	// Options 上游 option 包里该类型的选项指针(如 *option.ShadowsocksOutboundOptions;
	// WireGuard 为 *option.WireGuardEndpointOptions),不含 type 与 tag。
	Options any
	// Endpoint 为 true 时属于内核的 endpoints(WireGuard)。
	Endpoint bool
	// Server / Port 节点服务器(域名或 IP)与端口。
	Server string
	Port   int
	// UDP 节点能否转发 UDP。
	UDP bool
}

// Item 内容里的一条:可用的节点(Entry 非空),或不能用的条目(Reason 非空)。
type Item struct {
	Entry *Entry
	// Name 原始名;不能用的条目也尽量给出,供预览展示。
	Name string
	// Type 原始类型写法(如 "ssr"、"snell"),供提示。
	Type string
	// Reason 不能用的原因摘要(中文),不含密码、密钥与订阅地址。
	Reason string
}

// Result 一次读取的结果,Items 保持内容里的顺序。
type Result struct {
	Kind  Kind
	Items []Item
}

// Named 带显示名的节点,供写出分享内容。
type Named struct {
	Name  string
	Entry *Entry
}

// Read 识别 content 的格式并读出全部条目。整段内容都认不出时返回错误:错误信息是给用户看的原因,
// 不含内容原文,不带包名前缀,也不写「无法识别」(调用方在前面加「内容无法识别」)。
func Read(content []byte) (Result, error) {
	return read(content)
}

// FromOutbound 把一条内核出站(endpoint 为 true 时为 endpoint)JSON 读回 Entry,Name 取其标签。
// 非节点类型(direct、selector 等)报错。
func FromOutbound(ctx context.Context, raw json.RawMessage, endpoint bool) (*Entry, error) {
	return fromOutbound(ctx, raw, endpoint)
}

// Outbound 写出内核出站(Entry.Endpoint 为 true 时为 endpoint)JSON,标签为 tag。
func Outbound(ctx context.Context, e *Entry, tag string) (json.RawMessage, error) {
	if e == nil || e.Options == nil || e.Type == "" {
		return nil, errors.New("format: 节点缺少类型或选项")
	}
	ctx = Context(ctx)
	var (
		raw []byte
		err error
	)
	if e.Endpoint {
		raw, err = singjson.MarshalContext(ctx, &option.Endpoint{Type: string(e.Type), Tag: tag, Options: e.Options})
	} else {
		raw, err = singjson.MarshalContext(ctx, &option.Outbound{Type: string(e.Type), Tag: tag, Options: e.Options})
	}
	if err != nil {
		return nil, fmt.Errorf("format: 写出 %s 节点失败：%w", e.Type, err)
	}
	return raw, nil
}

// ShareURI 写成标准分享链接,名字为 name;该协议或参数无法用链接表示时返回 false。
func ShareURI(e *Entry, name string) (string, bool) {
	return shareURI(e, name)
}

// WriteURIList 写成 base64 编码的节点链接列表(标准字母表、带填充);无法用链接表示的节点跳过,返回写入条数。
func WriteURIList(nodes []Named) ([]byte, int) {
	var lines []string
	for _, n := range nodes {
		if u, ok := ShareURI(n.Entry, n.Name); ok {
			lines = append(lines, u)
		}
	}
	text := strings.Join(lines, "\n")
	out := make([]byte, base64.StdEncoding.EncodedLen(len(text)))
	base64.StdEncoding.Encode(out, []byte(text))
	return out, len(lines)
}

// WriteClash 写成 Clash / Mihomo 配置:proxies 列表,外加以 group 命名的 select 组(含全部写入的节点)与
// MATCH 规则;无法表示的节点跳过,返回写入条数。组名由 group 得出:英文逗号换成全角逗号,换行等控制字符
// 换成空格,去掉两端空白后为空时用「节点选择」,与 DIRECT 等内置名相同时加后缀「 2」。节点名重复、或与
// 组名及内置名相同时,后来者加后缀「 2」「 3」…。任何 group 都不会让写出失败。
func WriteClash(nodes []Named, group string) ([]byte, int, error) {
	return writeClash(nodes, group)
}

// WriteSingBox 写成内核 JSON 出站列表 {"outbounds": [...], "endpoints": [...]},返回写入条数。
func WriteSingBox(ctx context.Context, nodes []Named) ([]byte, int, error) {
	return writeSingBox(ctx, nodes)
}
