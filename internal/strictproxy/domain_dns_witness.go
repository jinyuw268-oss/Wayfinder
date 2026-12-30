package strictproxy

import (
	"context"
	"crypto/sha256"
	"reflect"
	"strings"
	"sync"
	"time"

	"github.com/miekg/dns"
	dp "wayfinder/internal/strictpolicy/domainpolicy"
	"wayfinder/internal/strictprobe"
)

// DomainDNSObservationSource is held by an independent trusted local observer
// of already captured questions and their actual protected-path responses.
// It is not a DNS client, packet collector, administrator, presenter, install
// reporter, import endpoint or source of desired outcomes. The local assembly
// verifies actual ownership before constructing the adapter.
type DomainDNSObservationSource interface {
	BindLocalDNSObservation(context.Context, *DomainDNSObservationReceiver) error
}

// Each association is specifically approved by the trusted observation owner
// for the indicated side of this rule's sample pair. The token is opaque and
// the digest binds the original question bytes, not a selected answer.
type DomainDNSQuestionBinding struct {
	ID          [32]byte
	QuerySHA256 [32]byte
}
type DomainDNSObservationSample struct {
	Binding             strictprobe.DomainEvidenceBinding
	QueryID, ResponseTo [32]byte
	QueryAt, ResponseAt time.Time
	Query, Response     []byte
}
type DomainDNSObservationPair struct {
	Binding                        strictprobe.DomainEvidenceBinding
	Plan                           *dp.LocalPlan
	RuleID                         uint16
	MatchQuestion, ControlQuestion DomainDNSQuestionBinding
	Matched, Adjacent              *DomainDNSObservationSample
}

// The source receives only this process-local interpretation capability, not
// a general DomainObservationReceiver. Neither raw wire data nor names are
// retained. Current-window approval tokens/digests are kept only in memory.
type DomainDNSObservationReceiver struct {
	authority *DomainDNSObservationAuthority
}
type domainDNSApproval struct{ match, control DomainDNSQuestionBinding }
type DomainDNSObservationAuthority struct {
	mu                                 sync.Mutex
	life                               context.Context
	cancel                             context.CancelFunc
	source                             DomainDNSObservationSource
	bound, closed, recorded, withdrawn bool
	writer                             *DomainObservationReceiver
	binding                            strictprobe.DomainEvidenceBinding
	approvals                          map[uint16]domainDNSApproval
}

var _ DomainLocalObservationAuthority = (*DomainDNSObservationAuthority)(nil)

func NewDomainDNSObservationAuthority(ctx context.Context, source DomainDNSObservationSource) (*DomainDNSObservationAuthority, error) {
	if !domainContext(ctx) || source == nil {
		return nil, strictprobe.ErrRoundUnavailable
	}
	v := reflect.ValueOf(source)
	if v.Kind() != reflect.Pointer || v.IsNil() {
		return nil, strictprobe.ErrRoundUnavailable
	}
	// Reject direct overlap as a second line of defense. A wrapper cannot
	// establish provenance: X must inspect the original holders themselves.
	if _, ok := source.(DomainLocalReviewAuthority); ok {
		return nil, strictprobe.ErrRoundUnavailable
	}
	if _, ok := source.(DomainLocalAdministrator); ok {
		return nil, strictprobe.ErrRoundUnavailable
	}
	if _, ok := source.(DomainLocalPresenter); ok {
		return nil, strictprobe.ErrRoundUnavailable
	}
	if _, ok := source.(installedDomainInstance); ok {
		return nil, strictprobe.ErrRoundUnavailable
	}
	if _, ok := source.(DomainLocalObservationAuthority); ok {
		return nil, strictprobe.ErrRoundUnavailable
	}
	if _, ok := source.(domainWitnessReader); ok {
		return nil, strictprobe.ErrRoundUnavailable
	}
	life, cancel := context.WithCancel(ctx)
	a := &DomainDNSObservationAuthority{life: life, cancel: cancel, source: source}
	context.AfterFunc(life, a.Close)
	return a, nil
}
func (a *DomainDNSObservationAuthority) BindLocalDomainObserver(ctx context.Context, w *DomainObservationReceiver) error {
	if a == nil || !domainContext(ctx) || w == nil {
		return strictprobe.ErrRoundUnavailable
	}
	a.mu.Lock()
	if a.closed || a.bound || !domainContext(a.life) || a.source == nil {
		a.mu.Unlock()
		return strictprobe.ErrRoundUnavailable
	}
	a.bound = true
	a.writer = w
	source := a.source
	a.mu.Unlock()
	context.AfterFunc(ctx, a.Close)
	if err := source.BindLocalDNSObservation(a.life, &DomainDNSObservationReceiver{authority: a}); err != nil || !domainContext(ctx) || !domainContext(a.life) {
		a.Close()
		return strictprobe.ErrRoundUnavailable
	}
	return nil
}
func (a *DomainDNSObservationAuthority) Close() {
	if a == nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed {
		return
	}
	a.closed = true
	if a.recorded && !a.withdrawn && a.writer != nil {
		// The sink is still scoped to its original mount. If it has already
		// closed, it is unreadable; otherwise withdraw the exact current window.
		_ = a.writer.Withdraw(context.Background(), a.binding)
	}
	a.approvals = nil
	a.binding = strictprobe.DomainEvidenceBinding{}
	a.source = nil
	a.writer = nil
	if a.cancel != nil {
		a.cancel()
	}
}
func sameDNSObservationBinding(a, b strictprobe.DomainEvidenceBinding) bool {
	return a.Key == b.Key && a.LeaseGeneration == b.LeaseGeneration && a.PolicyGeneration == b.PolicyGeneration && a.Version == b.Version && a.StartedAt.Equal(b.StartedAt) && a.Deadline.Equal(b.Deadline)
}
func validDNSQuestionBinding(b DomainDNSQuestionBinding) bool {
	return b.ID != ([32]byte{}) && b.QuerySHA256 != ([32]byte{})
}

