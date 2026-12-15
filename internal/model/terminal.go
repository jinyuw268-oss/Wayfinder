package model

import "time"

// TerminalMatch 终端识别条件,任一条命中即命中。
type TerminalMatch struct {
	// IPs IP 或 CIDR。
	IPs  []string `json:"ips,omitempty"`
	MACs []string `json:"macs,omitempty"`
	// Names 主机名(DHCP 上报名),支持 * 通配。
	Names []string `json:"names,omitempty"`
}

// TerminalMode 终端策略的动作。命中终端策略即覆盖目标分流;未命中的终端落目标分流。
type TerminalMode string

const (
	TerminalDirect TerminalMode = "direct" // 该终端全部直连(FakeIP 关闭时按 MAC 命中的在入口放行、不进内核;FakeIP 生效时以及按 IP / 主机名命中的,由内核按来源直连)
	TerminalExit   TerminalMode = "exit"   // 该终端全部经指定出口
	TerminalReject TerminalMode = "reject" // 该终端的流量全部拒绝
)

// EnumValues 供前端类型生成。
func (TerminalMode) EnumValues() []string {
	return []string{string(TerminalDirect), string(TerminalExit), string(TerminalReject)}
}

// TerminalPolicy 终端分流策略(按来源终端分流)。数组顺序即优先级。
type TerminalPolicy struct {
	ID      string        `json:"id"`
	Name    string        `json:"name"`
	Enabled bool          `json:"enabled"`
	Match   TerminalMatch `json:"match"`
	Mode    TerminalMode  `json:"mode"`
	// Exit Mode 为 exit 时的出口。
	Exit *ExitRef `json:"exit,omitempty"`
}

// LanClientSource 局域网终端信息的来源。
type LanClientSource string

const (
	ClientFromDHCP LanClientSource = "dhcp"
	ClientFromARP  LanClientSource = "arp"
)

// EnumValues 供前端类型生成。
func (LanClientSource) EnumValues() []string {
	return []string{string(ClientFromDHCP), string(ClientFromARP)}
}

// LanClient 局域网终端及其当前生效的策略。
type LanClient struct {
	IP       string          `json:"ip"`
	MAC      string          `json:"mac,omitempty"`
	Hostname string          `json:"hostname,omitempty"`
	Source   LanClientSource `json:"source"`
	LastSeen *time.Time      `json:"lastSeen,omitempty"`
	// PolicyID 命中的终端策略;为空表示落目标分流。
	PolicyID   string `json:"policyId,omitempty"`
	PolicyName string `json:"policyName,omitempty"`
	// Mode 生效的动作;未命中时为空。
	Mode TerminalMode `json:"mode,omitempty"`
	// ExitName Mode 为 exit 时出口的显示名。
	ExitName string `json:"exitName,omitempty"`
	// StrictDeviceID 严格设备只走独立网关，其状态在严格代理设备列表查看。
	StrictDeviceID string `json:"strictDeviceId,omitempty"`
}
