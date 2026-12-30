package strictchecks

import (
	"encoding/json"
	"strconv"
	"strings"
	"time"
)

// IPv6Expectation is supplied only by an independent, scoped, protected
// observer. Unknown is deliberately the default for existing producers.
type IPv6Expectation uint8

const (
	IPv6PolicyUnknown IPv6Expectation = iota
	IPv6PolicyBlock
	IPv6PolicyApproved
)

const ipv6BlockRow = "gateway.egress.ipv6_block_observed"

type connectivityCase struct {
	id   string
	kind connectivityCheck
	want bool
}

type connectivityCheck uint8

const (
	expectBool connectivityCheck = iota
	expectDNSAddress
	expectMatchingExit
)

// Only these protected round facts can affect the network verdict. User/host
// preferences, manual scores, protection drills and presentation never enter.
var connectivityChecks = [...]connectivityCase{
	{"terminal.network.gateway_matches", expectBool, true},
	{"terminal.network.dns_matches", expectBool, true},
	{"terminal.dns.a_ipv4", expectDNSAddress, false},
	{"terminal.dns.fakeip", expectBool, false},
	{"gateway.dns.a_ipv4", expectDNSAddress, false},
	{"gateway.dns.fakeip", expectBool, false},
	{"gateway.dns.tcp53", expectBool, true},
	{"gateway.dns.udp53", expectBool, true},
	{"gateway.egress.https_ipv4", expectMatchingExit, false},
	{"gateway.egress.udp_ipv4", expectMatchingExit, false},
	{"terminal.egress.https_ipv4", expectMatchingExit, false},
	{"terminal.egress.udp_ipv4", expectMatchingExit, false},
}

type connectivityState struct{ incomplete, contradiction bool }

func (s *connectivityState) need(proven bool) {
	s.incomplete = s.incomplete || !proven
}

func (s *connectivityState) equal(proven, matching bool) {
	s.need(proven)
	s.contradiction = s.contradiction || (proven && !matching)
}

type connectivityFacts map[string]Observation

func connectivityRows(r *Report, start, end, now time.Time) connectivityFacts {
	rows := make(connectivityFacts)
	duplicates := make(map[string]bool)
	if r == nil {
		return rows
	}
	for _, o := range r.Observations {
		rule, known := knownCheck(o.ID)
		at, ok := utcTime(o.ObservedAt)
		if !known || !ok || at.Before(start) || at.After(end) || at.After(now) ||
			o.Source != rule.source || (o.Status != Observed && o.Status != Passed && o.Status != Failed && o.Status != NotApplicable) {
			continue
		}
		if _, seen := rows[o.ID]; seen {
			duplicates[o.ID] = true
		}
		rows[o.ID] = o
	}
	for id := range duplicates {
		delete(rows, id)
	}
	return rows
}

func (f connectivityFacts) bool(id string) (value, known bool) {
	o, known := f[id]
	if !known || o.Status == NotApplicable {
		return false, false
	}
	switch strings.TrimSpace(string(o.Observed)) {
	case "true":
		return true, true
	case "false":
		return false, true
	default:
		return false, false
	}
}

func (f connectivityFacts) address(id string) (string, bool) {
	o, present := f[id]
	rule, known := knownCheck(id)
	if !present || !known || !validAtom(rule, o.Observed, Field) {
		return "", false
	}
	var a string
	if json.Unmarshal(o.Observed, &a) != nil {
		return "", false
	}
	return a, true
}

func (f connectivityFacts) count(id string) (int, bool) {
	o, ok := f[domainPrefix+id]
	n, err := strconv.Atoi(strings.TrimSpace(string(o.Observed)))
	return n, ok && o.Status == Observed && n >= 0 && n <= maxDomainRules && err == nil
}

func currentPathWitness(r *record, e RoundEvidence) bool {
	p := e.Path
	return p.Scope == e.GatewayScope && !p.Sampled.IsZero() &&
		!p.Sampled.Before(e.GatewaySeen) && !p.Sampled.After(e.EndpointSeen) && !p.Sampled.After(r.end)
}

