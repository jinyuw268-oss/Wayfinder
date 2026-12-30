//go:build !linux

package strictproxy

import (
	"context"
	"wayfinder/internal/strictprobe"
)

type RoundSource interface {
	Pin(context.Context, strictprobe.RoundKey, string) (strictprobe.FixedTarget, strictprobe.BoundProbe, bool)
}

// No trusted Linux per-device namespace or outbound on this platform.
func (*CheckRuntime) NewNetworkRounds(RoundSource) *strictprobe.RoundEngine {
	return &strictprobe.RoundEngine{}
}
