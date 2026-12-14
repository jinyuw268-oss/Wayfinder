package model

import "time"

// Connection 一条活动连接(来自内核连接表)。
type Connection struct {
	ID string `json:"id"`
	// Network tcp / udp。
	Network string `json:"network"`
	// Inbound 入站标签,如透明代理入口、共享网络服务。
	Inbound    string `json:"inbound,omitempty"`
	SourceIP   string `json:"sourceIp"`
	SourcePort int    `json:"sourcePort"`
	// Host 目标域名(嗅探或 FakeIP 找回),没有时为空。
	Host            string `json:"host,omitempty"`
	DestinationIP   string `json:"destinationIp,omitempty"`
	DestinationPort int    `json:"destinationPort"`
	// Rule 命中的规则与参数,内核原样给出。
	Rule        string `json:"rule,omitempty"`
	RulePayload string `json:"rulePayload,omitempty"`
	// Chain 出站链,从最终节点到最外层的组(与内核顺序一致)。
	Chain []string `json:"chain,omitempty"`
	// Exit 最终出口节点名(Chain 的第一个)。
	Exit          string    `json:"exit,omitempty"`
	UploadBytes   int64     `json:"uploadBytes"`
	DownloadBytes int64     `json:"downloadBytes"`
	Start         time.Time `json:"start"`
}

// ConnectionsSnapshot 连接表快照。
type ConnectionsSnapshot struct {
	UploadTotalBytes   int64        `json:"uploadTotalBytes"`
	DownloadTotalBytes int64        `json:"downloadTotalBytes"`
	Connections        []Connection `json:"connections"`
	At                 time.Time    `json:"at"`
}