func (s *connectivityState) path(r *record, e RoundEvidence) {
	w := e.Path
	if !currentPathWitness(r, e) {
		s.need(false)
		return
	}
	for _, r := range []struct{ have, want PathFact }{
		{w.DoHViaExpected, PathYes}, {w.FirstHopApproved, PathYes}, {w.CacheInterference, PathNo},
	} {
		s.equal(r.have == PathYes || r.have == PathNo, r.have == r.want)
	}
}

func (s *connectivityState) ipv6(g, t connectivityFacts, policy IPv6Expectation, drop PathFact) {
	gr, grKnown := g.bool("gateway.egress.ipv6_reachable")
	gu, guKnown := g.bool("gateway.egress.ipv6_unexpected")
	gn, _ := g.bool("gateway.egress.ipv6_no_route")
	gb, _ := g.bool("gateway.egress.ipv6_block_observed")
	tr, trKnown := t.bool("terminal.network.ipv6_reachable")
	tn, _ := t.bool("terminal.network.ipv6_no_route")
	tb, _ := t.bool("terminal.network.ipv6_block_observed")
	route, routeKnown := t.bool("terminal.network.ipv6_default_route_present")
	if gu || (gr && (gn || gb)) || (tr && (tn || tb)) || (tn && route) {
		s.contradiction = true
	}
	switch policy {
	case IPv6PolicyBlock:
		if gr || tr || drop == PathNo {
			s.contradiction = true
		}
		// Explicit no-route and observed controlled blocking are different
		// outcomes; neither is inferred from "reachable=false" or timeout.
		// The gateway's probe leaves through the exit, so its record of the
		// device's block is the installed drop rules.
		s.need((gn || gb || drop == PathYes) && (tn || tb) && routeKnown)
	case IPv6PolicyApproved:
		if gn || gb || tn || tb || (routeKnown && !route) {
			s.contradiction = true
		}
		s.equal(grKnown && guKnown, gr && !gu)
		s.equal(trKnown, tr)
		s.need(routeKnown)
		// The current terminal report cannot independently name the approved
		// IPv6 route/destination. Reachability alone is not such a proof.
		s.need(false)
	default:
		s.need(false)
	}
}

