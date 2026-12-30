//go:build linux

package strictproxy

import (
	"context"
	"slices"
	"time"

	"wayfinder/internal/strictprobe"
)

func (r *DomainDNSExchangeRegistrar) batchLive(ctx context.Context, b strictprobe.DomainEvidenceBinding) bool {
	if r == nil || r.source == nil {
		return false
	}
	s := r.source
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.available(ctx) && s.window != nil && !s.window.withdrawn &&
		sameDNSObservationBinding(s.window.binding, b) && domainDNSExchangeCurrent(b, time.Now())
}

// Before Prepare supersedes the preceding window, retain at most one
// complete independent pair per ordinal. The raw DNS messages never leave
// their original owner. Reads and unfinished attempts cannot add evidence.
func nextDomainBatch(ctx context.Context, b strictprobe.DomainEvidenceBinding, n int, old *strictprobe.DomainSampleBatch, reader domainWitnessReader) (*strictprobe.DomainSampleBatch, int) {
	next := &strictprobe.DomainSampleBatch{Binding: b}
	if old == nil || len(old.Selected) == 0 || reader == nil || n <= 0 || n > 256 ||
		old.Binding.BatchScope() != b.BatchScope() || !old.Binding.StartedAt.Before(b.StartedAt) ||
		old.Binding.Key.Round == b.Key.Round || !domainDNSExchangeCurrent(old.Binding, time.Now()) {
		return next, 0
	}
	prev := old.Binding
	q := strictprobe.DomainRoundQuery{Key: prev.Key, LeaseGeneration: prev.LeaseGeneration, StartedAt: prev.StartedAt, Deadline: prev.Deadline}
	denied, controls, err := reader.ReadDomainWitnesses(ctx, q, prev)
	if err != nil || ctx.Err() != nil || len(denied) > 512 || len(controls) > 512 {
		return next, 0
	}
	for _, pair := range old.Previous {
		if domainDNSExchangeCurrent(pair.Denial.Binding, time.Now()) {
			next.Previous = append(next.Previous, pair)
		}
	}
	next.Unanswered = slices.Clone(old.Unanswered)
	one := func(facts []strictprobe.DomainRuleFact, id uint16) (strictprobe.DomainRuleFact, bool) {
		var result strictprobe.DomainRuleFact
		for _, f := range facts {
			if f.RuleID != id {
				continue
			}
			if result.RuleID != 0 || f.Contradiction || !observationBindingSame(f.Binding, prev) ||
				f.SampledAt.Before(prev.StartedAt) || !f.SampledAt.Before(prev.Deadline) || f.SampledAt.After(b.StartedAt) {
				return strictprobe.DomainRuleFact{}, false
			}
			result = f
		}
		return result, result.RuleID != 0
	}
	for _, id := range old.Selected {
		d, okD := one(denied, id)
		c, okC := one(controls, id)
		if okD && okC {
			next.Previous = append(next.Previous, strictprobe.DomainSamplePair{Denial: d, Control: c})
		} else {
			next.Unanswered = append(next.Unanswered, id)
		}
	}
	return next, int(old.Selected[len(old.Selected)-1]) % n
}

// A fresh attempt always supersedes the earlier result, even on timeout.
func trimSelected(b *strictprobe.DomainSampleBatch) {
	b.Previous = slices.DeleteFunc(b.Previous, func(p strictprobe.DomainSamplePair) bool {
		return slices.Contains(b.Selected, p.Denial.RuleID)
	})
	b.Unanswered = slices.DeleteFunc(b.Unanswered, func(id uint16) bool {
		return slices.Contains(b.Selected, id)
	})
}

func (d *privateDomainQueries) readBatch(ctx context.Context, b strictprobe.DomainEvidenceBinding) *strictprobe.DomainSampleBatch {
	r, _ := d.current()
	if r == nil || !r.batchLive(ctx, b) {
		return nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.measuring || d.batch == nil || !observationBindingSame(d.batch.Binding, b) || !domainContext(d.life) {
		return nil
	}
	out := *d.batch
	out.Selected = slices.Clone(out.Selected)
	out.Previous = slices.Clone(out.Previous)
	out.Unanswered = slices.Clone(out.Unanswered)
	return &out
}
