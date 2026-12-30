package productwrite

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"math"
	"strings"
	"sync"
	"time"

	"wayfinder/internal/remote/changeplan"
	"wayfinder/internal/remote/trustprep"
)

const (
	challengeTTL = 25 * time.Second
	maxPending   = 128
	maxBinding   = 128
)

type VerifyAssertion func(context.Context, string) (trustprep.Principal, error)

// A ProofBinding is only a read of owner-controlled enrollment state. It is
// not a permit and must never be obtained from an IPC peer's claimed role,
// generation, key or identity. The core checks it against the Store as well.
type ProofBinding struct {
	PublicKey  string
	Generation uint64
}
type ReadProofBinding func(context.Context, string, trustprep.Principal) (ProofBinding, error)

// GuardedBackend must keep trial traffic held until the local journal really
// records Confirm and must report whether a committed result is effective.
// It must honor cancellation at its mutation/release boundaries; RestoreOwned
// instead receives a fresh, bounded safety context, even on caller expiry.
type GuardedBackend interface {
	changeplan.LabBackend
	AfterDurableCommit(context.Context, changeplan.Plan) error
	CommitEffective(context.Context, changeplan.Plan) bool
}
type Target struct {
	RemoteID string
	LocalID  string
	Choices  []string
}
type Options struct {
	Explicit     bool
	RouterID     string
	JournalDir   string
	Trust        *trustprep.Store
	Verify       VerifyAssertion
	CurrentProof ReadProofBinding
	Backend      GuardedBackend
	StopBackend  func() error
	Targets      []Target
}
type target struct {
	local   string
	choices map[string]bool
}
type pending struct {
	c             Challenge
	issued        time.Time
	deadline      time.Time // monotonic counterpart of the signed wall-clock expiry
	phaseWall     time.Time // additional trusted cutoff, set only for this request
	assertionHash [32]byte
	principal     trustprep.Principal
	epoch         <-chan struct{}
}
type binding struct {
	device                 changeplan.Actor
	target, choice, digest string
	revision               uint64
	until                  time.Time
	preview                phaseWindow
	trial                  phaseWindow
}
type lease struct {
	permit          trustprep.Permit
	until           time.Time
	epoch           <-chan struct{}
	trustGeneration uint64
}
type verifiedApply struct {
	c      Challenge
	sig    []byte
	actor  changeplan.Actor
	permit trustprep.Permit
}
type applyKey struct{}
type writeWindowKey struct{}

func (p pending) live(now time.Time) bool {
	return !now.Before(p.issued) && now.Before(p.deadline) && now.UnixMilli() < p.c.ExpiresUnixMS &&
		(p.phaseWall.IsZero() || now.Before(p.phaseWall))
}

type phaseWindow struct {
	wall, monotonic time.Time
}

func phaseDeadline(now, expires time.Time) phaseWindow {
	return phaseWindow{expires, now.Add(expires.Sub(now))}
}

type Service struct {
	lifetime  context.Context
	cancel    context.CancelFunc
	watchDone chan struct{}
	once      sync.Once
	closeErr  error
	calls     sync.WaitGroup

	router      string
	trust       *trustprep.Store
	verify      VerifyAssertion
	proof       ReadProofBinding
	targets     map[string]target
	byLocal     map[string]string
	stopBackend func() error
	engine      *changeplan.Engine
	closeEngine func() error
	now         func() time.Time

	mu         sync.Mutex
	closing    bool
	challenges map[string]pending
	bindings   map[string]binding
	leases     map[changeplan.Actor]lease
	nextActor  uint64
}

