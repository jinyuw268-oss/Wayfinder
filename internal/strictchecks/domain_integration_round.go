package strictchecks

import (
	"context"
	"strconv"
	"strings"
	"sync"
	"time"

	"wayfinder/internal/strictprobe"
)

// domainRoundProjection keeps bounded completion-time witness identities.
// It never retains raw witness payloads or sends a measurement.
type domainRoundProjection struct {
	engine          *strictprobe.RoundEngine
	query           strictprobe.DomainRoundQuery
	config          strictprobe.DomainConfiguration
	installation    strictprobe.DomainInstallation
	hasInstallation bool
	// Revalidation only removes support from completed views. The mutex
	// orders view masking across concurrent reads, not adapter calls.
	mu                sync.Mutex
	invalid           bool
	denials, controls []domainReadProof
}

func sameDomainEvidenceBinding(a, b strictprobe.DomainEvidenceBinding) bool {
	return a.Key == b.Key && a.LeaseGeneration == b.LeaseGeneration &&
		a.PolicyGeneration == b.PolicyGeneration && a.Version == b.Version &&
		a.StartedAt.Equal(b.StartedAt) && a.Deadline.Equal(b.Deadline)
}

func sameDomainRead(p *domainRoundProjection, next strictprobe.DomainRoundEvidence) bool {
	if p == nil || next.Configuration == nil {
		return false
	}
	a, b := p.config, *next.Configuration
	if a.Present != b.Present || a.Inapplicable != b.Inapplicable || a.Configured != b.Configured || a.Exceptions != b.Exceptions || !sameDomainEvidenceBinding(a.Binding, b.Binding) {
		return false
	}
	if (next.Installation != nil) != p.hasInstallation {
		return false
	}
	if !p.hasInstallation {
		return true
	}
	c, d := p.installation, *next.Installation
	return c.Active == d.Active && c.Confirmed == d.Confirmed && sameDomainEvidenceBinding(c.Binding, d.Binding)
}

func (c *Coordinator) collectDomainRows(ctx context.Context, q strictprobe.DomainRoundQuery, w *Worker, engine *strictprobe.RoundEngine, base []Observation) ([]Observation, *domainRoundProjection) {
	// Existing local preview without an independent current lease stays as it was.
	if q.LeaseGeneration == 0 {
		return base, nil
	}
	allow := func(pin context.Context, k strictprobe.RoundKey) bool {
		if k != q.Key || pin.Err() != nil || ctx.Err() != nil {
			return false
		}
		return c.withRun(pin, k.Device, k.Round, func(r *record, now time.Time) error {
			if w == nil || w.record != r || r.state != Pending || r.ctx.Err() != nil || r.run.Environment != Field ||
				r.owner.LeaseGeneration != q.LeaseGeneration || !now.Before(r.deadline) {
				return ErrDenied
			}
			return nil
		}) == nil
	}
	// Each read uses the same immutable guard and does not call the probe or take
	// coordinator mutexes across trusted adapter computation.
	evidence, found, err := engine.ReadDomainEvidence(ctx, q, allow)
	if err != nil || !found {
		evidence = strictprobe.DomainRoundEvidence{}
	}
	at := c.now().UTC()
	p := projectDomainEvidence(q, evidence, at, domainRowLimit)
	var current *domainRoundProjection
	if found && err == nil && evidence.Configuration != nil && len(p.Observations) > 0 {
		current = &domainRoundProjection{engine: engine, query: q, config: *evidence.Configuration}
		if evidence.Installation != nil {
			current.installation = *evidence.Installation
			current.hasInstallation = true
		}
		current.captureProofs(evidence, at, len(p.Rules))
	}
	return append(base, p.Observations...), current
}

func (c *Coordinator) refreshDomainRead(ctx context.Context, p *domainRoundProjection, v *View) error {
	if p == nil || v.Gateway == nil {
		return nil
	}
	q := p.query
	confirm := func(pinned context.Context, k strictprobe.RoundKey) bool {
		if k != q.Key || pinned.Err() != nil {
			return false
		}
		return c.withRun(pinned, k.Device, k.Round, func(r *record, _ time.Time) error {
			if r.state != Completed || r.domain != p || r.owner.LeaseGeneration != q.LeaseGeneration {
				return ErrDenied
			}
			return nil
		}) == nil
	}
	fresh, present, readErr := p.engine.ReadDomainEvidence(ctx, q, confirm)
	// A revoked round must not return an older view after the adapter read.
	if !confirm(ctx, q.Key) {
		return ErrDenied
	}
	p.revalidate(v.Gateway.Observations, fresh, readErr == nil && present, c.now().UTC())
	return nil
}

// revalidate never projects positive evidence first seen during a read. It
// can only preserve or remove originally supported rows and count values.
func (p *domainRoundProjection) revalidate(rows []Observation, fresh strictprobe.DomainRoundEvidence, present bool, at time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.invalid = p.invalid || !present || !validDomainEvidenceQuery(p.query, at) || !sameDomainRead(p, fresh)
	if !p.invalid && !p.config.Present && (fresh.Batch != nil || len(fresh.IndependentDenials) != 0 || len(fresh.AdjacentControls) != 0) {
		p.invalid = true
	}
	if !p.invalid {
		history := readDomainBatch(p.config.Binding, fresh.Batch, min(len(p.denials), len(p.controls)), at)
		p.recheckProofs(fresh.IndependentDenials, p.denials, history, false, at)
		p.recheckProofs(fresh.AdjacentControls, p.controls, history, true, at)
	}
	for i := range rows {
		row := &rows[i]
		if !domainTelemetry(row.ID) {
			continue
		}
		if p.invalid {
			maskDomainRow(row, Unknown, "uncorrelated")
			continue
		}
		id := strings.TrimPrefix(row.ID, domainPrefix)
		if id == "verified_denied_count" {
			if domainProofLost(p.denials) || domainProofLost(p.controls) {
				maskDomainRow(row, Unknown, "uncorrelated")
			}
			continue
		}
		for _, group := range []struct {
			prefix string
			proofs []domainReadProof
		}{
			{"rule_match_", p.denials}, {"control_match_", p.controls},
		} {
			ord, ok := strings.CutPrefix(id, group.prefix)
			if !ok {
				continue
			}
			j, err := strconv.Atoi(ord)
			if err != nil || j < 1 || j > len(group.proofs) {
				continue
			}
			switch group.proofs[j-1].loss {
			case domainProofMissing:
				maskDomainRow(row, Unverified, "uncorrelated")
			case domainProofMismatch:
				maskDomainRow(row, Failed, "mismatch")
				row.Observed = []byte("false")
			}
		}
	}
}

func maskDomainRow(row *Observation, st Status, reason string) {
	row.Status, row.Reason = st, reason
	row.Observed, row.Expected = nil, nil
}
