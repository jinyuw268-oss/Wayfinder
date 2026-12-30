//go:build linux

package strictproxy

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"sync"
	"time"

	"github.com/miekg/dns"
	"wayfinder/internal/ports"
	dp "wayfinder/internal/strictpolicy/domainpolicy"
	"wayfinder/internal/strictprobe"
)

// The observer has no editing, installation or reporting capabilities. It
// owns the original exchanges and can publish only through the registrar.
type privateDomainQueries struct {
	mu        sync.Mutex
	registrar *DomainDNSExchangeRegistrar
	life      context.Context
	zone      string
	batch     *strictprobe.DomainSampleBatch
	measuring bool
}

// NewLocalDomainObserver connects the independent observer only to a real
// fixed Linux profile selected locally before startup. It cannot select the
// device, network, target, zone, or read a user-supplied desired outcome.
func NewLocalDomainObserver(ctx context.Context, h *ports.Hub) (string, *DomainDNSExchangeSource, error) {
	if !domainContext(ctx) || h == nil {
		return "", nil, errDomainOwner
	}
	authority, err := ports.Lookup[LocalRoundAuthority](h)
	a, ok := authority.(*linuxRoundAuthority)
	if err != nil || !ok || a == nil || a.identity == nil || a.domainQueries != nil || a.p.Profile.Zone == "" || !idPattern.MatchString(a.p.Device) {
		return "", nil, errDomainOwner
	}
	owner := &privateDomainQueries{zone: a.p.Profile.Zone}
	src, err := NewDomainDNSExchangeSource(ctx, owner)
	if err != nil {
		return "", nil, errDomainOwner
	}
	a.domainQueries = owner
	return a.p.Device, src, nil
}

// CheckScope describes only the same immutable local target that Acquire can use.
func (a *linuxRoundAuthority) CheckScope(device, node string) (bool, bool) {
	a = a.forDevice(device, node)
	if a == nil {
		return false, false
	}
	return !a.p.Target.Expected.IsValid(), true
}

// The lease gate stays installed after withdrawal. It must not downgrade to
// the lease-free preview if a private observer subsequently goes away.
func (a *linuxRoundAuthority) HasDomainObservation() bool {
	return a != nil && a.domainQueries != nil
}

func (d *privateDomainQueries) BindLocalDNSExchange(ctx context.Context, r *DomainDNSExchangeRegistrar) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !domainContext(ctx) || r == nil || d.registrar != nil {
		return errDomainOwner
	}
	d.registrar = r
	d.life = ctx
	return nil
}
func (d *privateDomainQueries) current() (*DomainDNSExchangeRegistrar, context.Context) {
	if d == nil {
		return nil, nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if !domainContext(d.life) {
		return nil, nil
	}
	return d.registrar, d.life
}
func domainQueryOwner(ctx context.Context, k dp.ActivationKey) *privateDomainQueries {
	if !domainContext(ctx) {
		return nil
	}
	auth, e := ports.Use[LocalRoundAuthority](ctx)
	a, ok := auth.(*linuxRoundAuthority)
	if e != nil || !ok || a == nil || a.p.Device != k.Device || a.p.Node != k.ActiveNode {
		return nil
	}
	if r, _ := a.domainQueries.current(); r == nil {
		return nil
	}
	return a.domainQueries
}

func domainQuestionPair(plan *dp.LocalPlan, id uint16, rule dp.Rule, zone string) ([]byte, []byte, bool) {
	if plan == nil || id == 0 {
		return nil, nil, false
	}
	var nonce [12]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return nil, nil, false
	}
	prefix := hex.EncodeToString(nonce[:]) + "."
	name := rule.Name
	typ := uint16(dns.TypeA)
	if rule.Scope == dp.Descendants {
		name = prefix + name
		typ = dns.TypeAAAA
	}
	control := prefix + zone
	if match := plan.MatchDNSName(name); match.Outcome != dp.WouldDeny || match.RuleID != id || plan.MatchDNSName(control).Outcome != dp.Unmatched {
		return nil, nil, false
	}
	var ask, adjacent dns.Msg
	ask.SetQuestion(dns.Fqdn(name), typ)
	adjacent.SetQuestion(dns.Fqdn(control), typ)
	a, err := ask.Pack()
	if err != nil {
		return nil, nil, false
	}
	b, err := adjacent.Pack()
	return a, b, err == nil
}

