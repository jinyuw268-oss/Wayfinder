//go:build linux

package strictproxy

import (
	"context"
	"reflect"
	"time"

	"wayfinder/internal/ports"
	"wayfinder/internal/strictprobe"
)

// A private process-local port, with no registration by default. Implementations
// are independent read-only observers, not the rule editor. They return an
// independently keyed, immutable snapshot of their currently held round, never
// supplied desired bindings or names. False means no current observations. This
// contract does not authorize collecting data, issuing requests or consulting a
// file. Implementors must return only events they already hold, not counters.
type domainObservationSource interface {
	readExistingDomainRound(context.Context) (domainWitnessWindow, bool, error)
}

type domainWitnessWindow struct {
	binding strictprobe.DomainEvidenceBinding
	events  []domainWitnessEvent
}

type domainWitnessKind uint8

const (
	// The first two describe non-excepted rule matches: explicit refusal or
	// explicitly observed passage. An absent event represents neither.
	witnessRuleRefused domainWitnessKind = iota + 1
	witnessRuleAllowed
	// A separate adjacent non-match on the protected path, paired by ordinal.
	witnessControlPassed
	witnessControlRejected
	// An allowed configured exception cannot witness either category.
	witnessExceptionAllowed
)

type domainWitnessEvent struct {
	rule uint16 // Opaque deny-rule ordinal. No name, address or payload.
	at   time.Time
	kind domainWitnessKind
}

type existingDomainWitness struct {
	source domainObservationSource
	now    func() time.Time
}

var _ domainWitnessReader = (*existingDomainWitness)(nil)

func independentDomainWitness(h *ports.Hub, now func() time.Time) domainWitnessReader {
	s, err := ports.Lookup[domainObservationSource](h)
	if err != nil || s == nil || now == nil {
		return nil
	}
	v := reflect.ValueOf(s)
	// Only an explicitly registered held observer, never a typed nil or a
	// service also permitted to present local rule approvals.
	if v.Kind() != reflect.Pointer || v.IsNil() {
		return nil
	}
	if _, editor := s.(DomainLocalReviewAuthority); editor {
		return nil
	}
	if _, installer := s.(installedDomainInstance); installer {
		return nil
	}
	return &existingDomainWitness{source: s, now: now}
}

func currentDomainWitnessWindow(q strictprobe.DomainRoundQuery, b strictprobe.DomainEvidenceBinding, now time.Time) bool {
	for _, token := range []string{q.Key.Device, q.Key.Round, q.Key.Node, q.Key.Direction, q.Key.Target} {
		if token == "" || len(token) > 192 {
			return false
		}
	}
	return q.Key.Config != 0 && q.Key.Instance != 0 && q.LeaseGeneration != 0 &&
		b.Key == q.Key && b.LeaseGeneration == q.LeaseGeneration && b.PolicyGeneration != 0 &&
		b.Version != "" && len(b.Version) <= 192 && b.StartedAt.Equal(q.StartedAt) && b.Deadline.Equal(q.Deadline) &&
		!q.StartedAt.IsZero() && q.Deadline.After(q.StartedAt) && q.Deadline.Sub(q.StartedAt) <= 2*time.Minute &&
		!now.Before(q.StartedAt) && now.Before(q.Deadline)
}

func (w *existingDomainWitness) ReadDomainWitnesses(ctx context.Context, q strictprobe.DomainRoundQuery, b strictprobe.DomainEvidenceBinding) ([]strictprobe.DomainRuleFact, []strictprobe.DomainRuleFact, error) {
	if !domainContext(ctx) || w == nil || w.now == nil || w.source == nil {
		return nil, nil, strictprobe.ErrRoundUnavailable
	}
	start := w.now()
	if !currentDomainWitnessWindow(q, b, start) {
		return nil, nil, strictprobe.ErrRoundUnavailable
	}
	win, live, err := w.source.readExistingDomainRound(ctx)
	end := w.now()
	if err != nil || !domainContext(ctx) || end.Before(start) || !end.Before(q.Deadline) {
		return nil, nil, strictprobe.ErrRoundUnavailable
	}
	wb := win.binding
	if !live || !currentDomainWitnessWindow(q, wb, end) || wb.Version != b.Version || wb.PolicyGeneration != b.PolicyGeneration {
		return nil, nil, nil
	}
	if len(win.events) > 1024 {
		return nil, nil, strictprobe.ErrRoundUnavailable
	}
	var denied, controls []strictprobe.DomainRuleFact
	for _, e := range win.events {
		if e.rule == 0 || e.rule > 256 || e.at.IsZero() || e.at.Before(q.StartedAt) || e.at.After(end) || !e.at.Before(q.Deadline) {
			continue
		}
		f := strictprobe.DomainRuleFact{Binding: wb, RuleID: e.rule, SampledAt: e.at}
		switch e.kind {
		case witnessRuleRefused, witnessRuleAllowed:
			f.Observed = e.kind == witnessRuleRefused
			denied = append(denied, f)
		case witnessControlPassed, witnessControlRejected:
			f.Observed = e.kind == witnessControlPassed
			controls = append(controls, f)
		case witnessExceptionAllowed:
			// Exempt traffic cannot be counted as a refusal or an independent control.
		default:
			return nil, nil, strictprobe.ErrRoundUnavailable
		}
	}
	if len(denied) > 512 || len(controls) > 512 || !domainContext(ctx) {
		return nil, nil, strictprobe.ErrRoundUnavailable
	}
	return denied, controls, nil
}
