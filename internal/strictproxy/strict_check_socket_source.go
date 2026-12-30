package strictproxy

import (
	"context"

	"wayfinder/internal/strictprobe"
)

// FixedRoundBinding is emitted only by the protected, local instance owner.
// Its scope is matched to the current CheckRuntime pin, then rechecked before
// every I/O by SocketOwner. Receipts are deliberately not part of this input.
type FixedRoundBinding struct {
	Key       strictprobe.RoundKey
	Namespace string
	Target    strictprobe.FixedTarget
	Peers     strictprobe.FixedPeers
	Profile   strictprobe.EndpointProfile
	Owner     strictprobe.LocalSocketOwner
}

// FixedRoundAuthority must independently verify authorization, ownership,
// direction and access to the fixed outbounds. Acquire is a non-I/O lookup
// (not a dial); false for no prebound UDP, stale lease, wrong device or revoke.
// It must not derive the binding from report files or browser input.
type FixedRoundAuthority interface {
	Acquire(context.Context, strictprobe.RoundKey, string) (FixedRoundBinding, bool)
}

type FixedRoundSource struct {
	authority FixedRoundAuthority
	target    string
}

func NewFixedRoundSource(a FixedRoundAuthority, trustedTarget string) *FixedRoundSource {
	if a == nil || trustedTarget == "" {
		return nil
	}
	return &FixedRoundSource{a, trustedTarget}
}

func (s *FixedRoundSource) ApprovedCheckTarget() (string, bool) {
	if s == nil || s.authority == nil || s.target == "" {
		return "", false
	}
	return s.target, true
}

func (s *FixedRoundSource) Pin(ctx context.Context, k strictprobe.RoundKey, ns string) (strictprobe.FixedTarget, strictprobe.BoundProbe, bool) {
	var empty strictprobe.FixedTarget
	if s == nil || s.authority == nil || ctx == nil || ctx.Err() != nil || ns == "" || k.Target != s.target {
		return empty, nil, false
	}
	b, ok := s.authority.Acquire(ctx, k, ns)
	if !ok || b.Key != k || b.Namespace != ns || b.Target.ID != s.target || b.Profile.ID != s.target || b.Peers.STUN != b.Profile.STUNPeer || b.Owner == nil || !b.Owner.Ready(ctx, k) {
		return empty, nil, false
	}
	ch, err := strictprobe.NewPinnedSockets(b.Owner, b.Peers)
	if err != nil {
		return empty, nil, false
	}
	probe, err := strictprobe.NewFixedChannels(ch, b.Profile)
	if err != nil || ctx.Err() != nil {
		return empty, nil, false
	}
	return b.Target, probe, true
}
