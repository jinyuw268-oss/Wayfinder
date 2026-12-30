package httpserver

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"reflect"
	"sync"
	"time"

	"wayfinder/internal/strictchecks"
)

// FieldProducerIdentity belongs to an independently configured local authority.
// The startup assembler must use the same identity if two registrations would
// refer to the same authority. This is neither a bearer credential nor a wire ID.
type FieldProducerIdentity struct{ _ byte }

func NewFieldProducerIdentity() *FieldProducerIdentity { return new(FieldProducerIdentity) }

type FieldIngressSnapshot struct {
	Owner   strictchecks.Binding
	Ingress [16]byte
	Until   time.Time
}

// FieldRoundQuery is a lookup key, never proof. Controlled sources return
// receipts independently recorded at observation time. In particular the
// endpoint and file readers do not receive the expected exchange/ingress.
type FieldRoundQuery struct {
	Owner  strictchecks.Binding
	Run    strictchecks.Run
	Target string
}
type FieldGatewayReceipt struct {
	Target string
	Scope  strictchecks.ReceiptScope
	Seen   time.Time
	Path   strictchecks.PathWitness
}
type FieldEndpointReceipt struct {
	Target string
	Scope  strictchecks.ReceiptScope
	Seen   time.Time
}
type FieldFileReceipt struct {
	Target string
	Scope  strictchecks.ReceiptScope
	Bound  time.Time
	Raw    []byte
	Digest [sha256.Size]byte
}

// Ingress returns a current, independently observed snapshot, not a cached
// guess. Returning false means unavailable or lost. ArmFieldRound can pass the
// local challenge to a configured observer; without an independent source,
// no endpoint/file evidence is synthesized. All methods run outside runtime,
// coordinator and evidence pins, and must honor the given context.
type FieldGatewaySource interface {
	FieldIngress(context.Context, strictchecks.Binding) (FieldIngressSnapshot, bool)
	ArmFieldRound(context.Context, strictchecks.FieldExchange) bool
	FieldGateway(context.Context, FieldRoundQuery) (FieldGatewayReceipt, bool)
}
type FieldEndpointSource interface {
	FieldEndpoint(context.Context, FieldRoundQuery) (FieldEndpointReceipt, bool)
}
type FieldFileSource interface {
	// The source owns the digest and supplies immutable original bytes from
	// protected intake. Neither comes from the browser's terminal JSON fields.
	FieldFile(context.Context, FieldRoundQuery) (FieldFileReceipt, bool)
}

// FieldFileRoundCallbacks is a scoped process-local capability installed only
// by the current file producer registration. Query alone grants no authority.
type FieldFileRoundCallbacks struct {
	Allow    func(FieldRoundQuery) bool
	Withdraw func(FieldRoundQuery) bool
}

type fieldFileLifecycle interface {
	BindFieldFileLifecycle(FieldFileRoundCallbacks) (func(), error)
}

type fileRegistration struct{ _ byte }

type FieldGatewayProducer struct {
	id     *FieldProducerIdentity
	source FieldGatewaySource
	// Ordering is specific to this source, not the store or the manager pin.
	ingress sync.Mutex
}
type FieldEndpointProducer struct {
	id     *FieldProducerIdentity
	source FieldEndpointSource
}
type FieldFileProducer struct {
	id         *FieldProducerIdentity
	source     FieldFileSource
	mu         sync.Mutex // owns only the current attachment reservation
	attachment *fileProducerAttachment
}

type fileProducerAttachment struct {
	store   *fieldStore
	release func()
}

func NewFieldGatewayProducer(id *FieldProducerIdentity, src FieldGatewaySource) *FieldGatewayProducer {
	return &FieldGatewayProducer{id: id, source: src}
}
func NewFieldEndpointProducer(id *FieldProducerIdentity, src FieldEndpointSource) *FieldEndpointProducer {
	return &FieldEndpointProducer{id, src}
}
func NewFieldFileProducer(id *FieldProducerIdentity, src FieldFileSource) *FieldFileProducer {
	return &FieldFileProducer{id: id, source: src}
}

type fieldRole uint8

const (
	fieldGatewayRole fieldRole = iota
	fieldEndpointRole
	fieldFileRole
)

type fieldProducerSlot struct {
	id    *FieldProducerIdentity
	owner any
	file  *fileRegistration
}

var errFieldProducer = errors.New("independent field source unavailable or already bound")

