package strictprobe

import (
	"context"
	"errors"
	"time"
)

// DomainRoundQuery identifies one pending protected round and its exact lease.
type DomainRoundQuery struct {
	Key                 RoundKey
	LeaseGeneration     uint64
	StartedAt, Deadline time.Time
}

// DomainEvidenceBinding pins a witness to the round, lease and current policy.
type DomainEvidenceBinding struct {
	Key                               RoundKey
	LeaseGeneration, PolicyGeneration uint64
	Version                           string
	StartedAt, Deadline               time.Time
}

// BatchScope is the shared identity of successive explicit measurements.
// Callers must still check each original sampling window and receipt.
func (b DomainEvidenceBinding) BatchScope() DomainEvidenceBinding {
	b.Key.Round = ""
	b.StartedAt, b.Deadline = time.Time{}, time.Time{}
	return b
}

// DomainRuleFact is a structured claim from one witness category, not DNS
// output. RuleID identifies a deny rule in the confirmed version. Observed
// false means explicit counterevidence; a timeout or absence supplies no fact.
type DomainRuleFact struct {
	Binding       DomainEvidenceBinding
	RuleID        uint16
	SampledAt     time.Time
	Observed      bool
	Contradiction bool
}

type DomainRoundEvidence struct {
	// Nil configuration is missing evidence, not a trusted empty policy.
	Configuration      *DomainConfiguration
	Installation       *DomainInstallation
	IndependentDenials []DomainRuleFact
	AdjacentControls   []DomainRuleFact
	Batch              *DomainSampleBatch
}

// DomainSampleBatch carries only typed observations from the same live
// observer. Selected refers to this round, Unanswered to earlier attempts
// without a full pair. Previous keeps the original binding and timestamps.
type DomainSampleBatch struct {
	Binding    DomainEvidenceBinding
	Selected   []uint16
	Unanswered []uint16
	Previous   []DomainSamplePair
}

type DomainSamplePair struct {
	Denial, Control DomainRuleFact
}

type DomainConfiguration struct {
	Binding                DomainEvidenceBinding
	Present                bool
	Inapplicable           bool
	Configured, Exceptions uint16
}

type DomainInstallation struct {
	Binding   DomainEvidenceBinding
	Active    uint16
	Confirmed bool
}

// BoundDomainEvidence is optional on the already authorized BoundProbe.
// It reads four independently scoped, already available witness categories. It
// must honor cancellation and the guarded pin and must not run any probe.
// A positive denial must correspond to a recognized non-excepted match and an
// explicit refusal. A positive control means adjacent non-match and successful
// protected-path transport. Imported and ordinary observations never qualify.
type BoundDomainEvidence interface {
	ReadDomainEvidence(context.Context, DomainRoundQuery) (DomainRoundEvidence, error)
}

const maxDomainWindow = 2 * time.Minute

// ReadDomainEvidence reauthorizes the same key and target before returning a
// read. The Boolean distinguishes a bound provider from no provider, not a
// passing result. No measurement slot is created or transport invoked here.
func (e *RoundEngine) ReadDomainEvidence(parent context.Context, q DomainRoundQuery, stillAllowed func(context.Context, RoundKey) bool) (DomainRoundEvidence, bool, error) {
	var empty DomainRoundEvidence
	if parent == nil || parent.Err() != nil || stillAllowed == nil || e == nil || e.authorize == nil ||
		e.clock == nil || e.ttl <= 0 || !q.Key.valid() || q.LeaseGeneration == 0 ||
		q.StartedAt.IsZero() || !q.Deadline.After(q.StartedAt) || q.Deadline.Sub(q.StartedAt) > maxDomainWindow {
		return empty, false, ErrRoundUnavailable
	}
	start := e.clock()
	if start.Before(q.StartedAt) || !start.Before(q.Deadline) {
		return empty, false, ErrRoundUnavailable
	}
	gate := func(ctx context.Context, k RoundKey) bool {
		return roundPermitted(parent, k) && stillAllowed(ctx, k)
	}
	guarded := context.WithValue(parent, roundPermissionKey{}, roundPermission{q.Key, gate})
	ctx, cancel := context.WithTimeout(guarded, min(e.ttl, 10*time.Second, q.Deadline.Sub(start)))
	defer cancel()
	if !roundPermitted(ctx, q.Key) {
		return empty, false, ErrRoundUnavailable
	}
	target, probe, ok := e.authorize(ctx, q.Key)
	if !ok || probe == nil || target.ID != q.Key.Target || !roundPermitted(ctx, q.Key) {
		return empty, false, ErrRoundUnavailable
	}
	provider, supported := probe.(BoundDomainEvidence)
	if !supported {
		return empty, false, nil
	}

	result, err := provider.ReadDomainEvidence(ctx, q)
	if err != nil && !errors.Is(err, ErrDomainEvidenceAbsent) {
		// Unexpected provider errors may include private source details.
		return empty, false, ErrRoundUnavailable
	}
	if !roundPermitted(ctx, q.Key) {
		return empty, false, ErrRoundUnavailable
	}
	current, bound, ok := e.authorize(ctx, q.Key)
	_, stillSupported := bound.(BoundDomainEvidence)
	end := e.clock()
	if !ok || !stillSupported || current != target || end.Before(start) || !end.Before(q.Deadline) ||
		!roundPermitted(ctx, q.Key) {
		return empty, false, ErrRoundUnavailable
	}
	if errors.Is(err, ErrDomainEvidenceAbsent) {
		return empty, false, nil
	}
	return result, true, nil
}

// ErrDomainEvidenceAbsent means an otherwise authorized bound owner has no
// registered witness provider. A changed or revoked pin is not absence.
var ErrDomainEvidenceAbsent = errors.New("no bound domain witness source")

// ReadDomainEvidence delegates through the same pinned channel as Sample,
// without opening a socket or performing a second measurement.
func (p *FixedChannelsProbe) ReadDomainEvidence(ctx context.Context, q DomainRoundQuery) (DomainRoundEvidence, error) {
	if p == nil || p.channel == nil || q.Key.Target != p.profile.ID || q.LeaseGeneration == 0 ||
		!HasGuardedRound(ctx, q.Key) || !p.channel.Ready(ctx, q.Key) {
		return DomainRoundEvidence{}, ErrRoundUnavailable
	}
	source, ok := p.channel.(BoundDomainEvidence)
	if !ok {
		return DomainRoundEvidence{}, ErrDomainEvidenceAbsent
	}
	result, err := source.ReadDomainEvidence(ctx, q)
	if !HasGuardedRound(ctx, q.Key) || !p.channel.Ready(ctx, q.Key) {
		return DomainRoundEvidence{}, ErrRoundUnavailable
	}
	return result, err
}

// ReadDomainEvidence reads the independent evidence only through the owner
// which created this instance's pinned channels.
func (s *PinnedSockets) ReadDomainEvidence(ctx context.Context, q DomainRoundQuery) (DomainRoundEvidence, error) {
	if s == nil || q.LeaseGeneration == 0 || !HasGuardedRound(ctx, q.Key) || !s.Ready(ctx, q.Key) {
		return DomainRoundEvidence{}, ErrRoundUnavailable
	}
	source, ok := s.owner.(BoundDomainEvidence)
	if !ok {
		return DomainRoundEvidence{}, ErrDomainEvidenceAbsent
	}
	result, err := source.ReadDomainEvidence(ctx, q)
	if !HasGuardedRound(ctx, q.Key) || !s.Ready(ctx, q.Key) {
		return DomainRoundEvidence{}, ErrRoundUnavailable
	}
	return result, err
}
