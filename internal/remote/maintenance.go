package remote

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"strconv"
	"sync"
	"time"

	"wayfinder/internal/remote/changeplan"
	"wayfinder/internal/remote/trustprep"
)

const MaintenanceSubprotocol = "wayfinder-maintenance-v1.1"

const (
	changePreview = "change.preview"
	changeApply   = "change.apply"
	changeStatus  = "change.status"
	changeConfirm = "change.confirm"
	changeAbort   = "change.rollback"
)

var maintenanceCaps = []string{changePreview, changeApply, changeStatus, changeConfirm, changeAbort}

type maintenanceLease struct {
	token trustprep.Permit
	until time.Time
}

type isolatedMaintenance struct {
	product      *ProductOperations
	local        *trustprep.Store
	lifetime     context.Context
	mu           sync.Mutex
	leases       map[changeplan.Actor]maintenanceLease
	engine       *changeplan.Engine
	stage        changeplan.CredentialStageBackend
	stageEnabled bool
	feed         changeplan.FeedStageBackend
	feedEnabled  bool
}

type maintenanceRequest struct {
	RequestID        string          `json:"requestId"`
	Action           string          `json:"action"`
	Kind             changeplan.Kind `json:"kind,omitempty"`
	TargetID         string          `json:"targetId,omitempty"`
	CandidateID      string          `json:"candidateId,omitempty"`
	ExpectedRevision uint64          `json:"expectedRevision,omitempty"`
	OperationID      string          `json:"operationId,omitempty"`
	Digest           string          `json:"digest,omitempty"`
	IdempotencyKey   string          `json:"idempotencyKey,omitempty"`
	Confirmation     string          `json:"confirmation,omitempty"`
}

// A journal entry may retain the deadline of a completed trial. Only the
// original, validated trial window is actionable on the wire.
type maintenanceOutcome struct {
	ID        string           `json:"id"`
	Phase     changeplan.Phase `json:"phase"`
	At        time.Time        `json:"at"`
	ConfirmBy time.Time        `json:"confirmBy,omitzero"`
}

func maintenanceOutcomeFor(st changeplan.Status) *maintenanceOutcome {
	if st.ID == "" {
		return nil
	}
	out := &maintenanceOutcome{ID: st.ID, Phase: st.Phase, At: st.At}
	if st.Phase == changeplan.Trial && !st.At.IsZero() && st.ConfirmBy.Equal(st.At.Add(changeplan.TrialLifetime)) {
		out.ConfirmBy = st.ConfirmBy
	}
	return out
}

type maintenanceResult struct {
	RequestID string              `json:"requestId"`
	Status    string              `json:"status"`
	Error     string              `json:"error,omitempty"`
	Retryable *bool               `json:"retryable,omitempty"`
	Preview   *changeplan.Plan    `json:"preview,omitempty"`
	Outcome   *maintenanceOutcome `json:"outcome,omitempty"`
}

// A failed write can have durable effects. Its receipt can be queried, but
// an error must never tell the phone to replay the action.
func (out *maintenanceResult) failure(action string, err error) {
	out.Status = "error"
	retry := false
	switch {
	case errors.Is(err, changeplan.ErrDenied):
		out.Error = "forbidden"
	case errors.Is(err, changeplan.ErrLocal), errors.Is(err, changeplan.ErrStore):
		out.Error = "localActionRequired"
	case errors.Is(err, changeplan.ErrConflict):
		out.Error = "staleRevision"
	case errors.Is(err, changeplan.ErrExpired):
		out.Error = "approvalExpired"
	case errors.Is(err, changeplan.ErrInvalid), errors.Is(err, changeplan.ErrOff):
		out.Error = "unsupported"
	case errors.Is(err, changeplan.ErrEvidence):
		out.Error = "guardUnhealthy"
	default:
		out.Error = "unavailable"
		retry = out.Outcome == nil && (action == changeStatus || action == changePreview) &&
			(errors.Is(err, changeplan.ErrUnavailable) || errors.Is(err, context.DeadlineExceeded))
	}
	out.Retryable = &retry
}