func trustedSourcePresent(source any) bool {
	if source == nil {
		return false
	}
	v := reflect.ValueOf(source)
	switch v.Kind() {
	case reflect.Pointer, reflect.Map, reflect.Func, reflect.Interface, reflect.Slice, reflect.Chan:
		return !v.IsNil()
	default:
		return true
	}
}
func (s *fieldStore) bind(role fieldRole, id *FieldProducerIdentity, owner, source any, file *fileRegistration) error {
	if s == nil || id == nil || !trustedSourcePresent(source) {
		return errFieldProducer
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.producers[role].owner != nil {
		return errFieldProducer
	}
	for _, p := range s.producers {
		if p.id == id {
			return errFieldProducer
		}
	}
	s.producers[role] = fieldProducerSlot{id: id, owner: owner, file: file}
	// Typed assembly never falls back to direct receipt entry after removal.
	s.managed = true
	// A new identity may not reuse receipts accepted by an earlier writer.
	for b := range s.live {
		s.retireIngress(b)
	}
	return nil
}
func (s *fieldStore) unbind(role fieldRole, owner any) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.producers[role].owner != owner {
		return
	}
	s.producers[role] = fieldProducerSlot{}
	if role == fieldFileRole {
		clear(s.fileRounds)
	}
	for b := range s.live {
		s.retireIngress(b)
	}
}
func (p *FieldGatewayProducer) BindFieldGateway(r *FieldGatewayReceiver) error {
	if p == nil || r == nil {
		return errFieldProducer
	}
	return r.store.bind(fieldGatewayRole, p.id, p, p.source, nil)
}
func (p *FieldGatewayProducer) UnbindFieldGateway(r *FieldGatewayReceiver) {
	if p != nil && r != nil {
		r.store.unbind(fieldGatewayRole, p)
	}
}
func (p *FieldEndpointProducer) BindFieldEndpoint(r *FieldEndpointReceiver) error {
	if p == nil || r == nil {
		return errFieldProducer
	}
	return r.store.bind(fieldEndpointRole, p.id, p, p.source, nil)
}
func (p *FieldEndpointProducer) UnbindFieldEndpoint(r *FieldEndpointReceiver) {
	if p != nil && r != nil {
		r.store.unbind(fieldEndpointRole, p)
	}
}
func (p *FieldFileProducer) BindFieldFileIntake(r *FieldFileReceiver) error {
	if p == nil || r == nil || r.store == nil || p.id == nil || !trustedSourcePresent(p.source) {
		return errFieldProducer
	}
	hook, ok := p.source.(fieldFileLifecycle)
	if !ok {
		return r.store.bind(fieldFileRole, p.id, p, p.source, nil)
	}
	store := r.store
	attachment := &fileProducerAttachment{store: store}
	p.mu.Lock()
	if p.attachment != nil {
		p.mu.Unlock()
		return errFieldProducer
	}
	p.attachment = attachment
	p.mu.Unlock()

	reg := new(fileRegistration)
	release, err := hook.BindFieldFileLifecycle(FieldFileRoundCallbacks{
		Allow:    func(q FieldRoundQuery) bool { return store.fileRoundAction(reg, q, false) },
		Withdraw: func(q FieldRoundQuery) bool { return store.fileRoundAction(reg, q, true) },
	})
	p.mu.Lock()
	// No external code runs under either the producer or the store lock.
	// If unbind raced this registration, the reserved pointer is stale.
	if p.attachment == attachment && err == nil && release != nil {
		err = store.bind(fieldFileRole, p.id, p, p.source, reg)
		if err == nil {
			attachment.release = release
			p.mu.Unlock()
			return nil
		}
	}
	if p.attachment == attachment {
		p.attachment = nil
	}
	p.mu.Unlock()
	if release != nil {
		release()
	}
	return errFieldProducer
}

func (p *FieldFileProducer) UnbindFieldFileIntake(r *FieldFileReceiver) {
	if p == nil || r == nil || r.store == nil {
		return
	}
	p.mu.Lock()
	// Invalidate the exact store capability before invoking the source's release,
	// so a captured older function cannot retire a subsequent registration.
	r.store.unbind(fieldFileRole, p)
	a := p.attachment
	if a != nil && a.store == r.store {
		p.attachment = nil
	}
	p.mu.Unlock()
	if a != nil && a.store == r.store && a.release != nil {
		a.release()
	}
}

func (s *fieldStore) participants() [3]fieldProducerSlot {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.producers
}

