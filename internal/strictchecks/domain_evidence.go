package strictchecks

import (
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"wayfinder/internal/strictprobe"
)

const domainPrefix = "gateway.telemetry."
const maxDomainRules = 256
const maxDomainFacts = 16 * maxDomainRules

// DomainProjection holds the budgeted display rows alongside complete ordinal
// coverage. Complete reports full evidence coverage, not a positive verdict.
type DomainProjection struct {
	Observations []Observation
	Complete     bool
	Rules        []DomainRuleResult
}

type DomainRuleResult struct {
	RuleID                          uint16
	Denied, ControlPassed, Conflict bool
}

type domainFactState struct {
	yes, no, conflict, expired bool
	skipped, attempted         bool
	prior                      strictprobe.DomainEvidenceBinding
	latest                     time.Time
}

func validDomainEvidenceQuery(q strictprobe.DomainRoundQuery, at time.Time) bool {
	k := q.Key
	return k.Device != "" && k.Round != "" && k.Node != "" && k.Direction != "" && k.Target != "" &&
		len(k.Device) <= 192 && len(k.Round) <= 192 && len(k.Node) <= 192 && len(k.Direction) <= 192 &&
		len(k.Target) <= 192 && k.Config != 0 && k.Instance != 0 && q.LeaseGeneration != 0 &&
		!q.StartedAt.IsZero() && q.Deadline.After(q.StartedAt) &&
		q.Deadline.Sub(q.StartedAt) <= MaxWindow && !at.Before(q.StartedAt) && at.Before(q.Deadline)
}

func domainScopeMatches(q strictprobe.DomainRoundQuery, b strictprobe.DomainEvidenceBinding) bool {
	return q.Key == b.Key && q.LeaseGeneration == b.LeaseGeneration &&
		q.StartedAt.Equal(b.StartedAt) && q.Deadline.Equal(b.Deadline)
}

func sameDomainPolicy(q strictprobe.DomainRoundQuery, expected, b strictprobe.DomainEvidenceBinding) bool {
	return domainScopeMatches(q, b) && expected.PolicyGeneration == b.PolicyGeneration && expected.Version == b.Version
}

// domainReadProof identifies one originally accepted fact in its typed
// category. The common scope and policy binding are pinned by the projection.
type domainReadProof struct {
	at       time.Time
	observed bool
	loss     domainProofLoss
	prior    strictprobe.DomainEvidenceBinding
}

type domainProofLoss uint8

const (
	domainProofMissing domainProofLoss = iota + 1
	domainProofMismatch
)

func domainProofLost(proofs []domainReadProof) bool {
	for _, p := range proofs {
		if p.loss != 0 {
			return true
		}
	}
	return false
}

func (p *domainRoundProjection) captureProofs(e strictprobe.DomainRoundEvidence, at time.Time, n int) {
	if n == 0 || !p.hasInstallation || !p.installation.Confirmed ||
		p.installation.Active != p.config.Configured || !sameDomainPolicy(p.query, p.config.Binding, p.installation.Binding) ||
		len(e.IndependentDenials) > maxDomainFacts || len(e.AdjacentControls) > maxDomainFacts {
		return
	}
	capture := func(facts []domainFactState) []domainReadProof {
		proofs := make([]domainReadProof, n)
		for i, f := range facts {
			if !f.conflict && (f.yes || f.no) {
				proofs[i] = domainReadProof{at: f.latest, observed: f.yes, prior: f.prior}
			}
		}
		return proofs
	}
	denied, control := pairedDomainFacts(p.query, p.config.Binding, e, at, n)
	p.denials, p.controls = capture(denied), capture(control)
}

