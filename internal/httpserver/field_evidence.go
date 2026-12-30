package httpserver

import (
	"bytes"
	"context"
	"crypto/sha256"
	"sync"
	"time"
	"wayfinder/internal/strictchecks"
)

type FieldLeaseSource interface {
	WithFieldLease(context.Context, string, func(strictchecks.FieldLease) error) error
}

// Separate local producer capabilities. A reader/HTTP handler cannot publish
// a receipt. These process-local receivers have no socket, cookie or API route.
// Only independently authenticated observers should be given their matching
// writer by a trusted local assembly. If absent, measurements stay unverified.
type FieldEvidenceAdapter struct{ store *fieldStore }
type FieldGatewayReceiver struct{ store *fieldStore }
type FieldEndpointReceiver struct{ store *fieldStore }
type FieldFileReceiver struct{ store *fieldStore }
type fieldKey struct{ device, principal, run string }
type liveIngress struct {
	id    [16]byte
	until time.Time
	epoch *strictchecks.IngressEpoch
}
type fieldSample struct {
	scope      strictchecks.ReceiptScope
	target     string
	at, issued time.Time
	path       strictchecks.PathWitness
	digest     [32]byte
	raw        []byte
}

const maxFileRoundAdmissions = 32

type fieldFileRound struct {
	exchange strictchecks.FieldExchange
	reg      *fileRegistration
	deadline time.Time
	retired  bool
}

type fieldStore struct {
	mu                       sync.Mutex
	now                      func() time.Time
	live                     map[strictchecks.Binding]liveIngress
	producers                [3]fieldProducerSlot
	managed                  bool
	conflict                 map[fieldKey]strictchecks.ReceiptScope
	fileRounds               map[fieldKey]fieldFileRound
	gateway, endpoint, files map[fieldKey]fieldSample
}

func NewFieldEvidence() (*FieldEvidenceAdapter, *FieldGatewayReceiver, *FieldEndpointReceiver, *FieldFileReceiver) {
	return newFieldEvidence(time.Now)
}

func newFieldEvidence(now func() time.Time) (*FieldEvidenceAdapter, *FieldGatewayReceiver, *FieldEndpointReceiver, *FieldFileReceiver) {
	s := &fieldStore{now: now, live: make(map[strictchecks.Binding]liveIngress), conflict: make(map[fieldKey]strictchecks.ReceiptScope), fileRounds: make(map[fieldKey]fieldFileRound), gateway: make(map[fieldKey]fieldSample), endpoint: make(map[fieldKey]fieldSample), files: make(map[fieldKey]fieldSample)}
	return &FieldEvidenceAdapter{s}, &FieldGatewayReceiver{s}, &FieldEndpointReceiver{s}, &FieldFileReceiver{s}
}

func keyForScope(scope strictchecks.ReceiptScope) fieldKey {
	return fieldKey{scope.Owner.Device, scope.Owner.Principal, scope.Run.RunID}
}

func (s *fieldStore) expireFileRoundsLocked(now time.Time) {
	for k, f := range s.fileRounds {
		if !now.Before(f.deadline) {
			delete(s.fileRounds, k)
			delete(s.files, k)
		}
	}
}

func (s *fieldStore) reserveFileRound(w strictchecks.FieldExchange) {
	s.mu.Lock()
	defer s.mu.Unlock()
	reg := s.producers[fieldFileRole].file
	if reg == nil || s.producers[fieldGatewayRole].owner == nil || s.producers[fieldEndpointRole].owner == nil {
		return
	}
	now := s.now()
	s.expireIngress(now)
	s.expireFileRoundsLocked(now)
	deadline, err := time.Parse(time.RFC3339Nano, w.Scope.Run.Deadline)
	if err != nil || !now.Before(deadline) || !s.live[w.Scope.Owner].owns(w.Scope) ||
		w.Scope.Exchange == ([32]byte{}) || w.Scope.Run.Environment != strictchecks.Field {
		return
	}
	k := keyForScope(w.Scope)
	if _, exists := s.fileRounds[k]; exists || len(s.fileRounds) >= maxFileRoundAdmissions {
		return
	}
	s.fileRounds[k] = fieldFileRound{exchange: w, reg: reg, deadline: deadline}
}

