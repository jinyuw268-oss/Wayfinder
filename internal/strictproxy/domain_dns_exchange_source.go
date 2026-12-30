package strictproxy

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"reflect"
	"sync"
	"time"

	dp "wayfinder/internal/strictpolicy/domainpolicy"
	"wayfinder/internal/strictprobe"
)

// DomainDNSExchangeOwner must be the actual independent owner of the local
// protected query exchanges, not the editor, installer or another wrapper
// around them. It receives only an in-process registration capability.
type DomainDNSExchangeOwner interface {
	BindLocalDNSExchange(context.Context, *DomainDNSExchangeRegistrar) error
}

// DomainDNSExchangeSource implements the existing W4 raw DNS observation
// source. It never queries DNS, opens a socket, selects questions or accepts
// a premade pair/outcome. The actual trusted caller supplies two preselected
// questions before sending either, then the original response of each.
type DomainDNSExchangeSource struct {
	mu            sync.Mutex
	life          context.Context
	cancel        context.CancelFunc
	owner         DomainDNSExchangeOwner
	receiver      *DomainDNSObservationReceiver
	bound, closed bool
	window        *domainDNSExchangeWindow
}
type DomainDNSExchangeRegistrar struct{ source *DomainDNSExchangeSource }
type DomainDNSExchange struct {
	source *DomainDNSExchangeSource
	pair   *domainDNSExchangePair
	side   int
}

type domainDNSExchangeWindow struct {
	binding   strictprobe.DomainEvidenceBinding
	pairs     map[uint16]*domainDNSExchangePair
	withdrawn bool
	timer     *time.Timer
}
type domainDNSExchangePair struct {
	window   *domainDNSExchangeWindow
	plan     *dp.LocalPlan
	rule     uint16
	sides    [2]domainDNSExchangeSide
	finished bool
}
type domainDNSExchangeSide struct {
	association         DomainDNSQuestionBinding
	question, response  []byte
	queryAt, responseAt time.Time
	started, completed  bool
}

var _ DomainDNSObservationSource = (*DomainDNSExchangeSource)(nil)

func NewDomainDNSExchangeSource(ctx context.Context, owner DomainDNSExchangeOwner) (*DomainDNSExchangeSource, error) {
	if !domainContext(ctx) || owner == nil {
		return nil, strictprobe.ErrRoundUnavailable
	}
	v := reflect.ValueOf(owner)
	if v.Kind() != reflect.Pointer || v.IsNil() {
		return nil, strictprobe.ErrRoundUnavailable
	}
	// Inspect the actual raw holder before adaptation, not the source wrapper.
	// Host ownership remains an explicit trusted local dependency.
	if _, ok := owner.(DomainLocalHostSession); ok {
		return nil, strictprobe.ErrRoundUnavailable
	}
	if _, ok := owner.(DomainLocalPrivateInteraction); ok {
		return nil, strictprobe.ErrRoundUnavailable
	}
	if _, ok := owner.(DomainLocalAdministrator); ok {
		return nil, strictprobe.ErrRoundUnavailable
	}
	if _, ok := owner.(DomainLocalPresenter); ok {
		return nil, strictprobe.ErrRoundUnavailable
	}
	if _, ok := owner.(DomainLocalReviewAuthority); ok {
		return nil, strictprobe.ErrRoundUnavailable
	}
	if _, ok := owner.(installedDomainInstance); ok {
		return nil, strictprobe.ErrRoundUnavailable
	}
	if _, ok := owner.(DomainDNSObservationSource); ok {
		return nil, strictprobe.ErrRoundUnavailable
	}
	if _, ok := owner.(DomainLocalObservationAuthority); ok {
		return nil, strictprobe.ErrRoundUnavailable
	}
	if _, ok := owner.(domainWitnessReader); ok {
		return nil, strictprobe.ErrRoundUnavailable
	}
	life, cancel := context.WithCancel(ctx)
	s := &DomainDNSExchangeSource{life: life, cancel: cancel, owner: owner}
	context.AfterFunc(life, s.Close)
	return s, nil
}
func (s *DomainDNSExchangeSource) BindLocalDNSObservation(ctx context.Context, r *DomainDNSObservationReceiver) error {
	if s == nil || !domainContext(ctx) || r == nil {
		return strictprobe.ErrRoundUnavailable
	}
	s.mu.Lock()
	if s.closed || s.bound || !domainContext(s.life) || s.owner == nil {
		s.mu.Unlock()
		return strictprobe.ErrRoundUnavailable
	}
	s.bound = true
	s.receiver = r
	holder := s.owner
	s.mu.Unlock()
	context.AfterFunc(ctx, s.Close)
	if err := holder.BindLocalDNSExchange(s.life, &DomainDNSExchangeRegistrar{source: s}); err != nil || !domainContext(ctx) || !domainContext(s.life) {
		s.Close()
		return strictprobe.ErrRoundUnavailable
	}
	return nil
}
func (s *DomainDNSExchangeSource) available(ctx context.Context) bool {
	return !s.closed && s.bound && s.receiver != nil && domainContext(ctx) && domainContext(s.life)
}
func domainDNSExchangeCurrent(b strictprobe.DomainEvidenceBinding, at time.Time) bool {
	for _, v := range []string{b.Key.Device, b.Key.Round, b.Key.Node, b.Key.Direction, b.Key.Target, b.Version} {
		if v == "" || len(v) > 192 {
			return false
		}
	}
	return b.Key.Config != 0 && b.Key.Instance != 0 && b.LeaseGeneration != 0 && b.PolicyGeneration != 0 &&
		!b.StartedAt.IsZero() && b.Deadline.After(b.StartedAt) && b.Deadline.Sub(b.StartedAt) <= 2*time.Minute && !at.Before(b.StartedAt) && at.Before(b.Deadline)
}
func (p *domainDNSExchangePair) release() {
	p.finished = true
	p.plan = nil
	p.window = nil
	for i := range p.sides {
		side := &p.sides[i]
		clear(side.question)
		clear(side.response)
		*side = domainDNSExchangeSide{}
	}
}
func (w *domainDNSExchangeWindow) release() {
	if w == nil {
		return
	}
	w.withdrawn = true
	if w.timer != nil {
		w.timer.Stop()
		w.timer = nil
	}
	for _, p := range w.pairs {
		p.release()
	}
	w.pairs = nil
}
func (s *DomainDNSExchangeSource) expire(w *domainDNSExchangeWindow) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.window == w {
		w.release()
	}
}
func (s *DomainDNSExchangeSource) Close() {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	s.closed = true
	if w := s.window; w != nil {
		// If a published current round still exists, retire exactly that record.
		// An already expired window is unreadable in the original W4 consumer.
		if !w.withdrawn && domainDNSExchangeCurrent(w.binding, time.Now()) && s.receiver != nil {
			_ = s.receiver.Withdraw(context.Background(), w.binding)
		}
		w.release()
	}
	s.window = nil
	s.receiver = nil
	s.owner = nil
	if s.cancel != nil {
		s.cancel()
	}
}