func (p *domainRoundProjection) recheckProofs(facts []strictprobe.DomainRuleFact, proofs []domainReadProof, history []domainBatchEntry, controls bool, at time.Time) {
	var seen [maxDomainRules]bool
	if len(facts) <= maxDomainFacts {
		for i, entry := range history {
			old := &proofs[i]
			if entry.prior == nil || old.prior.Key.Round == "" {
				continue
			}
			f := entry.prior.Denial
			if controls {
				f = entry.prior.Control
			}
			if !sameDomainEvidenceBinding(f.Binding, old.prior) || !f.SampledAt.Equal(old.at) {
				continue
			}
			if f.Observed != old.observed {
				old.loss = domainProofMismatch
			}
			seen[i] = true
		}
		for _, f := range facts {
			if f.RuleID == 0 || int(f.RuleID) > len(proofs) || !sameDomainPolicy(p.query, p.config.Binding, f.Binding) ||
				!validDomainFactTime(p.query, at, f.SampledAt) {
				continue
			}
			i := f.RuleID - 1
			old := &proofs[i]
			if old.at.IsZero() {
				continue
			}
			if f.Contradiction || f.Observed != old.observed {
				old.loss = domainProofMismatch
			} else if old.prior.Key.Round == "" && f.SampledAt.Equal(old.at) {
				seen[i] = true
			}
		}
	}
	for i := range proofs {
		if !proofs[i].at.IsZero() && proofs[i].loss == 0 && !seen[i] {
			proofs[i].loss = domainProofMissing
		}
	}
}

func validDomainFactTime(q strictprobe.DomainRoundQuery, at, sampled time.Time) bool {
	return !sampled.IsZero() && !sampled.Before(q.StartedAt) && sampled.Before(q.Deadline) && !sampled.After(at)
}

func collectDomainFacts(q strictprobe.DomainRoundQuery, expected strictprobe.DomainEvidenceBinding, at time.Time, inputs []strictprobe.DomainRuleFact, n int) []domainFactState {
	out := make([]domainFactState, n)
	for _, f := range inputs {
		if f.RuleID == 0 || int(f.RuleID) > n || !sameDomainPolicy(q, expected, f.Binding) {
			continue
		}
		p := &out[f.RuleID-1]
		if !validDomainFactTime(q, at, f.SampledAt) {
			p.expired = true
			continue
		}
		p.yes = p.yes || f.Observed
		p.no = p.no || !f.Observed
		p.conflict = p.conflict || f.Contradiction || (p.yes && p.no)
		if f.SampledAt.After(p.latest) {
			p.latest = f.SampledAt
		}
	}
	return out
}

func domainSummary(id string, source Source, status Status, reason string, at time.Time, count int) Observation {
	o := Observation{ID: domainPrefix + id, Source: source, Status: status, Reason: reason, ObservedAt: stamp(at)}
	if status == Observed {
		o.Observed = json.RawMessage(strconv.Itoa(count))
	}
	return o
}

func domainRuleRow(kind string, rule int, at time.Time, state domainFactState) Observation {
	ordinal := strconv.Itoa(1000 + rule)
	o := Observation{ID: domainPrefix + kind + ordinal[1:], Source: GatewayMeasured,
		Status: Unverified, Reason: "uncorrelated", ObservedAt: stamp(at)}
	switch {
	case state.conflict || state.no:
		o.Status, o.Reason, o.Observed = Failed, "mismatch", json.RawMessage("false")
	case state.yes:
		o.Status, o.Reason, o.Observed = Passed, "check_confirmed", json.RawMessage("true")
		if kind == "rule_match_" {
			o.Reason = "blocking_observed"
		}
	case state.expired:
		o.Reason = "expired"
	case state.skipped:
		o.Status, o.Reason = NotTested, "not_run"
	case state.attempted:
		o.Reason = "no_receipt"
	}
	if state.prior.Key.Round != "" {
		// The public timestamp identifies this round's verification of the
		// retained pair. The proof keeps its original sample time and expiry.
		o.Reason = "prior_confirmed"
		if o.Status == Failed {
			o.Reason = "prior_mismatch"
		}
	} else if !state.latest.IsZero() {
		o.ObservedAt = stamp(state.latest)
	}
	return o
}

// EvaluateDomainEvidence does not modify its inputs or authorize a round.
// available is the remaining report budget after existing observations and
// path-witness reserves. Rule pairs are emitted together or omitted together.
func EvaluateDomainEvidence(q strictprobe.DomainRoundQuery, evidence strictprobe.DomainRoundEvidence, at time.Time, available int) DomainProjection {
	return projectDomainEvidence(q, evidence, at, min(available, MaxObservations))
}