func (s *fieldStore) fileReadAdmittedLocked(k fieldKey, w strictchecks.FieldExchange, reg *fileRegistration, now time.Time) bool {
	entry, exists := s.fileRounds[k]
	return exists && entry.reg == reg && entry.exchange == w && !entry.retired &&
		now.Before(entry.deadline) && s.live[w.Scope.Owner].owns(w.Scope)
}

func (s *fieldStore) fileRoundAction(reg *fileRegistration, q FieldRoundQuery, withdraw bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if reg == nil || reg != s.producers[fieldFileRole].file {
		return false
	}
	now := s.now()
	k := fieldKey{q.Owner.Device, q.Owner.Principal, q.Run.RunID}
	entry, exists := s.fileRounds[k]
	if !exists || entry.reg != reg || entry.exchange.Scope.Owner != q.Owner ||
		entry.exchange.Scope.Run != q.Run || entry.exchange.Target != q.Target ||
		!now.Before(entry.deadline) || !now.Before(s.live[q.Owner].until) ||
		!s.live[q.Owner].owns(entry.exchange.Scope) {
		return false
	}
	if !withdraw {
		return !entry.retired
	}
	// All admission paths recheck this same generation and exact scope at
	// their final write pin. An existing protected terminal copy is cleared
	// at the coordinator's next authenticated read pin.
	if !entry.retired {
		entry.retired = true
		s.fileRounds[k] = entry
		if stamped, ok := s.files[k]; ok && stamped.scope == entry.exchange.Scope && stamped.target == entry.exchange.Target {
			delete(s.files, k)
		}
	}
	return true
}

// retireIngress and expireIngress are called with mu held. All three writers
// lose ownership together; no expired entry or old receipt acts as a tombstone
// or occupies capacity after retirement.
func (s *fieldStore) retireIngress(b strictchecks.Binding) {
	if _, ok := s.live[b]; !ok {
		return
	}
	delete(s.live, b)
	for k, f := range s.fileRounds {
		if f.exchange.Scope.Owner == b {
			delete(s.fileRounds, k)
		}
	}
	for k, v := range s.conflict {
		if v.Owner == b {
			delete(s.conflict, k)
		}
	}
	for _, dst := range []map[fieldKey]fieldSample{s.gateway, s.endpoint, s.files} {
		for k, v := range dst {
			if v.scope.Owner == b {
				delete(dst, k)
			}
		}
	}
}

func (s *fieldStore) expireIngress(now time.Time) {
	for b, v := range s.live {
		if !now.Before(v.until) {
			s.retireIngress(b)
		}
	}
}

func (v liveIngress) owns(scope strictchecks.ReceiptScope) bool {
	return v.epoch != nil && v.epoch == scope.IngressEpoch && v.id == scope.Ingress
}

func (s *fieldStore) put(role fieldRole, dst map[fieldKey]fieldSample, r fieldSample) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.managed || s.producers[role].owner != nil {
		return false
	}
	now := s.now()
	s.expireIngress(now)
	return s.putLocked(dst, r, now)
}
func (s *fieldStore) putLocked(dst map[fieldKey]fieldSample, r fieldSample, now time.Time) bool {
	b := r.scope.Owner
	run := r.scope.Run
	born, bErr := time.Parse(time.RFC3339Nano, run.StartedAt)
	deadline, err := time.Parse(time.RFC3339Nano, run.Deadline)
	if !s.live[b].owns(r.scope) || !strictFieldTarget.MatchString(r.target) || run.Environment != strictchecks.Field || !strictCheckRunID.MatchString(run.RunID) || len(run.TargetID) != 32 || !strictCheckDeviceID.MatchString(b.Device) || b.Principal == "" || len(b.Principal) > 200 || len(b.ActiveNode) > 200 || b.LeaseGeneration == 0 || err != nil || bErr != nil || born.After(now) || !deadline.After(born) || deadline.Sub(born) > strictchecks.MaxWindow || !now.Before(deadline) || r.at.Before(born) || r.at.After(now) || !r.at.Before(deadline) || r.scope.Exchange == ([32]byte{}) || r.scope.Ingress == ([16]byte{}) {
		return false
	}
	for k, v := range dst {
		start, _ := time.Parse(time.RFC3339Nano, v.scope.Run.StartedAt)
		if !now.Before(start.Add(strictchecks.Freshness)) {
			delete(dst, k)
		}
	}
	k := fieldKey{b.Device, b.Principal, run.RunID}
	if _, exists := dst[k]; exists || len(dst) >= 32 {
		return false
	}
	if r.raw != nil {
		r.raw = bytes.Clone(r.raw)
	}
	dst[k] = r
	return true
}