func (s *connectivityState) domains(r *record, f connectivityFacts, now time.Time) {
	p := r.domain
	if p == nil {
		s.need(false)
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	q := p.query
	if p.invalid || !validDomainEvidenceQuery(q, now) ||
		q.Key.Device != r.owner.Device || q.Key.Round != r.run.RunID || q.Key.Node != r.owner.ActiveNode ||
		q.Key.Config != r.owner.Config || q.Key.Instance != r.owner.Instance || q.Key.Target != r.exchange.Target ||
		q.LeaseGeneration != r.owner.LeaseGeneration || !q.StartedAt.Equal(r.start) || !q.Deadline.Equal(r.deadline) ||
		!domainScopeMatches(q, p.config.Binding) {
		s.need(false)
		return
	}
	if !p.config.Present {
		proven := p.config.Configured == 0 && p.config.Exceptions == 0 && !p.hasInstallation
		reason := "policy_absent"
		if p.config.Inapplicable {
			reason = "policy_not_applicable"
		}
		proven = proven && p.config.Inapplicable == strings.HasPrefix(q.Key.Node, "pair:")
		for _, name := range []string{"configured_count", "active_count", "exception_count", "verified_denied_count"} {
			o := f[domainPrefix+name]
			proven = proven && o.Status == NotApplicable && o.Reason == reason
		}
		s.need(proven)
		return
	}
	n := int(p.config.Configured)
	if n <= 0 || n > maxDomainRules || p.config.Binding.PolicyGeneration == 0 || p.config.Binding.Version == "" {
		s.need(false)
		return
	}
	configured, haveConfigured := f.count("configured_count")
	active, haveActive := f.count("active_count")
	exceptions, haveExceptions := f.count("exception_count")
	verified, haveVerified := f.count("verified_denied_count")
	installed := p.hasInstallation && p.installation.Confirmed && sameDomainPolicy(q, p.config.Binding, p.installation.Binding)
	// A currently attested short installation is counterevidence.
	// Missing capacity or rows alone do not prove a short installation.
	s.equal(installed && haveConfigured && configured == n && haveActive && active == int(p.installation.Active), active == n)
	s.need(installed && int(p.installation.Active) == n && haveConfigured && configured == n &&
		haveActive && active == n && haveExceptions && exceptions == int(p.config.Exceptions) && haveVerified && verified == n)
	for i := 0; i < n; i++ {
		suffix := strconv.Itoa(1001 + i)[1:]
		for _, group := range []struct {
			prefix string
			proofs []domainReadProof
		}{{"rule_match_", p.denials}, {"control_match_", p.controls}} {
			id := domainPrefix + group.prefix + suffix
			// Completion-time contradictory rows can be valid even when
			// captureProofs did not retain a positive. Revalidation still
			// proves the config and masks stale/lost/conflicting evidence.
			if f[id].Status == Failed {
				s.contradiction = true
			}
			if i >= len(group.proofs) || group.proofs[i].at.IsZero() {
				s.need(false)
				continue
			}
			proof := group.proofs[i]
			if proof.prior.Key.Round != "" && !now.Before(proof.prior.Deadline) {
				s.need(false)
				continue
			}
			if proof.loss == domainProofMismatch {
				s.contradiction = true
			}
			v, have := f.bool(id)
			s.need(proof.loss == 0 && proof.observed && have && v && f[id].Status == Passed)
		}
	}
}

// networkVerdict runs under the final Coordinator ownership and evidence pin.
// It never consults v.Terminal or v.External when not protected and correlated.
func networkVerdict(r *record, now time.Time, e RoundEvidence, paired, correlated bool, presentedGateway *Report) Status {
	if r.run.Environment != Field || r.state != Completed || r.gateway == nil || now.Before(r.start) ||
		!now.Before(r.deadline) || r.pairRetired {
		return Unverified
	}
	g := connectivityRows(r.gateway, r.start, r.end, now)
	// Preserve authenticated local gateway contradictions from older rounds
	// without elevating a user file, score, or a protection/backup drill.
	s := connectivityState{}
	for _, c := range connectivityChecks {
		if g[c.id].Status == Failed {
			s.contradiction = true
		}
	}
	for _, id := range []string{
		"gateway.dns.doh_via_expected_path", "gateway.dns.first_hop_approved", "gateway.dns.cache_interference", "gateway.egress.ipv6_unexpected",
	} {
		if g[id].Status == Failed {
			s.contradiction = true
		}
	}
	if unexpected, _ := g.bool("gateway.egress.ipv6_unexpected"); unexpected {
		s.contradiction = true
	}
	covered := paired && correlated && e.IngressTracked && r.exchangeArmed && r.terminalIngress != nil &&
		r.terminalIngress == e.LiveIngressEpoch && r.terminal != nil
	if covered {
		terminalEnd, ok := utcTime(r.terminal.CompletedAt)
		if !ok {
			return Unverified
		}
		t := connectivityRows(r.terminal, r.start, terminalEnd, now)
		expected, haveExpected := g.address("gateway.egress.expected_ipv4")
		s.need(haveExpected) // configuration is a comparator, not an observed exit.
		for _, c := range connectivityChecks {
			f := g
			if strings.HasPrefix(c.id, "terminal.") {
				f = t
			}
			switch c.kind {
			case expectBool:
				value, present := f.bool(c.id)
				s.equal(present, value == c.want)
			case expectDNSAddress:
				_, present := f.address(c.id)
				s.need(present)
			case expectMatchingExit:
				address, present := f.address(c.id)
				s.equal(present && haveExpected, address == expected)
			}
		}
		s.path(r, e)
		policy, drop := IPv6PolicyUnknown, PathUnknown
		if currentPathWitness(r, e) {
			policy, drop = e.Path.IPv6Policy, e.Path.IPv6Drop
		}
		s.ipv6(g, t, policy, drop)
		// Domain projection timestamps may legitimately be later than gateway
		// sampling, but only within this same verified read window.
		s.domains(r, connectivityRows(presentedGateway, r.start, now, now), now)
	}
	r.connectivityConflict = r.connectivityConflict || s.contradiction
	if r.connectivityConflict {
		return Failed
	}
	if covered && !s.incomplete {
		return Passed
	}
	return Unverified
}
