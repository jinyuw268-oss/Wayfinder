package strictprobe

import (
	"context"
	"time"
)

// A separate capability from BoundDomainEvidence. Only the initial pending
// field measurement can ask an installed, independently observed instance
// to sample its policy. Absence of this capability never supplies evidence.
type domainSampler interface {
	SampleDomainPolicy(context.Context, DomainRoundQuery)
}
type domainMeasurementKey struct{}

func (e *RoundEngine) MeasureGuardedDomain(ctx context.Context, q DomainRoundQuery, check func(context.Context, RoundKey) bool) (Observation, error) {
	if ctx == nil {
		return Observation{}, ErrRoundUnavailable
	}
	if e != nil && e.clock != nil && q.LeaseGeneration != 0 && !q.StartedAt.IsZero() && q.Deadline.After(q.StartedAt) && q.Deadline.Sub(q.StartedAt) <= maxDomainWindow {
		now := e.clock()
		if !now.Before(q.StartedAt) && now.Before(q.Deadline) {
			ctx = context.WithValue(ctx, domainMeasurementKey{}, q)
		}
	}
	return e.MeasureGuarded(ctx, q.Key, check)
}
func (p *FixedChannelsProbe) SampleDomainPolicy(ctx context.Context, q DomainRoundQuery) {
	if p == nil || p.channel == nil || q.Key.Target != p.profile.ID || !validDomainMeasurement(ctx, q) || !p.channel.Ready(ctx, q.Key) {
		return
	}
	if s, ok := p.channel.(domainSampler); ok {
		s.SampleDomainPolicy(ctx, q)
	}
}
func (s *PinnedSockets) SampleDomainPolicy(ctx context.Context, q DomainRoundQuery) {
	if s == nil || !validDomainMeasurement(ctx, q) || !s.Ready(ctx, q.Key) {
		return
	}
	if owner, ok := s.owner.(domainSampler); ok {
		owner.SampleDomainPolicy(ctx, q)
	}
}
func validDomainMeasurement(ctx context.Context, q DomainRoundQuery) bool {
	if !HasGuardedRound(ctx, q.Key) || q.LeaseGeneration == 0 || !time.Now().Before(q.Deadline) {
		return false
	}
	attached, ok := ctx.Value(domainMeasurementKey{}).(DomainRoundQuery)
	return ok && attached == q
}