func (d *privateDomainQueries) measure(ctx context.Context, b strictprobe.DomainEvidenceBinding, plan *dp.LocalPlan, socket *domainQuerySocket, valid func() bool, reader domainWitnessReader) {
	registrar, life := d.current()
	if registrar == nil || plan == nil || socket == nil || !domainDNSExchangeCurrent(b, time.Now()) || valid == nil {
		return
	}
	// Bound extra work and leave time for the mandatory post-sample pin. If
	// exhausted, unmeasured rules remain unknown. No retries or background loop.
	until, ok := ctx.Deadline()
	if !ok {
		return
	}
	if b.Deadline.Before(until) {
		until = b.Deadline
	}
	until = until.Add(-250 * time.Millisecond)
	if cap := time.Now().Add(3 * time.Second); cap.Before(until) {
		until = cap
	}
	call, cancel := context.WithDeadline(ctx, until)
	stop := context.AfterFunc(life, cancel)
	defer func() { stop(); cancel() }()
	// Only explicit measurements advance the cursor. Before opening the next
	// exchange window, re-read the previous one while its owner is still live.
	rules := plan.KernelRules().Rules
	if len(rules) == 0 || len(rules) > 256 || call.Err() != nil || !valid() {
		return
	}
	d.mu.Lock()
	if d.measuring || d.batch != nil && !b.StartedAt.After(d.batch.Binding.StartedAt) {
		d.mu.Unlock()
		return
	}
	old := d.batch
	d.batch, d.measuring = nil, true
	d.mu.Unlock()
	defer func() {
		d.mu.Lock()
		d.measuring = false
		d.mu.Unlock()
	}()
	if old != nil && !registrar.batchLive(call, old.Binding) {
		old = nil
	}
	batch, start := nextDomainBatch(call, b, len(rules), old, reader)
	for i := start; i < min(len(rules), start+32); i++ {
		if call.Err() != nil || life.Err() != nil || !valid() {
			break
		}
		rule := rules[i]
		id := uint16(i + 1)
		batch.Selected = append(batch.Selected, id)
		match, adjacent, ok := domainQuestionPair(plan, id, rule, d.zone)
		if !ok {
			continue
		}
		first, second, e := registrar.Prepare(call, b, plan, id, match, adjacent)
		clear(match)
		clear(adjacent)
		if e != nil {
			break
		}
		for _, handle := range []*DomainDNSExchange{first, second} {
			question, e := handle.Start(call)
			if e != nil {
				break
			}
			raw, e := socket.exchange(call, question, valid)
			clear(question)
			if e != nil {
				clear(raw)
				break
			}
			e = handle.Complete(call, raw)
			clear(raw)
			if e != nil {
				break
			}
		}
	}
	if ctx.Err() != nil || life.Err() != nil || !valid() {
		_ = registrar.Withdraw(context.Background(), b)
		return
	}
	if len(batch.Selected) != 0 && registrar.batchLive(ctx, b) {
		trimSelected(batch)
		d.mu.Lock()
		d.batch = batch
		d.mu.Unlock()
	}
}

// Kept separate from ReadDomainEvidence. Re-reading an existing report never
// replays the questions. Recheck the exact current receipt before every write
// and after every read, outside manager locks.
func (o *linuxFixedOwner) SampleDomainPolicy(ctx context.Context, q strictprobe.DomainRoundQuery) {
	if !o.Ready(ctx, q.Key) || o.a.domainQueries == nil || q.LeaseGeneration == 0 {
		return
	}
	srv, err := ports.Use[service](ctx)
	m, ok := srv.(*manager)
	if err != nil || !ok || m == nil {
		return
	}
	s, err := o.domainEvidenceSnapshot(ctx, m, q)
	if err != nil || s.installation == nil || s.reader == nil || s.plan == nil {
		return
	}
	report, ok := o.pin.instance.appliedDomain.(*linuxDomainChannel)
	if !ok || report == nil || report.queries == nil {
		return
	}
	valid := func() bool {
		if !o.Ready(ctx, q.Key) || !domainDNSExchangeCurrent(s.configuration.Binding, time.Now()) {
			return false
		}
		now, e := o.domainEvidenceSnapshot(ctx, m, q)
		if e != nil || now.configuration != s.configuration || now.approved != s.approved || !sameDomainInstance(now.held, s.held) {
			return false
		}
		now.confirmHeld(ctx)
		return now.installation != nil && *now.installation == *s.installation && o.Ready(ctx, q.Key)
	}
	o.a.domainQueries.measure(ctx, s.configuration.Binding, s.plan, report.queries, valid, s.reader)
}