// Open opens only a previously provisioned private journal. Ownership of the
// single backend transfers on success. No listener or route is started. The
// ordinary manager and its settings listener are not owned by this service.
func Open(parent context.Context, opt Options) (*Service, error) {
	if !opt.Explicit || parent == nil || parent.Err() != nil || !namePattern.MatchString(opt.RouterID) ||
		opt.Trust == nil || opt.Verify == nil || opt.CurrentProof == nil ||
		opt.Backend == nil || opt.StopBackend == nil || len(opt.Targets) == 0 || len(opt.Targets) > 8 {
		return nil, changeplan.ErrOff
	}
	targets := make(map[string]target, len(opt.Targets))
	local := make(map[string]string, len(opt.Targets))
	for _, t := range opt.Targets {
		if t.RemoteID == "catalog" || !namePattern.MatchString(t.RemoteID) || !namePattern.MatchString(t.LocalID) ||
			t.RemoteID == t.LocalID || targets[t.RemoteID].local != "" || local[t.LocalID] != "" ||
			len(t.Choices) < 2 || len(t.Choices) > 16 {
			return nil, changeplan.ErrInvalid
		}
		choices := make(map[string]bool, len(t.Choices))
		for _, c := range t.Choices {
			if !namePattern.MatchString(c) || choices[c] {
				return nil, changeplan.ErrInvalid
			}
			choices[c] = true
		}
		targets[t.RemoteID], local[t.LocalID] = target{t.LocalID, choices}, t.RemoteID
	}
	for name, t := range targets {
		if local[name] != "" {
			return nil, changeplan.ErrInvalid
		}
		for c := range t.choices {
			if local[c] != "" {
				return nil, changeplan.ErrInvalid
			}
		}
	}

	var seed [8]byte
	if _, err := rand.Read(seed[:]); err != nil {
		return nil, changeplan.ErrUnavailable
	}
	ctx, cancel := context.WithCancel(parent)
	s := &Service{lifetime: ctx, cancel: cancel, watchDone: make(chan struct{}),
		router: opt.RouterID, trust: opt.Trust, verify: opt.Verify, proof: opt.CurrentProof, targets: targets, byLocal: local,
		stopBackend: opt.StopBackend, now: time.Now, challenges: make(map[string]pending), bindings: make(map[string]binding), leases: make(map[changeplan.Actor]lease), nextActor: binary.BigEndian.Uint64(seed[:]) & math.MaxInt64}
	e, closeEngine, err := changeplan.OpenLab(opt.JournalDir, true, deadlineBackend{opt.Backend, s.now}, s.allowed, s.verifyEngineApply)
	if err != nil {
		cancel()
		return nil, err
	}
	if err = e.Recover(ctx); err != nil && !errors.Is(err, changeplan.ErrLocal) {
		cancel()
		_ = closeEngine()
		return nil, err
	}
	s.engine, s.closeEngine = e, closeEngine
	if ctx.Err() != nil {
		cancel()
		_ = closeEngine()
		return nil, changeplan.ErrOff
	}
	go func() {
		defer close(s.watchDone)
		defer cancel()
		_ = e.RunLabWatchdog(ctx, 200*time.Millisecond, opt.Trust.Changes, nil)
	}()
	go func() {
		<-ctx.Done()
		_ = s.Close()
	}()
	return s, nil
}

// OwnsAuthority matches the exact, already-open exclusive local trust store.
// It does not open another store or relay authorization claims.
func (s *Service) OwnsAuthority(router string, store *trustprep.Store) bool {
	return s != nil && s.lifetime.Err() == nil && router == s.router && store != nil && store == s.trust
}

// Lifetime closes every session when the owning local write service stops.
func (s *Service) Lifetime() context.Context { return s.lifetime }

// ReadRejectionsLocally requires the local owner's current login and is
// independent of all device permits and remote transaction receipts.
func (s *Service) ReadRejectionsLocally(ctx context.Context, fresh func(context.Context) error) ([]changeplan.Rejection, error) {
	if s == nil || s.lifetime == nil || s.lifetime.Err() != nil || s.engine == nil {
		return nil, changeplan.ErrOff
	}
	return s.engine.ReadRejectionsLocally(ctx, fresh)
}

// CanBeginOperation is discovery only for an existing fully proved local
// permit. Begin and Execute still verify the assertion, signature and scope.
func (s *Service) CanBeginOperation(permit trustprep.Permit) bool {
	if s == nil || s.lifetime.Err() != nil {
		return false
	}
	for id := range s.targets {
		if s.trust.AllowsLabMaintenance(permit, string(changeplan.ChangeProtectedExit), id) {
			return true
		}
	}
	return false
}

// AllowsCommand is a private transport scope precheck. Its answer is not a
// permit and must never be used to bypass the core's independent Execute proof.
func (s *Service) AllowsCommand(permit trustprep.Permit, command Command) bool {
	if s == nil || s.lifetime.Err() != nil || !command.Valid() {
		return false
	}
	_, exists := s.bound(command)
	return exists && s.trust.AllowsLabMaintenance(permit, string(changeplan.ChangeProtectedExit), command.Target)
}

