package strictproxy

import (
	"net/netip"

	"wayfinder/internal/strictprobe"
)

// FixedDevice is a separate single-exit grant for the same measurement service.
// None of the primary device's network options or expected exits are inherited.
type FixedDevice struct {
	Device, Node                 string
	ExpectedIPv4, ExpectedIPv6   netip.Addr
	UseAtomicLease, EnableDNSUDP bool
}

// FixedLinuxProfile is immutable local operator input, never accepted from
// the report, RPC, diagnostic request, or device self-declaration.
type FixedLinuxProfile struct {
	// Require the kernel's absolute, live-cutoff lease executor. Never
	// silently substitute the legacy relative nft ready set.
	UseAtomicLease bool
	Device, Node   string
	Target         strictprobe.FixedTarget
	Peers          strictprobe.FixedPeers
	Profile        strictprobe.EndpointProfile
}