func (r *DomainDNSObservationReceiver) Publish(ctx context.Context, p DomainDNSObservationPair) error {
	if r == nil || r.authority == nil || !domainContext(ctx) {
		return strictprobe.ErrRoundUnavailable
	}
	a := r.authority
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed || !a.bound || !domainContext(a.life) || a.writer == nil {
		return strictprobe.ErrRoundUnavailable
	}
	if p.Plan == nil || p.Binding.Version == "" || p.Plan.Version() != p.Binding.Version {
		return strictprobe.ErrRoundUnavailable
	}
	configured, _ := p.Plan.Counters()
	if p.RuleID == 0 || int(p.RuleID) > configured || !validDNSQuestionBinding(p.MatchQuestion) || !validDNSQuestionBinding(p.ControlQuestion) ||
		p.MatchQuestion.ID == p.ControlQuestion.ID || p.MatchQuestion.QuerySHA256 == p.ControlQuestion.QuerySHA256 {
		return strictprobe.ErrRoundUnavailable
	}
	newWindow := !a.recorded || p.Binding.StartedAt.After(a.binding.StartedAt)
	if !newWindow && (a.withdrawn || !sameDNSObservationBinding(p.Binding, a.binding)) {
		return strictprobe.ErrRoundUnavailable
	}
	approval := domainDNSApproval{match: p.MatchQuestion, control: p.ControlQuestion}
	if !newWindow {
		if prior, ok := a.approvals[p.RuleID]; ok && prior != approval {
			return strictprobe.ErrRoundUnavailable
		}
		// A token cannot be recycled as another rule's approved pair.
		for rule, old := range a.approvals {
			if rule != p.RuleID && (old.match.ID == approval.match.ID || old.match.ID == approval.control.ID || old.control.ID == approval.match.ID || old.control.ID == approval.control.ID) {
				return strictprobe.ErrRoundUnavailable
			}
		}
	}
	var events []DomainObservationEvent
	for _, side := range []struct {
		sample   *DomainDNSObservationSample
		question DomainDNSQuestionBinding
		adjacent bool
	}{
		{p.Matched, p.MatchQuestion, false}, {p.Adjacent, p.ControlQuestion, true},
	} {
		if side.sample == nil {
			continue
		}
		event, observed, err := interpretDomainDNS(p, side.question, side.sample, side.adjacent)
		if err != nil {
			return strictprobe.ErrRoundUnavailable
		}
		if observed {
			events = append(events, event)
		}
	}
	if !domainContext(ctx) || !domainContext(a.life) {
		return strictprobe.ErrRoundUnavailable
	}
	if err := a.writer.Publish(ctx, p.Binding, events); err != nil {
		return strictprobe.ErrRoundUnavailable
	}
	if newWindow {
		a.recorded = true
		a.withdrawn = false
		a.binding = p.Binding
		a.approvals = make(map[uint16]domainDNSApproval)
	}
	a.approvals[p.RuleID] = approval
	return nil
}
func (r *DomainDNSObservationReceiver) Withdraw(ctx context.Context, b strictprobe.DomainEvidenceBinding) error {
	if r == nil || r.authority == nil || !domainContext(ctx) {
		return strictprobe.ErrRoundUnavailable
	}
	a := r.authority
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.closed || !a.bound || !domainContext(a.life) || a.writer == nil {
		return strictprobe.ErrRoundUnavailable
	}
	if err := a.writer.Withdraw(ctx, b); err != nil {
		return strictprobe.ErrRoundUnavailable
	}
	a.recorded = true
	a.withdrawn = true
	a.binding = b
	a.approvals = nil
	return nil
}