func (l *isolatedMaintenance) active() bool {
	return l != nil && l.lifetime != nil && l.lifetime.Err() == nil
}

func (l *isolatedMaintenance) register(p trustprep.Permit) (changeplan.Actor, bool) {
	if !l.active() {
		return changeplan.Actor{}, false
	}
	gen, until, allowed := l.local.LabMaintenanceLease(p)
	if !allowed || gen == 0 || !hexHash.MatchString(p.DeviceID()) {
		return changeplan.Actor{}, false
	}
	a := changeplan.Actor{DeviceID: p.DeviceID(), Generation: gen}
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now().UTC()
	for actor, item := range l.leases {
		if now.After(item.until) || (actor.DeviceID == a.DeviceID && actor != a) {
			delete(l.leases, actor)
		}
	}
	_, exists := l.leases[a]
	if !l.active() || (!exists && len(l.leases) >= 64) {
		return changeplan.Actor{}, false
	}
	l.leases[a] = maintenanceLease{p, until}
	return a, true
}

func (l *isolatedMaintenance) lease(a changeplan.Actor) (trustprep.Permit, bool) {
	l.mu.Lock()
	now := time.Now().UTC()
	p, ok := l.leases[a]
	l.mu.Unlock()
	return p.token, ok && now.Before(p.until) && l.active()
}

func (l *isolatedMaintenance) allowed(ctx context.Context, a changeplan.Actor, kind changeplan.Kind, target string) bool {
	token, ok := l.lease(a)
	return ok && ctx.Err() == nil && l.product != nil && l.product.permits(a.DeviceID, kind, target) && (kind != changeplan.ReplaceApprovedExit || l.stageEnabled) &&
		(kind != changeplan.RefreshApprovedFeed || l.feedEnabled) &&
		l.chainScope(token, kind, target) && l.local.AllowsLabMaintenance(token, string(kind), target)
}

// MaintenanceSigningBytes freezes the device consent for this exact server
// plan, original authority generation and expiry. Unrelated signatures cannot be
// replayed as maintenance confirmation.
func MaintenanceSigningBytes(p changeplan.Plan) []byte {
	var b bytes.Buffer
	b.WriteString("wayfinder-maintenance-confirm-v1\x00")
	for _, f := range []string{p.ID, p.Digest, p.Challenge, p.Actor.DeviceID, strconv.FormatUint(p.Actor.Generation, 10),
		p.ExpiresAt.UTC().Format(time.RFC3339Nano)} {
		var n [4]byte
		binary.BigEndian.PutUint32(n[:], uint32(len(f)))
		b.Write(n[:])
		b.WriteString(f)
	}
	return b.Bytes()
}

func openLocalOperations(ctx context.Context, local *trustprep.Store, backend changeplan.LabBackend, journal string, notices chan<- error, product *ProductOperations) (*isolatedMaintenance, func() error, error) {
	lifetime, cancel := context.WithCancel(ctx)
	m := &isolatedMaintenance{local: local, lifetime: lifetime, leases: make(map[changeplan.Actor]maintenanceLease)}
	m.stage, _ = backend.(changeplan.CredentialStageBackend)
	m.feed, _ = backend.(changeplan.FeedStageBackend)
	m.product = product
	if product != nil {
		m.stageEnabled = m.stage != nil && m.stage.CredentialStagingAvailable()
		m.feedEnabled = m.feed != nil && m.feed.FeedStagingAvailable()
	}
	e, closeEngine, err := changeplan.OpenLab(journal, true, backend, m.allowed,
		func(ctx context.Context, a changeplan.Actor, p changeplan.Plan, sig []byte) error {
			token, ok := m.lease(a)
			if !ok || a != p.Actor || !m.allowed(ctx, a, p.Intent.Kind, p.Intent.TargetID) ||
				!local.VerifyLabMaintenanceSignature(token, MaintenanceSigningBytes(p), sig) {
				return changeplan.ErrDenied
			}
			return nil
		})
	if err != nil {
		cancel()
		return nil, nil, err
	}
	if err = e.Recover(lifetime); err != nil {
		cancel()
		_ = closeEngine()
		return nil, nil, err
	}
	m.engine = e
	wait := make(chan struct{})
	go func() {
		defer close(wait)
		_ = e.RunLabWatchdog(lifetime, 500*time.Millisecond, local.Changes, notices)
	}()
	return m, func() error { cancel(); <-wait; return closeEngine() }, nil
}

