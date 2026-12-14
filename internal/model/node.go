package model

import "time"

// NodeType 节点协议,取值与内核出站(或 endpoint)类型同名。
type NodeType string

const (
	NodeShadowsocks NodeType = "shadowsocks"
	NodeVMess       NodeType = "vmess"
	NodeVLESS       NodeType = "vless"
	NodeTrojan      NodeType = "trojan"
	NodeHysteria    NodeType = "hysteria"
	NodeHysteria2   NodeType = "hysteria2"
	NodeTUIC        NodeType = "tuic"
	NodeAnyTLS      NodeType = "anytls"
	NodeShadowTLS   NodeType = "shadowtls"
	NodeWireGuard   NodeType = "wireguard" // 内核里是 endpoint,不是 outbound
	NodeSOCKS       NodeType = "socks"
	NodeHTTP        NodeType = "http"
	NodeSSH         NodeType = "ssh"
)

// EnumValues 供前端类型生成。
func (NodeType) EnumValues() []string {
	return []string{
		string(NodeShadowsocks), string(NodeVMess), string(NodeVLESS), string(NodeTrojan),
		string(NodeHysteria), string(NodeHysteria2), string(NodeTUIC), string(NodeAnyTLS),
		string(NodeShadowTLS), string(NodeWireGuard), string(NodeSOCKS), string(NodeHTTP), string(NodeSSH),
	}
}

// NodeStatus 节点(或组成员)最近一次测速的语义状态,自上而下取第一条命中:
// testing(测速中)→ unexpected(状态码不符)→ failed(失败)→ slow(延迟偏高)→ ok(良好)→ untested(未测)。
type NodeStatus string

const (
	NodeTesting    NodeStatus = "testing"
	NodeUnexpected NodeStatus = "unexpected"
	NodeFailed     NodeStatus = "failed"
	NodeSlow       NodeStatus = "slow"
	NodeOK         NodeStatus = "ok"
	NodeUntested   NodeStatus = "untested"
)

// EnumValues 供前端类型生成。
func (NodeStatus) EnumValues() []string {
	return []string{
		string(NodeTesting), string(NodeUnexpected), string(NodeFailed),
		string(NodeSlow), string(NodeOK), string(NodeUntested),
	}
}

// NodeProbe 最近一次测速结果。
type NodeProbe struct {
	Status NodeStatus `json:"status"`
	// DelayMs 成功时的延迟(毫秒,最小 1)。
	DelayMs int `json:"delayMs,omitzero"`
	// StatusCode 应答状态码(状态码不符时有值)。
	StatusCode int `json:"statusCode,omitzero"`
	// Reason 失败原因摘要(内核原文截短),只用于展示。
	Reason   string     `json:"reason,omitempty"`
	TestedAt *time.Time `json:"testedAt,omitempty"`
}

// Node 节点的展示视图,不含服务器凭据。
type Node struct {
	// ID 面板内稳定标识:订阅 id 与节点在订阅里的原始名决定,改名前缀不影响它。
	ID string `json:"id"`
	// Name 显示名,同时是内核里的出站标签(全局唯一)。
	Name string   `json:"name"`
	Type NodeType `json:"type"`
	// SubscriptionID 来源订阅;手动或本地导入的节点所属的内联订阅也有 id。
	SubscriptionID string    `json:"subscriptionId"`
	UDP            bool      `json:"udp"`
	Probe          NodeProbe `json:"probe"`
	// Rate 由显示名识别的倍率,不写入设置。手动节点也识别;订阅关掉识别时,该订阅的节点为未标明。
	Rate *NodeRate `json:"rate,omitempty"`
}

// RateStatus 倍率有没有从显示名里识别出来。
type RateStatus string

const (
	RateMarked   RateStatus = "marked"   // 标明,Value 有效
	RateUnmarked RateStatus = "unmarked" // 未标明
)

// EnumValues 供前端类型生成。
func (RateStatus) EnumValues() []string {
	return []string{string(RateMarked), string(RateUnmarked)}
}

// NodeRate 一个节点的倍率。未标明时省略 Value。
type NodeRate struct {
	Status RateStatus `json:"status"`
	Value  float64    `json:"value,omitzero"`
}

// NodePreviewState 订阅预览里节点的去向。
type NodePreviewState string

const (
	NodeKept        NodePreviewState = "kept"        // 有效,会进入节点列表
	NodeExcluded    NodePreviewState = "excluded"    // 被订阅的包含 / 排除规则过滤
	NodeDisabled    NodePreviewState = "disabled"    // 用户手动停用
	NodeUnsupported NodePreviewState = "unsupported" // 协议或参数当前内核不支持
)

// EnumValues 供前端类型生成。
func (NodePreviewState) EnumValues() []string {
	return []string{string(NodeKept), string(NodeExcluded), string(NodeDisabled), string(NodeUnsupported)}
}

// NodePreview 订阅预览中的一条节点。
type NodePreview struct {
	Node  Node             `json:"node"`
	State NodePreviewState `json:"state"`
	// RawName 节点在订阅里的原始名(停用 / 恢复时按它登记)。
	RawName string `json:"rawName"`
	// Reason 不支持或被过滤的原因摘要。
	Reason string `json:"reason,omitempty"`
}