// Prepare fixes both original questions, their independently issued tokens,
// this current policy/version and exact binding, before either can Start.
// Only one approved pair per rule may exist in the current window.
func (r *DomainDNSExchangeRegistrar) Prepare(ctx context.Context, b strictprobe.DomainEvidenceBinding, plan *dp.LocalPlan, ruleID uint16, matchQuestion, controlQuestion []byte) (*DomainDNSExchange, *DomainDNSExchange, error) {
	unavailable := func() (*DomainDNSExchange, *DomainDNSExchange, error) {
		return nil, nil, strictprobe.ErrRoundUnavailable
	}
	if r == nil || r.source == nil || !domainContext(ctx) || plan == nil || plan.Version() != b.Version || ruleID == 0 ||
		len(matchQuestion) < 12 || len(matchQuestion) > maxDomainDNSMessage || len(controlQuestion) < 12 || len(controlQuestion) > maxDomainDNSMessage {
		return unavailable()
	}
	count, _ := plan.Counters()
	if int(ruleID) > count {
		return unavailable()
	}
	s := r.source
	s.mu.Lock()
	defer s.mu.Unlock()
	at := time.Now()
	if !s.available(ctx) || !domainDNSExchangeCurrent(b, at) {
		return unavailable()
	}
	matchCopy, controlCopy := append([]byte(nil), matchQuestion...), append([]byte(nil), controlQuestion...)
	m, c := sha256.Sum256(matchCopy), sha256.Sum256(controlCopy)
	if m == c {
		return unavailable()
	}
	old := s.window
	newer := old == nil || b.StartedAt.After(old.binding.StartedAt)
	if !newer && (old.withdrawn || !sameDNSObservationBinding(b, old.binding) || old.pairs[ruleID] != nil) {
		return unavailable()
	}
	var mi, ci [32]byte
	if _, err := rand.Read(mi[:]); err != nil {
		return unavailable()
	}
	if _, err := rand.Read(ci[:]); err != nil {
		return unavailable()
	}
	if mi == ([32]byte{}) || ci == ([32]byte{}) || mi == ci {
		return unavailable()
	}
	if newer {
		if old != nil {
			if !old.withdrawn && domainDNSExchangeCurrent(old.binding, at) {
				if err := s.receiver.Withdraw(ctx, old.binding); err != nil {
					return unavailable()
				}
			}
			old.release()
		}
		w := &domainDNSExchangeWindow{binding: b, pairs: make(map[uint16]*domainDNSExchangePair)}
		s.window = w
		w.timer = time.AfterFunc(time.Until(b.Deadline), func() { s.expire(w) })
	}
	w := s.window
	if !s.available(ctx) || !domainDNSExchangeCurrent(w.binding, time.Now()) || len(w.pairs) >= count {
		return unavailable()
	}
	p := &domainDNSExchangePair{window: w, plan: plan, rule: ruleID, sides: [2]domainDNSExchangeSide{
		{association: DomainDNSQuestionBinding{ID: mi, QuerySHA256: m}, question: matchCopy},
		{association: DomainDNSQuestionBinding{ID: ci, QuerySHA256: c}, question: controlCopy},
	}}
	w.pairs[ruleID] = p
	return &DomainDNSExchange{source: s, pair: p, side: 0}, &DomainDNSExchange{source: s, pair: p, side: 1}, nil
}
func (x *DomainDNSExchange) current(ctx context.Context, at time.Time) bool {
	s := x.source
	p := x.pair
	return s.available(ctx) && !p.finished && p.window != nil && s.window == p.window && !p.window.withdrawn && p.window.pairs[p.rule] == p && domainDNSExchangeCurrent(p.window.binding, at)
}