// Close cancels new writes, waits for limited in-flight callers, and lets the
// engine attempt a final safe rollback with the local guard still present.
// Failure does not grant any lease. Committed configuration isn't forgotten.
func (s *Service) Close() error {
	if s == nil {
		return nil
	}
	s.once.Do(func() {
		s.mu.Lock()
		s.closing = true
		s.mu.Unlock()
		s.cancel()
		s.calls.Wait()
		<-s.watchDone
		local, done := context.WithTimeout(context.Background(), 12*time.Second)
		defer done()
		s.closeErr = errors.Join(s.engine.Sweep(local), s.closeEngine(), s.stopBackend())
		s.mu.Lock()
		clear(s.challenges)
		clear(s.bindings)
		clear(s.leases)
		s.mu.Unlock()
	})
	return s.closeErr
}

func (s *Service) enter(ctx context.Context) (context.Context, func(), error) {
	if s == nil || ctx == nil || ctx.Err() != nil {
		return nil, nil, changeplan.ErrOff
	}
	s.mu.Lock()
	if s.closing || s.lifetime.Err() != nil {
		s.mu.Unlock()
		return nil, nil, changeplan.ErrOff
	}
	s.calls.Add(1)
	s.mu.Unlock()
	call, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(s.lifetime, cancel)
	return call, func() { stop(); cancel(); s.calls.Done() }, nil
}

func assertionOK(raw string) bool {
	return 16 <= len(raw) && len(raw) <= 16<<10 && strings.Count(raw, ".") == 2 &&
		!strings.ContainsAny(raw, " \t\n\r\x00")
}
func principalHash(who trustprep.Principal) string {
	h := sha256.Sum256([]byte(who.Issuer + "\x00" + who.Subject))
	return hex.EncodeToString(h[:])
}
func samePrincipal(a, b trustprep.Principal) bool {
	return a.Issuer == b.Issuer && a.Subject == b.Subject && a.Expiry.Equal(b.Expiry)
}

func (s *Service) bound(t Command) (target, bool) {
	entry, ok := s.targets[t.Target]
	return entry, ok && entry.choices[t.Choice]
}

