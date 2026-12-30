//go:build linux

package strictproxy

import (
	"context"

	"wayfinder/internal/ports"
	dp "wayfinder/internal/strictpolicy/domainpolicy"
	"wayfinder/internal/strictprobe"
)

type domainEvidenceSnapshot struct {
	plan          *dp.LocalPlan
	configuration strictprobe.DomainConfiguration
	installation  *strictprobe.DomainInstallation
	reader        domainWitnessReader
	held          instance
	approved      dp.ActivationReceipt
}

func (o *linuxFixedOwner) domainEvidenceSnapshot(ctx context.Context, m *manager, q strictprobe.DomainRoundQuery) (domainEvidenceSnapshot, error) {
	var empty domainEvidenceSnapshot
	if !m.pinCheckRead(ctx) {
		return empty, strictprobe.ErrRoundUnavailable
	}
	defer m.unpinCheckRead()
	v := m.entries[q.Key.Device]
	if v == nil || !sameDomainInstance(v.session, o.pin.instance) || v.fieldGeneration != q.LeaseGeneration ||
		!m.now().Before(v.lease) || v.domain.uncertain || ctx.Err() != nil {
		return empty, strictprobe.ErrRoundUnavailable
	}
	// A device that never required a domain policy has a known, empty one.
	// Anything that was or may be required stays unavailable instead.
	unconfigured := domainEvidenceSnapshot{configuration: strictprobe.DomainConfiguration{Binding: strictprobe.DomainEvidenceBinding{
		Key: q.Key, LeaseGeneration: q.LeaseGeneration, StartedAt: q.StartedAt, Deadline: q.Deadline,
	}}}
	owner := m.domainSource
	if owner == nil {
		if v.domain.required || v.domain.fenceUnknown {
			return empty, strictprobe.ErrRoundUnavailable
		}
		return unconfigured, nil
	}
	sel, ok := owner.(domainActivationSelection)
	if !ok {
		return empty, strictprobe.ErrRoundUnavailable
	}
	k, sticky, exact := sel.DomainSelectedKey(q.Key.Device, q.Key.Node, q.Key.Config)
	if !exact {
		if sticky || v.domain.required || v.domain.fenceUnknown {
			return empty, strictprobe.ErrRoundUnavailable
		}
		return unconfigured, nil
	}
	if k.Device != q.Key.Device || k.ActiveNode != q.Key.Node || k.Config != q.Key.Config {
		return empty, strictprobe.ErrRoundUnavailable
	}
	p, err := owner.DomainSnapshot(ctx, k)
	if err != nil || !p.Known || p.Key != k {
		return empty, strictprobe.ErrRoundUnavailable
	}
	binding := strictprobe.DomainEvidenceBinding{
		Key: q.Key, LeaseGeneration: q.LeaseGeneration, PolicyGeneration: p.Generation, StartedAt: q.StartedAt, Deadline: q.Deadline,
	}
	cfg := strictprobe.DomainConfiguration{Binding: binding, Present: p.Required}
	if !p.Required {
		if p.Plan != nil || v.domain.required {
			return empty, strictprobe.ErrRoundUnavailable
		}
		return domainEvidenceSnapshot{configuration: cfg}, nil
	}
	if !domainReceiptMatches(p, v.domain.receipt) || !sameDomainInstance(v.domain.last, v.session) ||
		!owner.DomainReceiptCurrent(ctx, v.domain.receipt) {
		return empty, strictprobe.ErrRoundUnavailable
	}
	rules, exceptions := p.Plan.Counters()
	if rules < 1 || rules > 256 || exceptions < 0 || rules+exceptions > 256 {
		return empty, strictprobe.ErrRoundUnavailable
	}
	cfg.Binding.Version = p.Plan.Version()
	cfg.Configured, cfg.Exceptions = uint16(rules), uint16(exceptions)
	return domainEvidenceSnapshot{configuration: cfg, installation: &strictprobe.DomainInstallation{
		Binding: cfg.Binding, Active: uint16(rules), Confirmed: true,
	}, reader: m.domainWitness, held: v.session, approved: v.domain.receipt, plan: p.Plan}, nil
}

// Read only the held runtime outside the manager lock. A still-current
// approval or a historical receipt is not a live applied-state reading.
func (s *domainEvidenceSnapshot) confirmHeld(ctx context.Context) {
	if s.installation == nil {
		return
	}
	w, e := readLocalDomainInstall(ctx, s.held)
	if e != nil || w.key != s.approved.Key || w.generation != s.approved.Generation || w.version != s.approved.Version {
		s.installation = nil
	}
}

func (o *linuxFixedOwner) ReadDomainEvidence(ctx context.Context, q strictprobe.DomainRoundQuery) (strictprobe.DomainRoundEvidence, error) {
	var empty strictprobe.DomainRoundEvidence
	if !o.Ready(ctx, q.Key) || q.LeaseGeneration == 0 {
		return empty, strictprobe.ErrRoundUnavailable
	}
	srv, err := ports.Use[service](ctx)
	m, ok := srv.(*manager)
	if err != nil || !ok || m == nil {
		return empty, strictprobe.ErrRoundUnavailable
	}
	before, err := o.domainEvidenceSnapshot(ctx, m, q)
	if err != nil {
		return empty, err
	}
	before.confirmHeld(ctx)
	var denied, controls []strictprobe.DomainRuleFact
	var batch *strictprobe.DomainSampleBatch
	if before.reader != nil && before.installation != nil {
		// Independent runtime witnesses already exist. No probe, network activity,
		// I/O under the manager lock, import or inferred DNS outcome.
		denied, controls, err = before.reader.ReadDomainWitnesses(ctx, q, before.configuration.Binding)
		if err != nil || len(denied) > 512 || len(controls) > 512 {
			return empty, strictprobe.ErrRoundUnavailable
		}
		denied = append([]strictprobe.DomainRuleFact(nil), denied...)
		controls = append([]strictprobe.DomainRuleFact(nil), controls...)
		batch = o.a.domainQueries.readBatch(ctx, before.configuration.Binding)
	}
	after, err := o.domainEvidenceSnapshot(ctx, m, q)
	if err == nil {
		after.confirmHeld(ctx)
	}
	if err != nil || before.configuration != after.configuration ||
		(before.installation == nil) != (after.installation == nil) ||
		before.installation != nil && *before.installation != *after.installation || !o.Ready(ctx, q.Key) {
		return empty, strictprobe.ErrRoundUnavailable
	}
	return strictprobe.DomainRoundEvidence{Configuration: &after.configuration, Installation: after.installation,
		IndependentDenials: denied, AdjacentControls: controls, Batch: batch}, nil
}
