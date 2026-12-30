//go:build linux

package strictproxy

import (
	"context"
	"reflect"
	"sync"
	"time"

	"wayfinder/internal/ports"
	"wayfinder/internal/strictprobe"
)

type domainObservationRegistration interface {
	bind(context.Context, *ports.Hub, func() time.Time) error
}
type localDomainObservation struct {
	mu      sync.Mutex
	claimed bool
	source  DomainLocalObservationAuthority
}

// RegisterDomainLocalObservationAuthority selects one independent in-process
// source before mounting. The trusted assembly is responsible for source
// ownership, rejecting shared admin/presenter/runtime provenance, including
// wrappers around those owners. Interface checks here also reject direct
// role overlap. No receiver is handed out or reader registered before mount.
func RegisterDomainLocalObservationAuthority(h *ports.Hub, source DomainLocalObservationAuthority) error {
	if h == nil || source == nil {
		return strictprobe.ErrRoundUnavailable
	}
	v := reflect.ValueOf(source)
	if v.Kind() != reflect.Pointer || v.IsNil() {
		return strictprobe.ErrRoundUnavailable
	}
	if _, ok := source.(DomainLocalReviewAuthority); ok {
		return strictprobe.ErrRoundUnavailable
	}
	if _, ok := source.(installedDomainInstance); ok {
		return strictprobe.ErrRoundUnavailable
	}
	if _, ok := source.(domainObservationSource); ok {
		return strictprobe.ErrRoundUnavailable
	}
	if _, ok := source.(domainWitnessReader); ok {
		return strictprobe.ErrRoundUnavailable
	}
	if _, err := ports.Lookup[domainObservationRegistration](h); err == nil {
		return strictprobe.ErrRoundUnavailable
	}
	ports.Provide[domainObservationRegistration](h, &localDomainObservation{source: source})
	return nil
}
func bindLocalDomainObservation(ctx context.Context, h *ports.Hub, now func() time.Time) error {
	if h == nil || !domainContext(ctx) || now == nil {
		return strictprobe.ErrRoundUnavailable
	}
	reg, err := ports.Lookup[domainObservationRegistration](h)
	if err != nil {
		return nil
	}
	return reg.bind(ctx, h, now)
}
func (r *localDomainObservation) bind(ctx context.Context, h *ports.Hub, now func() time.Time) error {
	r.mu.Lock()
	if r.claimed {
		r.mu.Unlock()
		return strictprobe.ErrRoundUnavailable
	}
	r.claimed = true
	r.mu.Unlock()
	if _, err := ports.Lookup[domainObservationSource](h); err == nil {
		return strictprobe.ErrRoundUnavailable
	}
	s := &localDomainObservationStore{lifetime: ctx, clock: now}
	context.AfterFunc(ctx, s.close)
	if err := r.source.BindLocalDomainObserver(ctx, &DomainObservationReceiver{sink: s}); err != nil || !domainContext(ctx) {
		s.close()
		return strictprobe.ErrRoundUnavailable
	}
	// Registered reader has no write methods. Only the independent source
	// received the writer; reader lookup never returns that writer.
	ports.Provide[domainObservationSource](h, &domainObservationReadOnly{s: s})
	return nil
}

const maxLocalDomainEvents = 1024

type localDomainObservationStore struct {
	mu                     sync.Mutex
	lifetime               context.Context
	clock                  func() time.Time
	closed, recorded, live bool
	win                    domainWitnessWindow
}
type domainObservationReadOnly struct{ s *localDomainObservationStore }

var _ domainObservationSource = (*domainObservationReadOnly)(nil)

func (s *localDomainObservationStore) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	s.live = false
	s.win = domainWitnessWindow{}
}
func (s *localDomainObservationStore) available(ctx context.Context) bool {
	return !s.closed && domainContext(ctx) && domainContext(s.lifetime)
}
func observationWindowCurrent(b strictprobe.DomainEvidenceBinding, now time.Time) bool {
	q := strictprobe.DomainRoundQuery{Key: b.Key, LeaseGeneration: b.LeaseGeneration, StartedAt: b.StartedAt, Deadline: b.Deadline}
	return currentDomainWitnessWindow(q, b, now)
}
func observationBindingSame(a, b strictprobe.DomainEvidenceBinding) bool {
	return a.Key == b.Key && a.LeaseGeneration == b.LeaseGeneration && a.PolicyGeneration == b.PolicyGeneration && a.Version == b.Version && a.StartedAt.Equal(b.StartedAt) && a.Deadline.Equal(b.Deadline)
}