func (m *isolatedMaintenance) run(ctx context.Context, wire *tls.Conn, ready Ready, p trustprep.Permit, live func() bool) {
	actor, ok := m.register(p)
	if !ok || !live() {
		return
	}
	ctx = withProductActor(ctx, actor)
	ready.ProtocolMinor = 1
	ready.Capabilities = maintenanceCaps
	if writeFrame(wire, ready) != nil {
		return
	}
	var req maintenanceRequest
	if readFrame(wire, &req) != nil || !ident.MatchString(req.RequestID) || !live() {
		return
	}
	out := maintenanceResult{RequestID: req.RequestID, Status: "ok"}
	onlyPreview := req.OperationID == "" && req.Digest == "" && req.IdempotencyKey == "" && req.Confirmation == ""
	onlyProcedure := req.Kind == "" && req.TargetID == "" && req.CandidateID == "" && req.ExpectedRevision == 0 &&
		ident.MatchString(req.OperationID) && hexHash.MatchString(req.Digest)
	var err error
	switch {
	case req.Action == changePreview && onlyPreview && ident.MatchString(req.TargetID) && ident.MatchString(req.CandidateID):
		var plan changeplan.Plan
		plan, err = m.engine.Preview(ctx, actor, changeplan.Intent{Kind: req.Kind, TargetID: req.TargetID,
			CandidateID: req.CandidateID, ExpectedRevision: req.ExpectedRevision})
		if err == nil {
			out.Preview = &plan
		}
	case req.Action == changeApply && onlyProcedure && ident.MatchString(req.IdempotencyKey) &&
		len(req.IdempotencyKey) >= 16 && len(req.Confirmation) > 0 && len(req.Confirmation) <= 112:
		sig, e := base64.RawURLEncoding.Strict().DecodeString(req.Confirmation)
		req.Confirmation = ""
		if e != nil {
			err = changeplan.ErrDenied
			break
		}
		st, e := m.engine.Apply(ctx, actor, req.OperationID, req.Digest, req.IdempotencyKey, sig)
		err = e
		out.Outcome = maintenanceOutcomeFor(st)
	case onlyProcedure && req.IdempotencyKey == "" && req.Confirmation == "":
		var st changeplan.Status
		switch req.Action {
		case changeStatus:
			st, err = m.engine.Status(ctx, actor, req.OperationID, req.Digest)
		case changeConfirm:
			st, err = m.engine.Confirm(ctx, actor, req.OperationID, req.Digest)
		case changeAbort:
			st, err = m.engine.Abort(ctx, actor, req.OperationID, req.Digest)
		default:
			err = changeplan.ErrInvalid
		}
		out.Outcome = maintenanceOutcomeFor(st)
	default:
		err = changeplan.ErrInvalid
	}
	if err != nil {
		out.failure(req.Action, err)
	}
	if m.product != nil && out.Outcome != nil && req.Action != changeStatus && live() {
		if m.local.ProductOutcome(p, out.Outcome.ID, string(out.Outcome.Phase)) != nil {
			return
		}
	}
	if live() {
		_ = writeFrame(wire, out)
	}
	_ = wire.CloseWrite()
}