// SetIngress reports the independently observed protected gateway ingress.
// Writers that attest a round should capture the ownership from SetIngressEpoch
// at observation time and convey it through the trusted local exchange.
func (g *FieldGatewayReceiver) SetIngress(b strictchecks.Binding, id [16]byte, until time.Time) bool {
	return g.SetIngressEpoch(b, id, until) != nil
}

// SetIngressEpoch retains ownership only for uninterrupted extension of the
// same ingress. An absent, expired or replaced ingress cannot mint proof for
// any round started under an earlier ownership identity.
func (g *FieldGatewayReceiver) SetIngressEpoch(b strictchecks.Binding, id [16]byte, until time.Time) *strictchecks.IngressEpoch {
	return g.setIngressEpoch(b, id, until, nil)
}
func (g *FieldGatewayReceiver) setIngressEpoch(b strictchecks.Binding, id [16]byte, until time.Time, producer *FieldGatewayProducer) *strictchecks.IngressEpoch {
	if g == nil || g.store == nil || len(b.Principal) > 200 || b.Principal == "" || len(b.ActiveNode) > 200 || !strictCheckDeviceID.MatchString(b.Device) || b.LeaseGeneration == 0 {
		return nil
	}
	s := g.store
	s.mu.Lock()
	defer s.mu.Unlock()
	owner := s.producers[fieldGatewayRole].owner
	if (producer == nil && s.managed) || (producer != nil && owner != producer) {
		return nil
	}
	now := s.now()
	s.expireIngress(now)
	if producer != nil {
		// A latched new lease, node, or config for this same authenticated
		// subject/device prevents its superseded ingress retaining receipts.
		for old := range s.live {
			if old != b && old.Device == b.Device && old.Principal == b.Principal {
				s.retireIngress(old)
			}
		}
	}
	if id == ([16]byte{}) || !now.Before(until) {
		s.retireIngress(b)
		return nil
	}
	old, ok := s.live[b]
	if ok && old.id == id {
		old.until = until
		s.live[b] = old
		return old.epoch
	}
	if ok {
		s.retireIngress(b)
	}
	if len(s.live) >= 32 {
		return nil
	}
	epoch := new(strictchecks.IngressEpoch)
	s.live[b] = liveIngress{id: id, until: until, epoch: epoch}
	return epoch
}
func (g *FieldGatewayReceiver) Observe(target string, scope strictchecks.ReceiptScope, issued, seen time.Time, path strictchecks.PathWitness) bool {
	return g != nil && g.store != nil && g.store.put(fieldGatewayRole, g.store.gateway, fieldSample{target: target, scope: scope, issued: issued, at: seen, path: path})
}
func (e *FieldEndpointReceiver) Observe(target string, scope strictchecks.ReceiptScope, seen time.Time) bool {
	return e != nil && e.store != nil && e.store.put(fieldEndpointRole, e.store.endpoint, fieldSample{target: target, scope: scope, at: seen})
}

// Receive consumes the exact file and the digest independently bound by the
// protected file intake; neither intake capability nor digest comes from HTTP.
func (f *FieldFileReceiver) Receive(target string, scope strictchecks.ReceiptScope, bound time.Time, raw []byte, expected [32]byte) bool {
	if f == nil || f.store == nil || len(raw) == 0 || len(raw) > strictchecks.MaxImportBytes || sha256.Sum256(raw) != expected {
		return false
	}
	return f.store.put(fieldFileRole, f.store.files, fieldSample{target: target, scope: scope, at: bound, digest: expected, raw: raw})
}

type fieldGate struct {
	source  FieldLeaseSource
	adapter *FieldEvidenceAdapter
	target  string
}