func (g fieldGate) PrepareField(ctx context.Context, device string) {
	if ctx == nil || ctx.Err() != nil || g.adapter == nil || g.adapter.store == nil {
		return
	}
	s := g.adapter.store
	p, _ := s.participants()[fieldGatewayRole].owner.(*FieldGatewayProducer)
	if p == nil {
		return
	}
	p.ingress.Lock()
	defer p.ingress.Unlock()
	var owner strictchecks.Binding
	var until time.Time
	if err := g.PinRound(ctx, device, "", func(b strictchecks.Binding, e strictchecks.RoundEvidence) error {
		owner, until = b, e.LeaseUntil
		return nil
	}); err != nil {
		return
	}
	snap, ok := p.source.FieldIngress(ctx, owner)
	if ctx.Err() != nil {
		return
	}
	// Re-pin after source I/O; never install proof for a different generation.
	if err := g.PinRound(ctx, device, "", func(b strictchecks.Binding, e strictchecks.RoundEvidence) error {
		if b != owner {
			return strictchecks.ErrDenied
		}
		until = e.LeaseUntil
		return nil
	}); err != nil {
		return
	}
	if !ok || snap.Owner != owner {
		snap.Ingress = [16]byte{}
		snap.Until = time.Time{}
	}
	if snap.Until.After(until) {
		snap.Until = until
	}
	(&FieldGatewayReceiver{s}).setIngressEpoch(owner, snap.Ingress, snap.Until, p)
}

func (a *FieldEvidenceAdapter) arm(ctx context.Context, c *strictchecks.Coordinator, device, id string, w *strictchecks.Worker, target string) {
	if a == nil || a.store == nil {
		return
	}
	s := a.store
	p, _ := s.participants()[fieldGatewayRole].owner.(*FieldGatewayProducer)
	if p == nil {
		return
	}
	c.ArmFieldExchange(ctx, device, id, w, target, func(x strictchecks.FieldExchange) bool {
		if s.participants()[fieldGatewayRole].owner != p {
			return false
		}
		// Reserve from the authenticated internal exchange, not from a report
		// or a lookup. A full file table never disables gateway observations.
		s.reserveFileRound(x)
		return p.source.ArmFieldRound(ctx, x)
	})
}

type fieldReceiptState uint8

const (
	fieldReceiptsMissing fieldReceiptState = iota
	fieldReceiptsConsistent
	fieldReceiptsContradictory
)

// sourceReceipt checks scope supplied by the original authority, including its
// opaque live epoch and non-replayable exchange. It does not stamp a lookup
// input onto a receipt to manufacture matching proof.
func sourceReceipt(w strictchecks.FieldExchange, target string, scope strictchecks.ReceiptScope, at time.Time) bool {
	return target == w.Target && scope == w.Scope && !at.IsZero() && !at.Before(w.Issued)
}

func (a *FieldEvidenceAdapter) collect(ctx context.Context, c *strictchecks.Coordinator, device, id, target string) {
	if a == nil || a.store == nil || ctx == nil || ctx.Err() != nil {
		return
	}
	w, ok := c.ReadFieldExchange(ctx, device, id, target)
	if !ok {
		return
	}
	s := a.store
	actors := s.participants()
	q := FieldRoundQuery{w.Scope.Owner, w.Scope.Run, w.Target}
	samples := [3]*fieldSample{}
	var contradiction, fileContradiction bool
	if gp, ok := actors[fieldGatewayRole].owner.(*FieldGatewayProducer); ok {
		if r, found := gp.source.FieldGateway(ctx, q); found {
			pathKnown := r.Path.DoHViaExpected != strictchecks.PathUnknown || r.Path.FirstHopApproved != strictchecks.PathUnknown || r.Path.CacheInterference != strictchecks.PathUnknown
			if !sourceReceipt(w, r.Target, r.Scope, r.Seen) ||
				(pathKnown && (r.Path.Scope != w.Scope || r.Path.Sampled.IsZero() || r.Path.Sampled.Before(r.Seen) ||
					r.Path.DoHViaExpected > strictchecks.PathNo || r.Path.FirstHopApproved > strictchecks.PathNo || r.Path.CacheInterference > strictchecks.PathNo)) {
				contradiction = true
			} else {
				samples[fieldGatewayRole] = &fieldSample{target: r.Target, scope: r.Scope, at: r.Seen, issued: w.Issued, path: r.Path}
			}
		}
	}
	if ctx.Err() != nil {
		return
	}
	if ep, ok := actors[fieldEndpointRole].owner.(*FieldEndpointProducer); ok {
		if r, found := ep.source.FieldEndpoint(ctx, q); found {
			if !sourceReceipt(w, r.Target, r.Scope, r.Seen) {
				contradiction = true
			} else {
				samples[fieldEndpointRole] = &fieldSample{target: r.Target, scope: r.Scope, at: r.Seen}
			}
		}
	}
	if ctx.Err() != nil {
		return
	}
	if f, ok := actors[fieldFileRole].owner.(*FieldFileProducer); ok {
		if r, found := f.source.FieldFile(ctx, q); found {
			if !sourceReceipt(w, r.Target, r.Scope, r.Bound) || len(r.Raw) == 0 || len(r.Raw) > strictchecks.MaxImportBytes {
				fileContradiction = true
			} else {
				raw := bytes.Clone(r.Raw)
				if sha256.Sum256(raw) != r.Digest {
					fileContradiction = true
				} else {
					samples[fieldFileRole] = &fieldSample{target: r.Target, scope: r.Scope, at: r.Bound, raw: raw, digest: r.Digest}
				}
			}
		}
	}
	// Sources can block/revoke while sampled. Recheck the exact challenge and
	// pinned owner after callbacks; store admission checks live epoch once more.
	if latest, ok := c.ReadFieldExchange(ctx, device, id, target); !ok || latest != w || ctx.Err() != nil {
		return
	}
	s.acceptParticipants(w, actors, samples, contradiction, fileContradiction)
}

