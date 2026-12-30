package model

// StrictPairPath is independently approved inventory, not a node name or a measured exit.
// Seal is the SHA-256 of the exact immutable node definition; Instance changes on replacement.
type StrictPairPath struct {
	Node     string `json:"node"`
	Instance uint64 `json:"instance"`
	Seal     string `json:"seal"`
	Protocol string `json:"protocol"`
	Server   string `json:"serverIPv4"`
	Port     uint16 `json:"port"`
}

// The zero value has no on-disk representation and retains the old single-exit path.
type StrictPairPlan struct {
	Version       uint8          `json:"version"`
	Config        uint64         `json:"generation"`
	Expected      string         `json:"approvedIPv4"`
	Target        string         `json:"fixedTarget"`
	Primary       StrictPairPath `json:"primary"`
	Standby       StrictPairPath `json:"standby"`
	AutoReturn    bool           `json:"autoReturn,omitempty"`
	Failures      uint8          `json:"failures,omitempty"`
	Recoveries    uint8          `json:"recoveries,omitempty"`
	StableSeconds uint16         `json:"stableSeconds,omitempty"`
}

// A proposal cannot supply the inventory seal, process approval or an observed verdict.
type StrictPairProposal struct {
	Primary       string `json:"primary"`
	Standby       string `json:"standby"`
	PrimaryPort   uint16 `json:"primaryPort"`
	StandbyPort   uint16 `json:"standbyPort"`
	Expected      string `json:"approvedIPv4"`
	AutoReturn    bool   `json:"autoReturn"`
	Failures      uint8  `json:"failures"`
	Recoveries    uint8  `json:"recoveries"`
	StableSeconds uint16 `json:"stableSeconds"`
}
