package model

import "time"

// StrictKeyCheck 加严独立内核的服务端身份校验。
type StrictKeyCheck string

const (
	StrictVerifyTLS    StrictKeyCheck = "verify"
	StrictVerifyPinned StrictKeyCheck = "pinned"
)

func (StrictKeyCheck) EnumValues() []string {
	return []string{"verify", "pinned"}
}

// StrictDeviceInput 一台终端及其在 OpenWrt 上的独立 IPv4 网关。上游确认是管理员的声明，不是自动检测结果。
type StrictDeviceInput struct {
	Name              string         `json:"name"`
	IP                string         `json:"ip"`
	MAC               string         `json:"mac"`
	Interface         string         `json:"interface"`
	GatewayCIDR       string         `json:"gatewayCIDR"`
	Upstream          string         `json:"upstream"`
	Exit              ExitRef        `json:"exit"`
	KeyCheck          StrictKeyCheck `json:"keyCheck"`
	UpstreamConfirmed bool           `json:"upstreamConfirmed"`
}

// StrictDevice 保存设备的期望配置；启动后仍须独立检查出口，才能打开放行。
type StrictDevice struct {
	Failover          StrictPairPlan `json:"failover,omitzero"`
	StrictDeviceInput `json:"config"`
	ID                string `json:"id"`
	Paused            bool   `json:"paused"`
}

// StrictDeviceChange 不在运行中更换设备身份或网关；这类变更须先显式解除旧保护。
type StrictDeviceChange struct {
	Name              string         `json:"name"`
	Exit              ExitRef        `json:"exit"`
	KeyCheck          StrictKeyCheck `json:"keyCheck"`
	UpstreamConfirmed bool           `json:"upstreamConfirmed"`
}

type StrictDeviceAction string

const (
	StrictPause        StrictDeviceAction = "pause"
	StrictResume       StrictDeviceAction = "resume"
	StrictCheck        StrictDeviceAction = "check"
	StrictRelease      StrictDeviceAction = "release"
	StrictPairReview   StrictDeviceAction = "pairReview"
	StrictPairWithdraw StrictDeviceAction = "pairWithdraw"
	StrictPairLeave    StrictDeviceAction = "pairLeave"
	StrictPairReturn   StrictDeviceAction = "pairReturn"
)

func (StrictDeviceAction) EnumValues() []string {
	return []string{"pause", "resume", "check", "release", "pairReview", "pairWithdraw", "pairLeave", "pairReturn"}
}

type StrictActionRequest struct {
	Pair       *StrictPairProposal `json:"pair,omitempty"`
	Generation uint64              `json:"generation,omitempty"`
	Action     StrictDeviceAction  `json:"action"`
	// Confirm 只供 release；必须逐字为当前设备 MAC。
	Confirm string `json:"confirm,omitempty"`
}

type StrictDeviceState string

const (
	StrictBlocked   StrictDeviceState = "blocked"
	StrictReady     StrictDeviceState = "ready"
	StrictPaused    StrictDeviceState = "paused"
	StrictGuardOnly StrictDeviceState = "guardOnly"
)

func (StrictDeviceState) EnumValues() []string {
	return []string{"blocked", "ready", "paused", "guardOnly"}
}

type StrictPairEvent struct {
	At            time.Time `json:"at"`
	Before        string    `json:"before"`
	After         string    `json:"after"`
	Reason        string    `json:"reason"`
	Retest        string    `json:"retest"`
	BlockedMillis int64     `json:"blockedMillis"`
	Reconnect     bool      `json:"reconnect"`
}
type StrictPairStatus struct {
	Events                   []StrictPairEvent `json:"events,omitempty"`
	Before                   string            `json:"before"`
	After                    string            `json:"after"`
	Active                   string            `json:"active"`
	Reason                   string            `json:"reason"`
	Retest                   string            `json:"retest"`
	Blocked                  bool              `json:"blocked"`
	BlockedMillis            int64             `json:"blockedMillis"`
	PriorConnectionsMayBreak bool              `json:"priorConnectionsMayBreak"`
}
type StrictDomainHit struct {
	RuleID  uint16    `json:"ruleId"`
	Count   uint64    `json:"count"`
	LastHit time.Time `json:"lastHit"`
}
type StrictDomainStats struct {
	Total uint64            `json:"total"`
	Hits  []StrictDomainHit `json:"hits"`
}
type StrictDeviceStatus struct {
	DomainStats   *StrictDomainStats `json:"domainStats,omitempty"`
	Failover      *StrictPairStatus  `json:"failover,omitempty"`
	Device        StrictDevice       `json:"device"`
	State         StrictDeviceState  `json:"state"`
	ResidentGuard bool               `json:"residentGuard"`
	Online        bool               `json:"online"`
	GatewayMAC    string             `json:"gatewayMAC"`
	ExitName      string             `json:"exitName,omitempty"`
	Message       string             `json:"message"`
	LastCheck     *time.Time         `json:"lastCheck,omitempty"`
	ExitIP        string             `json:"exitIP,omitempty"`
}

type StrictDeviceList struct {
	PairReview   bool                 `json:"pairReview,omitempty"`
	Supported    bool                 `json:"supported"`
	GuardHealthy bool                 `json:"guardHealthy"`
	Message      string               `json:"message,omitempty"`
	Devices      []StrictDeviceStatus `json:"devices"`
}

type StrictDeviceConnection struct {
	Host     string `json:"host"`
	IP       string `json:"ip"`
	Port     string `json:"port"`
	Network  string `json:"network"`
	Upload   int64  `json:"upload"`
	Download int64  `json:"download"`
}