func (g fieldGate) PinLocal(c context.Context, d string, use func(strictchecks.Binding) error) error {
	return g.PinRound(c, d, "", func(b strictchecks.Binding, _ strictchecks.RoundEvidence) error { return use(b) })
}
func (g fieldGate) PinRound(c context.Context, d, id string, use func(strictchecks.Binding, strictchecks.RoundEvidence) error) error {
	t, ok := c.Value(strictCheckPrincipalKey{}).(strictCheckTicket)
	if !ok || t.pin == nil || t.principal == "" || c.Err() != nil {
		return strictchecks.ErrDenied
	}
	called := false
	res, decision := error(strictchecks.ErrDenied), error(strictchecks.ErrDenied)
	err := g.source.WithFieldLease(c, d, func(l strictchecks.FieldLease) error {
		if called || l.Device != d || l.Generation == 0 || !g.adapter.store.now().Before(l.Until) {
			return strictchecks.ErrDenied
		}
		called = true
		b := strictchecks.Binding{Principal: t.principal, Device: d, ActiveNode: l.Node, Config: l.Config, Instance: l.Instance, LeaseGeneration: l.Generation}
		res = t.pin(c, func() error {
			s := g.adapter.store
			s.mu.Lock()
			defer s.mu.Unlock()
			now := s.now()
			if !now.Before(l.Until) {
				return strictchecks.ErrDenied
			}
			s.expireIngress(now)
			live := s.live[b]
			e := strictchecks.RoundEvidence{LeaseUntil: l.Until, IngressTracked: true, LiveIngress: live.id, LiveIngressEpoch: live.epoch, LiveIngressUntil: live.until}
			if id != "" {
				key := fieldKey{d, t.principal, id}
				e.ReceiptConflict = s.receiptState(key) == fieldReceiptsContradictory
				if f, ok := s.fileRounds[key]; ok && f.retired && f.reg == s.producers[fieldFileRole].file &&
					f.exchange.Scope.Owner == b && live.owns(f.exchange.Scope) && f.exchange.Target == g.target {
					e.RetiredFileScope = f.exchange.Scope
				}
				if gw, ok := s.gateway[key]; ok && gw.scope.Owner == b && live.owns(gw.scope) && gw.target == g.target {
					e.Issued, e.GatewaySeen, e.GatewayScope, e.Path = gw.issued, gw.at, gw.scope, gw.path
				}
				if ep, ok := s.endpoint[key]; ok && ep.scope.Owner == b && live.owns(ep.scope) && ep.target == g.target {
					e.EndpointSeen, e.EndpointScope = ep.at, ep.scope
				}
				if f, ok := s.files[key]; ok && f.scope.Owner == b && live.owns(f.scope) && f.target == g.target {
					e.ReportBound, e.FileScope, e.ReportSHA256 = f.at, f.scope, f.digest
				}
			}
			decision = use(b, e)
			if id != "" && live.epoch != nil && !s.now().Before(live.until) {
				// Passage of time is not blocked by the read pin. Do not
				// return a protected view or successful intake if it expired
				// during use; the next read can show an uncorrelated view.
				s.retireIngress(b)
				return strictchecks.ErrDenied
			}
			if !s.now().Before(l.Until) {
				return strictchecks.ErrDenied
			}
			return decision
		})
		return res
	})
	// Only a capacity refusal returned unchanged by the pinned operation
	// is public. Failures of the lease or session itself stay indistinct.
	if decision == strictchecks.ErrBusy && res == decision && err == decision && c.Err() == nil {
		return decision
	}
	if !called || err != nil || res != nil || decision != nil {
		return strictchecks.ErrDenied
	}
	return nil
}
func (h *strictChecksPreview) readField(ctx context.Context, d, id string) (strictchecks.View, error) {
	a := h.field.Evidence
	if a != nil {
		h.coord.RefreshFieldIngress(ctx, d)
		a.collect(ctx, h.coord, d, id, h.field.FixedTarget)
	}
	v, err := h.coord.Read(ctx, d, id)
	if err != nil || a == nil || a.store == nil || v.Terminal != nil || v.State != strictchecks.Completed {
		return v, err
	}
	t, ok := ctx.Value(strictCheckPrincipalKey{}).(strictCheckTicket)
	if !ok {
		return strictchecks.View{}, strictchecks.ErrDenied
	}
	s := a.store
	s.mu.Lock()
	s.expireIngress(s.now())
	f, ok := s.files[fieldKey{d, t.principal, id}]
	owned := ok && s.live[f.scope.Owner].owns(f.scope)
	s.mu.Unlock()
	if !owned || f.target != h.field.FixedTarget || f.scope.Run != v.Run {
		return v, nil
	}
	// Immutable bytes; parsing occurs outside all runtime / receipt pins. Missing,
	// malformed or nonmatching files cannot suppress a valid partial gateway view.
	_ = h.coord.ImportIngressTerminal(ctx, d, id, f.scope, bytes.NewReader(f.raw))
	return h.coord.Read(ctx, d, id)
}
