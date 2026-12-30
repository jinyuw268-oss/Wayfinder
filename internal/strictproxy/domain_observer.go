package strictproxy

import (
	"context"
	"time"

	"wayfinder/internal/strictprobe"
)

// DomainLocalObservationAuthority is an explicitly trusted, independent
// process-local observation endpoint. It must be owned by the source of
// actual protected-path observations, not the administrator, presenter,
// installation reporter, terminal or an adapter around any of those owners.
// An implementation may use the receiver only for observations it already
// holds. No default provider, HTTP route, file or external user input exists.
type DomainLocalObservationAuthority interface {
	BindLocalDomainObserver(context.Context, *DomainObservationReceiver) error
}

type DomainObservationOutcome uint8

const (
	DomainRuleRefused DomainObservationOutcome = iota + 1
	DomainRuleAllowed
	DomainControlPassed
	DomainControlRejected
	DomainExceptionAllowed
)

// A typed, already observed outcome for an opaque rule ordinal. A separate
// control asserts a protected-path adjacent non-match, not an exception.
// No carries of names, raw responses, logs or cumulative counters.
type DomainObservationEvent struct {
	RuleID    uint16
	SampledAt time.Time
	Outcome   DomainObservationOutcome
}

// A single process-lifetime write capability; no way to read the source or
// construct a live receiver from a zero value or public data.
type DomainObservationReceiver struct{ sink domainObservationSink }
type domainObservationSink interface {
	publish(context.Context, strictprobe.DomainEvidenceBinding, []DomainObservationEvent) error
	withdraw(context.Context, strictprobe.DomainEvidenceBinding) error
}

func (r *DomainObservationReceiver) Publish(ctx context.Context, b strictprobe.DomainEvidenceBinding, events []DomainObservationEvent) error {
	if r == nil || r.sink == nil {
		return strictprobe.ErrRoundUnavailable
	}
	return r.sink.publish(ctx, b, events)
}
func (r *DomainObservationReceiver) Withdraw(ctx context.Context, b strictprobe.DomainEvidenceBinding) error {
	if r == nil || r.sink == nil {
		return strictprobe.ErrRoundUnavailable
	}
	return r.sink.withdraw(ctx, b)
}