// Start hands a copy of the exact preapproved query to its independent caller
// once. No transport runs here. The original bytes remain until pairing or
// retirement, and the caller cannot replace them using another response.
func (x *DomainDNSExchange) Start(ctx context.Context) ([]byte, error) {
	if x == nil || x.source == nil || x.pair == nil || x.side < 0 || x.side > 1 {
		return nil, strictprobe.ErrRoundUnavailable
	}
	s := x.source
	s.mu.Lock()
	defer s.mu.Unlock()
	at := time.Now()
	if !x.current(ctx, at) {
		return nil, strictprobe.ErrRoundUnavailable
	}
	side := &x.pair.sides[x.side]
	if side.started || side.completed {
		return nil, strictprobe.ErrRoundUnavailable
	}
	side.started = true
	side.queryAt = at
	return append([]byte(nil), side.question...), nil
}

// Complete accepts only the raw returned bytes for this one started handle.
// The source never takes a caller's status, outcome, count, token or time.
// A missing/empty response stays missing. Both completions are required before
// the original W4 Publish interprets the pair; no extra collection on read.
func (x *DomainDNSExchange) Complete(ctx context.Context, response []byte) error {
	if x == nil || x.source == nil || x.pair == nil || x.side < 0 || x.side > 1 {
		return strictprobe.ErrRoundUnavailable
	}
	s := x.source
	s.mu.Lock()
	defer s.mu.Unlock()
	at := time.Now()
	if !x.current(ctx, at) {
		return strictprobe.ErrRoundUnavailable
	}
	p := x.pair
	side := &p.sides[x.side]
	if !side.started || side.completed || at.Before(side.queryAt) {
		return strictprobe.ErrRoundUnavailable
	}
	side.completed = true
	side.responseAt = at
	if len(response) > maxDomainDNSMessage {
		p.release()
		return strictprobe.ErrRoundUnavailable
	}
	side.response = append([]byte(nil), response...)
	if !p.sides[0].completed || !p.sides[1].completed {
		return nil
	}
	defer p.release()
	sample := func(i int) *DomainDNSObservationSample {
		v := &p.sides[i]
		return &DomainDNSObservationSample{Binding: p.window.binding, QueryID: v.association.ID, ResponseTo: v.association.ID,
			QueryAt: v.queryAt, ResponseAt: v.responseAt, Query: v.question, Response: v.response}
	}
	out := DomainDNSObservationPair{Binding: p.window.binding, Plan: p.plan, RuleID: p.rule,
		MatchQuestion: p.sides[0].association, ControlQuestion: p.sides[1].association, Matched: sample(0), Adjacent: sample(1)}
	if err := s.receiver.Publish(ctx, out); err != nil {
		return strictprobe.ErrRoundUnavailable
	}
	return nil
}

func (r *DomainDNSExchangeRegistrar) Withdraw(ctx context.Context, b strictprobe.DomainEvidenceBinding) error {
	if r == nil || r.source == nil || !domainContext(ctx) {
		return strictprobe.ErrRoundUnavailable
	}
	s := r.source
	s.mu.Lock()
	defer s.mu.Unlock()
	w := s.window
	if !s.available(ctx) || w == nil || !sameDNSObservationBinding(w.binding, b) {
		return strictprobe.ErrRoundUnavailable
	}
	if w.withdrawn {
		return strictprobe.ErrRoundUnavailable
	}
	err := s.receiver.Withdraw(ctx, b)
	w.release()
	if err != nil {
		return strictprobe.ErrRoundUnavailable
	}
	return nil
}
