package strictchecks

// PassiveGatewaySnapshot is a narrow, instantaneous view of existing runtime
// metadata and local rules. It is not a reachability check, terminal
// correlation, or a judgement that valid traffic is currently forwarding.
// It deliberately carries no interface, address, node or device identifiers.
type PassiveGatewaySnapshot struct {
	Version         int              `json:"version"`
	SampledAt       string           `json:"sampledAt"`
	GuardRecorded   bool             `json:"guardRecorded"`
	Admission       string           `json:"admission"`
	Network         string           `json:"network"`
	LocalProtection *LocalProtection `json:"localProtection,omitempty"`
}

// LocalProtection is available without a forwarding lease. An unreadable
// guard is unknown, never evidence of either enforcement or admission.
type LocalProtection struct {
	State     string `json:"state"`
	Firewall  *bool  `json:"firewall"`
	Boot      *bool  `json:"boot"`
	Confirmed bool   `json:"confirmed"`
}