// The store holds at most one current window, with its own high-water mark
// until process exit. Cross-binding or same-start replacements are rejected;
// only a strictly later window can supersede the recorded binding. An ended
// or withdrawn window cannot be published again.
func (s *localDomainObservationStore) selectWindow(b strictprobe.DomainEvidenceBinding) bool {
	if !s.recorded || b.StartedAt.After(s.win.binding.StartedAt) {
		s.recorded = true
		s.live = true
		s.win = domainWitnessWindow{binding: b}
		return true
	}
	return s.live && observationBindingSame(s.win.binding, b)
}
func (s *localDomainObservationStore) publish(ctx context.Context, b strictprobe.DomainEvidenceBinding, events []DomainObservationEvent) error {
	if !domainContext(ctx) {
		return strictprobe.ErrRoundUnavailable
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.clock()
	if !s.available(ctx) || !observationWindowCurrent(b, now) {
		return strictprobe.ErrRoundUnavailable
	}
	// Oversized batches cannot be represented faithfully. Tombstone an exact or
	// strictly later valid window rather than keep a potentially incomplete result.
	if len(events) > maxLocalDomainEvents {
		if s.selectWindow(b) {
			s.live = false
			s.win.events = nil
		}
		return strictprobe.ErrRoundUnavailable
	}
	// Validate the entire incoming batch before changing a current window.
	batch := make([]domainWitnessEvent, 0, len(events))
	for _, e := range events {
		if e.RuleID == 0 || e.RuleID > 256 || e.SampledAt.IsZero() || e.SampledAt.Before(b.StartedAt) || e.SampledAt.After(now) ||
			!e.SampledAt.Before(b.Deadline) || e.Outcome < DomainRuleRefused || e.Outcome > DomainExceptionAllowed {
			return strictprobe.ErrRoundUnavailable
		}
		batch = append(batch, domainWitnessEvent{rule: e.RuleID, at: e.SampledAt, kind: domainWitnessKind(e.Outcome)})
	}
	if !s.selectWindow(b) {
		return strictprobe.ErrRoundUnavailable
	}
	// Preserve both categories, counterevidence, and earlier accepted
	// sample times. Duplicate replay is idempotent. If bounded storage
	// cannot hold a complete update, withdraw rather than hide evidence.
	for _, e := range batch {
		duplicate := false
		for _, prev := range s.win.events {
			if prev.rule == e.rule && prev.kind == e.kind && prev.at.Equal(e.at) {
				duplicate = true
				break
			}
		}
		if !duplicate {
			s.win.events = append(s.win.events, e)
		}
		if len(s.win.events) > maxLocalDomainEvents {
			s.live = false
			s.win.events = nil
			return strictprobe.ErrRoundUnavailable
		}
	}
	var denied, controls int
	for _, e := range s.win.events {
		switch e.kind {
		case witnessRuleRefused, witnessRuleAllowed:
			denied++
		case witnessControlPassed, witnessControlRejected:
			controls++
		}
	}
	if denied > 512 || controls > 512 {
		s.live = false
		s.win.events = nil
		return strictprobe.ErrRoundUnavailable
	}
	return nil
}
func (s *localDomainObservationStore) withdraw(ctx context.Context, b strictprobe.DomainEvidenceBinding) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.available(ctx) {
		return strictprobe.ErrRoundUnavailable
	}
	if s.recorded && observationBindingSame(s.win.binding, b) {
		s.live = false
		s.win.events = nil
		return nil
	}
	// A source may explicitly withdraw a new, currently valid round even
	// before publishing its first event. This still records a tombstone.
	if !observationWindowCurrent(b, s.clock()) || !s.selectWindow(b) {
		return strictprobe.ErrRoundUnavailable
	}
	s.live = false
	s.win.events = nil
	return nil
}
func (r *domainObservationReadOnly) readExistingDomainRound(ctx context.Context) (domainWitnessWindow, bool, error) {
	var empty domainWitnessWindow
	if r == nil || r.s == nil {
		return empty, false, strictprobe.ErrRoundUnavailable
	}
	s := r.s
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.available(ctx) {
		return empty, false, strictprobe.ErrRoundUnavailable
	}
	if !s.live {
		return empty, false, nil
	}
	if !observationWindowCurrent(s.win.binding, s.clock()) {
		// Keep the binding as a tombstone; never restore expired observations.
		s.live = false
		s.win.events = nil
		return empty, false, nil
	}
	return domainWitnessWindow{binding: s.win.binding, events: append([]domainWitnessEvent(nil), s.win.events...)}, true, nil
}