func projectDomainEvidence(q strictprobe.DomainRoundQuery, evidence strictprobe.DomainRoundEvidence, at time.Time, available int) DomainProjection {
	var p DomainProjection
	if !validDomainEvidenceQuery(q, at) {
		return p
	}
	available = max(0, min(available, domainRowLimit))
	summary := [4]Observation{
		domainSummary("configured_count", Configuration, Unknown, "uncorrelated", at, 0),
		domainSummary("active_count", Configuration, Unknown, "uncorrelated", at, 0),
		domainSummary("exception_count", Configuration, Unknown, "uncorrelated", at, 0),
		domainSummary("verified_denied_count", GatewayMeasured, Unknown, "uncorrelated", at, 0),
	}

	cfg := evidence.Configuration
	if cfg == nil || !domainScopeMatches(q, cfg.Binding) || cfg.Inapplicable != strings.HasPrefix(q.Key.Node, "pair:") ||
		cfg.Inapplicable && (cfg.Present || cfg.Binding.PolicyGeneration != 0) {
		p.Observations = summary[:min(available, len(summary))]
		return p
	}
	if !cfg.Present {
		// A trusted empty snapshot and contradictory claimed installation or
		// observations cannot both describe this round's current policy.
		if cfg.Configured == 0 && cfg.Exceptions == 0 && cfg.Binding.Version == "" &&
			evidence.Installation == nil && evidence.Batch == nil && len(evidence.IndependentDenials) == 0 && len(evidence.AdjacentControls) == 0 {
			for i := range summary {
				summary[i].Status = NotApplicable
				summary[i].Reason = "policy_absent"
				if cfg.Inapplicable {
					summary[i].Reason = "policy_not_applicable"
				}
			}
			p.Complete = available >= len(summary)
		}
		p.Observations = summary[:min(available, len(summary))]
		return p
	}
	if cfg.Binding.PolicyGeneration == 0 || cfg.Binding.Version == "" || len(cfg.Binding.Version) > 192 ||
		int(cfg.Configured)+int(cfg.Exceptions) > maxDomainRules || (cfg.Configured == 0 && cfg.Exceptions != 0) {
		p.Observations = summary[:min(available, len(summary))]
		return p
	}

	n := int(cfg.Configured)
	summary[0] = domainSummary("configured_count", Configuration, Observed, "value_read", at, n)
	summary[2] = domainSummary("exception_count", Configuration, Observed, "value_read", at, int(cfg.Exceptions))
	inst := evidence.Installation
	installed := inst != nil && inst.Confirmed && sameDomainPolicy(q, cfg.Binding, inst.Binding) && int(inst.Active) <= n
	if installed {
		summary[1] = domainSummary("active_count", Configuration, Observed, "value_read", at, int(inst.Active))
	}
	// A count alone cannot identify an active subset. Don't ascribe
	// individual denial evidence to a partially installed policy.
	trustedFacts := installed && inst.Active == cfg.Configured &&
		len(evidence.IndependentDenials) <= maxDomainFacts && len(evidence.AdjacentControls) <= maxDomainFacts

	var denied, control []domainFactState
	if trustedFacts {
		denied, control = pairedDomainFacts(q, cfg.Binding, evidence, at, n)
	}
	p.Rules = make([]DomainRuleResult, n)
	fit := min(n, max(0, available-len(summary))/2)
	covered := trustedFacts && n > 0
	verified := 0
	pairs := make([]Observation, 0, fit*2)
	for i := range p.Rules {
		d, c := domainFactState{}, domainFactState{}
		if trustedFacts {
			d, c = denied[i], control[i]
		}
		result := DomainRuleResult{RuleID: uint16(i + 1), Denied: d.yes && !d.conflict, ControlPassed: c.yes && !c.conflict, Conflict: d.conflict || c.conflict}
		p.Rules[i] = result
		if result.Denied && result.ControlPassed && !result.Conflict {
			verified++
		}
		if result.Conflict || !(d.yes || d.no) || !(c.yes || c.no) {
			covered = false
		}
		if i < fit {
			pairs = append(pairs, domainRuleRow("rule_match_", i+1, at, d), domainRuleRow("control_match_", i+1, at, c))
		}
	}
	switch {
	case fit < n:
		summary[3].Reason = "unsupported"
	case covered || verified > 0:
		// Zero is a measured value only if every rule actually had both
		// kinds of current, noncontradictory evidence.
		summary[3] = domainSummary("verified_denied_count", GatewayMeasured, Observed, "rule_counters", at, verified)
	}
	p.Observations = append(summary[:min(available, len(summary)):min(available, len(summary))], pairs...)
	p.Complete = covered && fit == n && available >= len(summary)
	return p
}