func sameFieldSample(a, b fieldSample) bool {
	return a.target == b.target && a.scope == b.scope && a.at.Equal(b.at) && a.issued.Equal(b.issued) &&
		a.path == b.path && a.digest == b.digest && bytes.Equal(a.raw, b.raw)
}
func (s *fieldStore) acceptParticipants(w strictchecks.FieldExchange, actors [3]fieldProducerSlot, samples [3]*fieldSample, contradiction, fileContradiction bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	s.expireIngress(now)
	if s.producers != actors || !s.live[w.Scope.Owner].owns(w.Scope) {
		return
	}
	start, deadlineOK := time.Parse(time.RFC3339Nano, w.Scope.Run.Deadline)
	if deadlineOK != nil || !now.Before(start) {
		return
	}
	key := fieldKey{w.Scope.Owner.Device, w.Scope.Owner.Principal, w.Scope.Run.RunID}
	if _, found := s.conflict[key]; found {
		return
	}
	if file := actors[fieldFileRole].file; file != nil && !s.fileReadAdmittedLocked(key, w, file, now) {
		samples[fieldFileRole] = nil
		fileContradiction = false
	}
	contradiction = contradiction || fileContradiction
	dst := [3]map[fieldKey]fieldSample{s.gateway, s.endpoint, s.files}
	// Pre-validate all pending values before changing any store. Identical
	// duplicates are inert. A differing receipt for the same exchange is sticky.
	for role, v := range samples {
		if v == nil {
			continue
		}
		if v.at.After(now) || !v.at.Before(start) || (role == int(fieldGatewayRole) && v.path.Sampled.After(now)) {
			contradiction = true
		}
		if old, ok := dst[role][key]; ok && !sameFieldSample(old, *v) {
			contradiction = true
		}
	}
	var seq [3]time.Time
	for role, v := range samples {
		if v != nil {
			seq[role] = v.at
		} else if old, ok := dst[role][key]; ok {
			seq[role] = old.at
		}
	}
	if !seq[0].IsZero() && (!seq[1].IsZero() && seq[1].Before(seq[0]) || !seq[2].IsZero() && seq[2].Before(seq[0])) ||
		!seq[1].IsZero() && !seq[2].IsZero() && seq[2].Before(seq[1]) {
		contradiction = true
	}
	if contradiction {
		for k, v := range s.conflict {
			started, _ := time.Parse(time.RFC3339Nano, v.Run.StartedAt)
			if !now.Before(started.Add(strictchecks.Freshness)) {
				delete(s.conflict, k)
			}
		}
		if len(s.conflict) < 32 {
			s.conflict[key] = w.Scope
		} else {
			s.retireIngress(w.Scope.Owner)
		}
		for _, d := range dst {
			delete(d, key)
		}
		return
	}
	for role, v := range samples {
		if v == nil {
			continue
		}
		if _, ok := dst[role][key]; !ok {
			s.putLocked(dst[role], *v, now)
		}
	}
}

func (s *fieldStore) receiptState(key fieldKey) fieldReceiptState {
	if _, ok := s.conflict[key]; ok {
		return fieldReceiptsContradictory
	}
	if g, ok := s.gateway[key]; ok && g.scope == s.endpoint[key].scope && g.scope == s.files[key].scope {
		return fieldReceiptsConsistent
	}
	return fieldReceiptsMissing
}
