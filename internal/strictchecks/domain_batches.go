package strictchecks

import (
	"time"

	"wayfinder/internal/strictprobe"
)

// A prior pair is admissible only from one original window. Mixing a new
// denial with an earlier control (or vice versa) is never sufficient.
func validPreviousPair(current strictprobe.DomainEvidenceBinding, pair strictprobe.DomainSamplePair, at time.Time) bool {
	d, c := pair.Denial, pair.Control
	prev := d.Binding
	old := strictprobe.DomainRoundQuery{Key: prev.Key, LeaseGeneration: prev.LeaseGeneration, StartedAt: prev.StartedAt, Deadline: prev.Deadline}
	return d.RuleID == c.RuleID && !d.Contradiction && !c.Contradiction &&
		sameDomainEvidenceBinding(prev, c.Binding) && prev.BatchScope() == current.BatchScope() &&
		prev.Key.Round != current.Key.Round && prev.StartedAt.Before(current.StartedAt) &&
		validDomainEvidenceQuery(old, at) && validDomainFactTime(old, current.StartedAt, d.SampledAt) &&
		validDomainFactTime(old, current.StartedAt, c.SampledAt)
}

// readDomainBatch validates the ordinal partition before using history or
// classifying a missing reply. A malformed batch cannot create evidence.
func readDomainBatch(cur strictprobe.DomainEvidenceBinding, batch *strictprobe.DomainSampleBatch, n int, at time.Time) []domainBatchEntry {
	if batch == nil || n < 1 || n > maxDomainRules || !sameDomainEvidenceBinding(cur, batch.Binding) ||
		len(batch.Selected) < 1 || len(batch.Selected) > 32 || len(batch.Selected)+len(batch.Unanswered)+len(batch.Previous) > n {
		return nil
	}
	out := make([]domainBatchEntry, n)
	add := func(id uint16, prior *strictprobe.DomainSamplePair) bool {
		if id == 0 || int(id) > n || out[id-1].attempted {
			return false
		}
		out[id-1] = domainBatchEntry{attempted: true, prior: prior}
		return true
	}
	for _, ids := range [][]uint16{batch.Selected, batch.Unanswered} {
		for _, id := range ids {
			if !add(id, nil) {
				return nil
			}
		}
	}
	for i := range batch.Previous {
		pair := &batch.Previous[i]
		if !add(pair.Denial.RuleID, pair) {
			return nil
		}
		if !validPreviousPair(cur, *pair, at) {
			out[pair.Denial.RuleID-1].prior = nil
		}
	}
	return out
}

type domainBatchEntry struct {
	attempted bool
	prior     *strictprobe.DomainSamplePair
}

func pairedDomainFacts(q strictprobe.DomainRoundQuery, b strictprobe.DomainEvidenceBinding, e strictprobe.DomainRoundEvidence, at time.Time, n int) ([]domainFactState, []domainFactState) {
	denied := collectDomainFacts(q, b, at, e.IndependentDenials, n)
	control := collectDomainFacts(q, b, at, e.AdjacentControls, n)
	for i, entry := range readDomainBatch(b, e.Batch, n, at) {
		if entry.prior != nil && denied[i] == (domainFactState{}) && control[i] == (domainFactState{}) {
			copyFact := func(f strictprobe.DomainRuleFact) domainFactState {
				return domainFactState{yes: f.Observed, no: !f.Observed, latest: f.SampledAt, prior: f.Binding}
			}
			denied[i], control[i] = copyFact(entry.prior.Denial), copyFact(entry.prior.Control)
		}
		for _, fact := range []*domainFactState{&denied[i], &control[i]} {
			if !entry.attempted {
				fact.skipped = true
			} else {
				fact.attempted = true
			}
		}
	}
	return denied, control
}