func (s *Service) readKey(ctx context.Context, id string, who trustprep.Principal) (*ecdsa.PublicKey, uint64, error) {
	current, err := s.proof(ctx, id, who)
	if err != nil || current.Generation == 0 || current.Generation > math.MaxInt64 {
		return nil, 0, changeplan.ErrDenied
	}
	enrolled, err := s.trust.PublicKeyForDeviceProof(id, who)
	if err != nil || enrolled != current.PublicKey || len(enrolled) > 256 {
		return nil, 0, changeplan.ErrDenied
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(enrolled)
	keyHash := sha256.Sum256(raw)
	if err != nil || hex.EncodeToString(keyHash[:]) != id {
		return nil, 0, changeplan.ErrDenied
	}
	pubValue, err := x509.ParsePKIXPublicKey(raw)
	pub, ok := pubValue.(*ecdsa.PublicKey)
	if err != nil || !ok || pub.Curve != elliptic.P256() {
		return nil, 0, changeplan.ErrDenied
	}
	return pub, current.Generation, nil
}

// Begin mints a bounded one-use proof for an exact command. It never gets a
// permit, changes settings, or returns operation/guard/business metadata.
func (s *Service) Begin(ctx context.Context, in BeginRequest) (Challenge, error) {
	ctx, done, err := s.enter(ctx)
	if err != nil {
		return Challenge{}, err
	}
	defer done()
	if !assertionOK(in.Assertion) || !digestPattern.MatchString(in.DeviceID) || !in.Command.Valid() {
		return Challenge{}, changeplan.ErrDenied
	}
	if _, ok := s.bound(in.Command); !ok {
		return Challenge{}, changeplan.ErrDenied
	}
	who, err := s.verify(ctx, in.Assertion)
	now := s.now()
	if err != nil || who.Issuer == "" || who.Subject == "" || !now.Before(who.Expiry) || ctx.Err() != nil {
		return Challenge{}, changeplan.ErrDenied
	}
	epoch := s.trust.Changes()
	_, generation, err := s.readKey(ctx, in.DeviceID, who)
	if err != nil || epoch != s.trust.Changes() {
		return Challenge{}, changeplan.ErrDenied
	}
	var raw [32]byte
	if _, err = rand.Read(raw[:]); err != nil {
		return Challenge{}, changeplan.ErrUnavailable
	}
	until := now.Add(challengeTTL)
	if who.Expiry.Before(until) {
		until = who.Expiry
	}
	c := Challenge{ID: base64.RawURLEncoding.EncodeToString(raw[:]), RouterID: s.router, PrincipalDigest: principalHash(who),
		DeviceID: in.DeviceID, Generation: generation, ExpiresUnixMS: until.UnixMilli(), Command: in.Command}
	s.mu.Lock()
	defer s.mu.Unlock()
	// The signed Unix millisecond cutoff is rounded down. Translate it once
	// against the monotonic clock, so a later wall-clock rollback cannot stretch
	// the request while it awaits the engine or a backend lock.
	p := pending{c: c, issued: now, deadline: now.Add(time.UnixMilli(c.ExpiresUnixMS).Sub(now)),
		assertionHash: sha256.Sum256([]byte(in.Assertion)), principal: who, epoch: epoch}
	now = s.now()
	if s.closing || ctx.Err() != nil || s.lifetime.Err() != nil || !p.live(now) {
		return Challenge{}, changeplan.ErrDenied
	}
	perDevice := 0
	for id, p := range s.challenges {
		if !p.live(now) || p.epoch != epoch {
			delete(s.challenges, id)
			continue
		}
		if p.c.DeviceID == in.DeviceID {
			perDevice++
		}
	}
	if len(s.challenges) >= maxPending || perDevice >= 4 {
		return Challenge{}, changeplan.ErrUnavailable
	}
	s.challenges[c.ID] = p
	return c, nil
}

func (s *Service) consume(ctx context.Context, in SignedRequest) (pending, error) {
	if !assertionOK(in.Assertion) || !in.Command.Valid() || !noncePattern.MatchString(in.ChallengeID) ||
		!digestPattern.MatchString(in.DeviceID) || len(in.Signature) < 8 || len(in.Signature) > 112 {
		return pending{}, changeplan.ErrDenied
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.challenges[in.ChallengeID]
	if !ok {
		return pending{}, changeplan.ErrDenied
	}
	sum := sha256.Sum256([]byte(in.Assertion))
	// A different caller cannot consume someone else's challenge with a
	// guessed ID. The correctly bound caller gets only one attempt.
	if p.c.DeviceID != in.DeviceID || subtle.ConstantTimeCompare(sum[:], p.assertionHash[:]) != 1 {
		return pending{}, changeplan.ErrDenied
	}
	delete(s.challenges, in.ChallengeID)
	now := s.now()
	if s.closing || ctx.Err() != nil || !p.live(now) ||
		!p.c.ValidFor(s.router, in.DeviceID, in.Command) {
		return pending{}, changeplan.ErrDenied
	}
	return p, nil
}

func (s *Service) remember(receiptScope string, generation uint64, p trustprep.Permit, until time.Time, epoch <-chan struct{}) (changeplan.Actor, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	if s.closing || !now.Before(until) || epoch == nil {
		return changeplan.Actor{}, false
	}
	// Store changes close the previous epoch before issuing a new one.
	// Reject a delayed holder before pruning records for the active epoch.
	select {
	case <-epoch:
		return changeplan.Actor{}, false
	default:
	}
	var actor changeplan.Actor
	for previous, v := range s.leases {
		if v.epoch != epoch || (previous.DeviceID == receiptScope && v.trustGeneration != generation) {
			delete(s.leases, previous)
		} else if previous.DeviceID == receiptScope {
			actor = previous
		} else if !now.Before(v.until) {
			delete(s.leases, previous)
		}
	}
	if actor.DeviceID == "" {
		if len(s.leases) >= 64 || s.nextActor == math.MaxUint64 {
			return changeplan.Actor{}, false
		}
		s.nextActor++
		actor = changeplan.Actor{DeviceID: receiptScope, Generation: s.nextActor}
	}
	s.leases[actor] = lease{p, until, epoch, generation}
	return actor, true
}

func (s *Service) allowed(ctx context.Context, a changeplan.Actor, kind changeplan.Kind, local string) bool {
	remote := s.byLocal[local]
	if ctx.Err() != nil || s.lifetime.Err() != nil || kind != changeplan.ChangeProtectedExit || remote == "" {
		return false
	}
	s.mu.Lock()
	v, ok := s.leases[a]
	closing := s.closing
	now := s.now()
	s.mu.Unlock()
	if p, signed := ctx.Value(writeWindowKey{}).(pending); signed && !p.live(now) {
		return false
	}
	return !closing && ok && now.Before(v.until) && v.epoch == s.trust.Changes() && s.trust.AllowsLabMaintenance(v.permit, string(kind), remote)
}

func (s *Service) ownership(cmd Command, a changeplan.Actor) (binding, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.bindings[cmd.OperationID]
	return v, ok && !s.closing && s.now().Before(v.until) && v.device == a &&
		v.target == cmd.Target && v.choice == cmd.Choice && v.revision == cmd.ExpectedRevision && v.digest == cmd.Digest
}

func (s *Service) phaseScope(p pending, a changeplan.Actor) (pending, bool) {
	cmd := p.c.Command
	if cmd.Step == StepPreview {
		return p, p.live(s.now())
	}
	v, ok := s.ownership(cmd, a)
	if !ok {
		return pending{}, false
	}
	var scope phaseWindow
	switch cmd.Step {
	case StepTrial:
		scope = v.preview
	case StepConfirm, StepAbort:
		scope = v.trial
	default:
		return pending{}, false
	}
	if scope.wall.IsZero() {
		return pending{}, false
	}
	if scope.monotonic.Before(p.deadline) {
		p.deadline = scope.monotonic
	}
	p.phaseWall = scope.wall
	return p, p.live(s.now())
}

func (s *Service) rememberTrial(cmd Command, a changeplan.Actor, cutoff time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.bindings[cmd.OperationID]
	if !ok || s.closing || v.device != a || cutoff.IsZero() || !v.trial.wall.IsZero() {
		return // A re-signed idempotent response must not extend the first trial.
	}
	v.trial = phaseDeadline(s.now(), cutoff)
	s.bindings[cmd.OperationID] = v
}

func (s *Service) verifyEngineApply(ctx context.Context, a changeplan.Actor, p changeplan.Plan, sig []byte) error {
	v, ok := ctx.Value(applyKey{}).(verifiedApply)
	_, own := s.ownership(v.c.Command, a)
	if !ok || v.actor != a || p.Actor != a || v.c.Command.Step != StepTrial ||
		!own || p.ID != v.c.Command.OperationID || p.Digest != v.c.Command.Digest ||
		p.Intent.TargetID != s.targets[v.c.Command.Target].local || p.Intent.CandidateID != v.c.Command.Choice ||
		p.Intent.ExpectedRevision != v.c.Command.ExpectedRevision || subtle.ConstantTimeCompare(v.sig, sig) != 1 ||
		!permitsWriteEffect(ctx, s.now(), p, StepTrial) ||
		!s.trust.VerifyLabMaintenanceSignature(v.permit, v.c.SigningBytes(), sig) {
		return changeplan.ErrDenied
	}
	return nil
}

func (s *Service) createPreview(ctx context.Context, a changeplan.Actor, cmd Command, t target) (Result, error) {
	p, err := s.engine.Preview(ctx, a, changeplan.Intent{Kind: changeplan.ChangeProtectedExit,
		TargetID: t.local, CandidateID: cmd.Choice, ExpectedRevision: cmd.ExpectedRevision})
	if err != nil {
		return Result{}, err
	}
	if len(p.Changes) != 1 || p.Changes[0].ObjectID != t.local || !p.Changes[0].Protected || !t.choices[p.Changes[0].Previous] ||
		p.Changes[0].Next != cmd.Choice || p.Changes[0].Revision != cmd.ExpectedRevision || p.Changes[0].Previous == cmd.Choice ||
		(p.Changes[0].RequiredHops != 1 && p.Changes[0].RequiredHops != 2) || !operationPattern.MatchString(p.ID) ||
		!digestPattern.MatchString(p.Digest) {
		return Result{}, changeplan.ErrEvidence
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	for id, v := range s.bindings {
		if !now.Before(v.until) {
			delete(s.bindings, id)
		}
	}
	if s.closing || ctx.Err() != nil || len(s.bindings) >= maxBinding {
		return Result{}, changeplan.ErrUnavailable
	}
	s.bindings[p.ID] = binding{device: a, target: cmd.Target, choice: cmd.Choice, digest: p.Digest,
		revision: cmd.ExpectedRevision, until: now.Add(changeplan.ResultLifetime), preview: phaseDeadline(now, p.ExpiresAt)}
	return Result{Preview: &Preview{OperationID: p.ID, Digest: p.Digest, Target: cmd.Target, Before: p.Changes[0].Previous,
		After: cmd.Choice, Revision: cmd.ExpectedRevision, RequiredHops: p.Changes[0].RequiredHops, ExpiresUnixMS: p.ExpiresAt.UnixMilli()}}, nil
}

// Execute makes no changes unless the recorded one-use challenge, current
// independently verified outer identity, registered P-256 key, generation,
// object-level write rights and exact durable-engine intent all agree.
func (s *Service) Execute(ctx context.Context, in SignedRequest) (Result, error) {
	ctx, done, err := s.enter(ctx)
	if err != nil {
		return Result{}, err
	}
	defer done()
	p, err := s.consume(ctx, in)
	if err != nil {
		return Result{}, err
	}
	ctx, cancel := context.WithDeadline(ctx, p.deadline)
	defer cancel()
	who, err := s.verify(ctx, in.Assertion)
	if err != nil || !samePrincipal(who, p.principal) || !s.now().Before(who.Expiry) ||
		ctx.Err() != nil || p.epoch != s.trust.Changes() {
		return Result{}, changeplan.ErrDenied
	}
	pub, generation, err := s.readKey(ctx, in.DeviceID, who)
	if err != nil || generation != p.c.Generation {
		return Result{}, changeplan.ErrDenied
	}
	sig, err := base64.RawURLEncoding.Strict().DecodeString(in.Signature)
	d := sha256.Sum256(p.c.SigningBytes())
	if err != nil || len(sig) < 8 || len(sig) > 80 || !ecdsa.VerifyASN1(pub, d[:], sig) ||
		p.epoch != s.trust.Changes() || !p.live(s.now()) || ctx.Err() != nil {
		return Result{}, changeplan.ErrDenied
	}
	permit, err := s.trust.PermitAfterDeviceProof(in.DeviceID, who)
	if err != nil {
		return Result{}, changeplan.ErrDenied
	}
	g, until, ok := s.trust.LabMaintenanceLease(permit)
	cmd := in.Command
	if !ok || g != generation || p.epoch != s.trust.Changes() ||
		!s.trust.AllowsLabMaintenance(permit, string(changeplan.ChangeProtectedExit), cmd.Target) {
		return Result{}, changeplan.ErrDenied
	}
	t, known := s.bound(cmd)
	if !known {
		return Result{}, changeplan.ErrDenied
	}
	receiptScope, err := s.trust.ProductReceiptPrincipal(ctx, s.router, in.DeviceID, who, g)
	if err != nil {
		return Result{}, changeplan.ErrDenied
	}
	if cmd.Step == StepStatus {
		intent := changeplan.Intent{Kind: changeplan.ChangeProtectedExit,
			TargetID: t.local, CandidateID: cmd.Choice, ExpectedRevision: cmd.ExpectedRevision}
		v, e := s.engine.ReadStrictReceipt(ctx, receiptScope, cmd.OperationID, cmd.Digest, intent, func() bool {
			current, err := s.trust.ProductReceiptPrincipal(ctx, s.router, in.DeviceID, who, g)
			return err == nil && current == receiptScope && s.lifetime.Err() == nil &&
				s.now().Before(until) && p.live(s.now()) && p.epoch == s.trust.Changes() &&
				s.trust.AllowsLabMaintenance(permit, string(changeplan.ChangeProtectedExit), cmd.Target)
		})
		return receiptFor(v), e
	}
	a, leased := s.remember(receiptScope, g, permit, until, p.epoch)
	p, phaseLive := s.phaseScope(p, a)
	if !leased || !phaseLive || ctx.Err() != nil {
		return Result{}, changeplan.ErrDenied
	}
	ctx, cancelPhase := context.WithDeadline(ctx, p.deadline)
	defer cancelPhase()
	ctx = context.WithValue(ctx, writeWindowKey{}, p)
	var state changeplan.Status
	switch cmd.Step {
	case StepPreview:
		return s.createPreview(ctx, a, cmd, t)
	case StepTrial:
		ctx = context.WithValue(ctx, applyKey{}, verifiedApply{p.c, sig, a, permit})
		state, err = s.engine.Apply(ctx, a, cmd.OperationID, cmd.Digest, cmd.IdempotencyKey, sig)
		if err == nil && state.Phase == changeplan.Trial {
			s.rememberTrial(cmd, a, state.ConfirmBy)
		}
	case StepConfirm:
		state, err = s.engine.Confirm(ctx, a, cmd.OperationID, cmd.Digest)
	case StepAbort:
		state, err = s.engine.Abort(ctx, a, cmd.OperationID, cmd.Digest)
	default:
		return Result{}, changeplan.ErrDenied
	}
	return receiptFor(state), err
}