const maxDomainDNSMessage = 65535

// interpretDomainDNS does only parsing of supplied, complete in-memory DNS
// messages. Correlation is checked before any interpretation. An unknown
// reply has no outcome; it is never reported as a measured zero or refusal.
func interpretDomainDNS(p DomainDNSObservationPair, approval DomainDNSQuestionBinding, s *DomainDNSObservationSample, adjacent bool) (DomainObservationEvent, bool, error) {
	var empty DomainObservationEvent
	if !sameDNSObservationBinding(p.Binding, s.Binding) || s.QueryID != approval.ID ||
		s.QueryAt.IsZero() || s.QueryAt.Before(p.Binding.StartedAt) || !s.QueryAt.Before(p.Binding.Deadline) ||
		len(s.Query) < 12 || len(s.Query) > maxDomainDNSMessage || sha256.Sum256(s.Query) != approval.QuerySHA256 {
		return empty, false, strictprobe.ErrRoundUnavailable
	}
	var ask, answer dns.Msg
	if ask.Unpack(s.Query) != nil || ask.Response || ask.Opcode != dns.OpcodeQuery || ask.Truncated || len(ask.Question) != 1 || len(ask.Answer) != 0 || len(ask.Ns) != 0 {
		return empty, false, nil
	}
	q := ask.Question[0]
	if q.Qclass != dns.ClassINET || (q.Qtype != dns.TypeA && q.Qtype != dns.TypeAAAA) {
		return empty, false, nil
	}
	match := p.Plan.MatchDNSName(q.Name)
	if adjacent {
		if match.Outcome != dp.Unmatched {
			return empty, false, nil
		}
	} else if (match.Outcome != dp.WouldDeny && match.Outcome != dp.Excepted) || match.RuleID != p.RuleID {
		return empty, false, nil
	}
	if len(s.Response) == 0 {
		return empty, false, nil
	}
	if s.ResponseTo != approval.ID || s.ResponseAt.IsZero() || s.ResponseAt.Before(s.QueryAt) || !s.ResponseAt.Before(p.Binding.Deadline) {
		return empty, false, strictprobe.ErrRoundUnavailable
	}
	if len(s.Response) < 12 || len(s.Response) > maxDomainDNSMessage || answer.Unpack(s.Response) != nil || !answer.Response || answer.Opcode != dns.OpcodeQuery || answer.Truncated ||
		answer.Id != ask.Id || len(answer.Question) != 1 {
		return empty, false, nil
	}
	rq := answer.Question[0]
	if rq.Qclass != q.Qclass || rq.Qtype != q.Qtype || !strings.EqualFold(rq.Name, q.Name) {
		return empty, false, nil
	}
	// Pinned v1.14.1 default DNS reject returns the same question and ID, QR
	// and REFUSED, without answer, authority or additional records. Drops,
	// ordinary failures and no response remain unknown. One correlated
	// matched refusal is only one observation, not causality or a verified
	// denial count: the existing projection requires the independent control.
	refused := answer.Rcode == dns.RcodeRefused && len(answer.Answer) == 0 && len(answer.Ns) == 0 && len(answer.Extra) == 0 &&
		!answer.Authoritative && !answer.RecursionDesired && !answer.RecursionAvailable && !answer.AuthenticatedData && !answer.CheckingDisabled && !answer.Zero
	passed := false
	if answer.Rcode == dns.RcodeSuccess {
		for _, rr := range answer.Answer {
			h := rr.Header()
			if h.Class != q.Qclass || h.Rrtype != q.Qtype || !strings.EqualFold(h.Name, q.Name) {
				continue
			}
			switch v := rr.(type) {
			case *dns.A:
				passed = passed || v.A.To4() != nil
			case *dns.AAAA:
				passed = passed || (v.AAAA.To16() != nil && v.AAAA.To4() == nil)
			}
		}
	}
	event := DomainObservationEvent{RuleID: p.RuleID, SampledAt: s.ResponseAt}
	switch {
	case adjacent && refused:
		event.Outcome = DomainControlRejected
	case adjacent && passed:
		event.Outcome = DomainControlPassed
	case !adjacent && match.Outcome == dp.WouldDeny && refused:
		event.Outcome = DomainRuleRefused
	case !adjacent && match.Outcome == dp.WouldDeny && passed:
		event.Outcome = DomainRuleAllowed
	case !adjacent && match.Outcome == dp.Excepted && passed:
		event.Outcome = DomainExceptionAllowed
	default:
		return empty, false, nil
	}
	return event, true, nil
}
