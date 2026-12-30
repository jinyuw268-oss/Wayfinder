package changeplan

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	json "encoding/json/v2"
	"errors"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"
)

type Engine struct {
	mu       sync.Mutex
	enabled  bool
	ready    bool
	poisoned bool
	j        journal
	backend  LabBackend
	auth     Authz
	proof    CheckDeviceConfirmation
	data     ledger
	now      func() time.Time
	lastSeen time.Time
	denials  []Rejection
}

// The caller retains exclusive ownership of the journal until shutdown.
func newEngine(enabled bool, archive journal, backend LabBackend, auth Authz, proof CheckDeviceConfirmation) (*Engine, error) {
	e := &Engine{enabled: enabled, j: archive, backend: backend, auth: auth, proof: proof, now: time.Now}
	if !enabled {
		return e, nil
	}
	if archive == nil || backend == nil || auth == nil || proof == nil {
		return nil, ErrInvalid
	}
	state, err := archive.load()
	if err != nil || !validLedger(state) {
		return nil, ErrStore
	}
	e.data = state
	e.ready = true
	for _, h := range state.Records {
		if h.Status.At.After(e.lastSeen) {
			e.lastSeen = h.Status.At
		}
		if interrupted(h.Status.Phase) {
			e.ready = false
		}
	}
	return e, nil
}

func validClock(t time.Time) bool { return t.Year() >= 2024 && t.Year() <= 2100 }

func (e *Engine) clock() (time.Time, bool) {
	now := e.now().UTC()
	if !validClock(now) || now.Before(e.lastSeen) {
		return now, false
	}
	e.lastSeen = now
	return now, true
}

func allowedPhase(p Phase) bool {
	switch p {
	case Previewed, Preparing, Trial, Committing, Rolling, Reverted, Committed, LocalOnly, Expired, Conflict:
		return true
	default:
		return false
	}
}

func interrupted(p Phase) bool {
	return p == Preparing || p == Trial || p == Committing || p == Rolling
}

func checksum(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func planDigest(p Plan) string {
	p.Digest = ""
	raw, err := json.Marshal(p, json.Deterministic(true))
	if err != nil {
		return ""
	}
	return checksum(raw)
}

func validLedger(d ledger) bool {
	if d.Version != 1 || d.Records == nil || len(d.Records) > maxRecords {
		return false
	}
	keys := make(map[string]bool)
	for id, h := range d.Records {
		p, status := h.Plan, h.Status
		if id != p.ID || status.ID != p.ID || !ident.MatchString(id) || !ident.MatchString(p.Challenge) ||
			!validActor(p.Actor) || !validIntent(p.Intent) || !validChanges(p.Changes, p.Intent) ||
			!validClock(p.CreatedAt) || !p.ExpiresAt.Equal(p.CreatedAt.Add(PreviewLifetime)) ||
			!digestPattern.MatchString(p.Digest) || p.Digest != planDigest(p) || !allowedPhase(status.Phase) ||
			!validClock(status.At) || status.At.Before(p.CreatedAt) {
			return false
		}
		if status.Phase == Trial && !status.ConfirmBy.Equal(status.At.Add(TrialLifetime)) {
			return false
		}
		if h.KeyHash != "" {
			if !digestPattern.MatchString(h.KeyHash) || keys[h.KeyHash] {
				return false
			}
			keys[h.KeyHash] = true
		} else if interrupted(status.Phase) || status.Phase == Committed || status.Phase == Reverted || status.Phase == LocalOnly {
			return false
		}
	}
	return true
}

func makeID() (string, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", ErrUnavailable
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func (e *Engine) safe(ctx context.Context) error {
	if !e.enabled {
		return ErrOff
	}
	if ctx.Err() != nil || !e.ready || e.poisoned {
		return ErrLocal
	}
	return nil
}

func (e *Engine) authorized(ctx context.Context, actor Actor, plan Plan) bool {
	if !validActor(actor) || actor != plan.Actor || ctx.Err() != nil ||
		!e.auth(ctx, actor, plan.Intent.Kind, plan.Intent.TargetID) {
		return false
	}
	for _, c := range plan.Changes {
		if !e.auth(ctx, actor, plan.Intent.Kind, c.ObjectID) {
			return false
		}
		// A fixed-source token rotation uses a refresh-shaped signed plan.
		// Keep the distinct administrator grant live through the final
		// durable publication, including replays and sweep/revoke checks.
		if plan.Intent.Kind == RefreshApprovedFeed && c.Previous == "credential" && !e.auth(ctx, actor, "subscription.replaceSecret", c.ObjectID) {
			return false
		}
	}
	return ctx.Err() == nil
}

func (e *Engine) persist(next ledger) error {
	if !validLedger(next) || e.j.save(next) != nil {
		e.poisoned = true
		e.ready = false
		return ErrStore
	}
	e.data = next
	return nil
}

func (e *Engine) put(h history) error {
	next := e.data
	next.Records = maps.Clone(next.Records)
	next.Records[h.Plan.ID] = h
	return e.persist(next)
}

func overlaps(a, b []Change) bool {
	for _, d := range a {
		for _, e := range b {
			if d.ObjectID == e.ObjectID {
				return true
			}
		}
	}
	return false
}

func (e *Engine) Preview(ctx context.Context, actor Actor, in Intent) (Plan, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := e.safe(ctx); err != nil {
		return Plan{}, err
	}
	now, ok := e.clock()
	if !ok {
		return Plan{}, ErrLocal
	}
	if !validActor(actor) || !validIntent(in) || !e.auth(ctx, actor, in.Kind, in.TargetID) {
		e.noteRejection(actor, "preview", "not-authorized", now)
		return Plan{}, ErrDenied
	}
	if in.Kind == ReplaceApprovedExit && (!CredentialV11CounterFits(actor.Generation) || !CredentialV11CounterFits(in.ExpectedRevision)) {
		return Plan{}, ErrInvalid
	}
	resolved, err := e.backend.Resolve(ctx, in)
	if err != nil {
		return Plan{}, err
	}
	changes := slices.Clone(resolved)
	slices.SortFunc(changes, func(a, b Change) int { return strings.Compare(a.ObjectID, b.ObjectID) })
	if !validChanges(changes, in) {
		return Plan{}, ErrConflict
	}
	if in.Kind == ReplaceApprovedExit && slices.ContainsFunc(changes, func(c Change) bool { return !CredentialV11CounterFits(c.Revision) }) {
		return Plan{}, ErrInvalid
	}
	id, err := makeID()
	if err != nil {
		return Plan{}, err
	}
	n, err := makeID()
	if err != nil {
		return Plan{}, err
	}
	p := Plan{ID: id, Challenge: n, CreatedAt: now, ExpiresAt: now.Add(PreviewLifetime), Actor: actor, Intent: in, Changes: changes}
	p.Digest = planDigest(p)
	if !e.authorized(ctx, actor, p) {
		e.noteRejection(actor, "preview", "object-scope-denied", now)
		return Plan{}, ErrDenied
	}
	next := e.data
	next.Records = maps.Clone(next.Records)
	for key, h := range next.Records {
		if (interrupted(h.Status.Phase) || h.Status.Phase == LocalOnly) && overlaps(h.Plan.Changes, changes) {
			return Plan{}, ErrConflict
		}
		if !interrupted(h.Status.Phase) && h.Status.Phase != LocalOnly && now.Sub(h.Status.At) >= ResultLifetime {
			delete(next.Records, key)
		}
	}
	if _, collision := next.Records[id]; collision || len(next.Records) >= maxRecords {
		return Plan{}, ErrUnavailable
	}
	next.Records[id] = history{Plan: p, Status: Status{ID: id, Phase: Previewed, At: now}}
	if e.persist(next) != nil {
		return Plan{}, ErrStore
	}
	return clip(p), nil
}

func (e *Engine) lookup(ctx context.Context, actor Actor, id, digest string) (history, error) {
	h, found := e.data.Records[id]
	if !found || digest != h.Plan.Digest || !e.authorized(ctx, actor, h.Plan) {
		return history{}, ErrDenied
	}
	return h, nil
}

func step(h history, phase Phase, now time.Time) history {
	h.Status.Phase, h.Status.At = phase, now
	if phase == Trial {
		h.Status.ConfirmBy = now.Add(TrialLifetime)
	}
	return h
}

func hasProtection(p Plan) bool {
	return slices.ContainsFunc(p.Changes, func(c Change) bool { return c.Protected })
}

func (e *Engine) rollback(ctx context.Context, h history, now time.Time) (Status, error) {
	c, release := context.WithTimeout(context.WithoutCancel(ctx), 12*time.Second)
	defer release()
	h = step(h, Rolling, now)
	if !e.poisoned {
		_ = e.put(h)
	}
	// Restoring a protected path can release its hold. Require durable
	// rollback intent and a verified hold before allowing that effect.
	protected := hasProtection(h.Plan)
	canRestore := !protected || (!e.poisoned && e.backend.BlockProtected(c, clip(h.Plan)) == nil)
	if canRestore && e.backend.RestoreOwned(c, clip(h.Plan)) == nil && !e.poisoned {
		reverted := step(h, Reverted, now)
		if e.put(reverted) == nil {
			return reverted.Status, nil
		}
	}
	if protected {
		// Restoration or journal I/O can exhaust the rollback deadline.
		// Only the restrictive hold receives a fresh, bounded budget.
		hold, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		_ = e.backend.BlockProtected(hold, clip(h.Plan))
		cancel()
	}
	h = step(h, LocalOnly, now)
	if !e.poisoned {
		_ = e.put(h)
	}
	return h.Status, ErrLocal
}

func (e *Engine) Apply(ctx context.Context, actor Actor, id, digest, key string, proof []byte) (Status, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := e.safe(ctx); err != nil {
		return Status{}, err
	}
	now, ok := e.clock()
	if !ok {
		return Status{}, ErrLocal
	}
	h, err := e.lookup(ctx, actor, id, digest)
	if err != nil || !ident.MatchString(key) || len(key) < 16 {
		e.noteRejection(actor, "apply", "binding-denied", now)
		return Status{}, ErrDenied
	}
	keyHash := checksum([]byte(actor.DeviceID + "\x00" + key))
	for _, v := range e.data.Records {
		if v.KeyHash == keyHash {
			if v.Plan.ID == id && v.Plan.Digest == digest {
				return e.observedStatus(ctx, v)
			}
			return Status{}, ErrConflict
		}
	}
	if !now.Before(h.Plan.ExpiresAt) {
		if h.Status.Phase == Previewed {
			_ = e.put(step(h, Expired, now))
		}
		return Status{}, ErrExpired
	}
	if h.Status.Phase != Previewed || len(proof) < 8 || len(proof) > 1024 ||
		e.proof(ctx, actor, clip(h.Plan), proof) != nil || !e.authorized(ctx, actor, h.Plan) {
		e.noteRejection(actor, "apply", "proof-or-scope-denied", now)
		return Status{}, ErrDenied
	}
	for _, other := range e.data.Records {
		if (interrupted(other.Status.Phase) || other.Status.Phase == LocalOnly) && overlaps(other.Plan.Changes, h.Plan.Changes) {
			return Status{}, ErrConflict
		}
	}
	if e.backend.StillCurrent(ctx, clip(h.Plan)) != nil {
		if e.put(step(h, Conflict, now)) != nil {
			return Status{}, ErrStore
		}
		return Status{}, ErrConflict
	}
	h.KeyHash = keyHash
	h = step(h, Preparing, now)
	if e.put(h) != nil {
		return Status{}, ErrStore
	}
	if hasProtection(h.Plan) {
		if e.backend.BlockProtected(ctx, clip(h.Plan)) != nil || e.backend.CloseOldFlows(ctx, clip(h.Plan)) != nil {
			return e.rollback(ctx, h, now)
		}
	}
	ev, err := e.backend.VerifyCandidate(ctx, clip(h.Plan))
	fresh, current := e.clock()
	if err != nil || !current || !fresh.Before(h.Plan.ExpiresAt) ||
		!sufficientFor(ctx, e.backend, h.Plan, ev) || !e.authorized(ctx, actor, h.Plan) {
		return e.rollback(ctx, h, now)
	}
	if e.backend.ApplyOwned(ctx, clip(h.Plan)) != nil || !e.authorized(ctx, actor, h.Plan) {
		return e.rollback(ctx, h, fresh)
	}
	fresh, current = e.clock()
	if !current {
		return e.rollback(ctx, h, now)
	}
	h = step(h, Trial, fresh)
	if e.put(h) != nil {
		return e.rollback(ctx, h, fresh)
	}
	return h.Status, nil
}

func (e *Engine) Confirm(ctx context.Context, actor Actor, id, digest string) (Status, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := e.safe(ctx); err != nil {
		return Status{}, err
	}
	h, err := e.lookup(ctx, actor, id, digest)
	if err != nil {
		return Status{}, err
	}
	if h.Status.Phase == Committed {
		if err := e.afterDurableCommit(ctx, h); err != nil {
			return step(h, LocalOnly, h.Status.At).Status, err
		}
		return e.observedStatus(ctx, h)
	}
	if h.Status.Phase != Trial {
		return Status{}, ErrConflict
	}
	now, ok := e.clock()
	if !ok {
		return e.rollback(ctx, h, h.Status.At)
	}
	if !now.Before(h.Status.ConfirmBy) {
		return e.rollback(ctx, h, now)
	}
	ev, err := e.backend.VerifyTrial(ctx, clip(h.Plan))
	fresh, current := e.clock()
	if err != nil || !current || !fresh.Before(h.Status.ConfirmBy) ||
		!sufficientFor(ctx, e.backend, h.Plan, ev) || !e.authorized(ctx, actor, h.Plan) {
		return e.rollback(ctx, h, now)
	}
	h = step(h, Committing, fresh)
	if e.put(h) != nil {
		return e.rollback(ctx, h, fresh)
	}
	// Committing is still reversible. Its journal write and the backend's
	// final checks may each consume the rest of the trial window.
	if !e.authorized(ctx, actor, h.Plan) {
		return e.rollback(ctx, h, fresh)
	}
	beforeFinal, current := e.clock()
	if !current || !beforeFinal.Before(h.Status.ConfirmBy) {
		return e.rollback(ctx, h, e.lastSeen)
	}
	if e.backend.FinalizeOwned(ctx, clip(h.Plan)) != nil || !e.authorized(ctx, actor, h.Plan) {
		return e.rollback(ctx, h, beforeFinal)
	}
	commitAt, current := e.clock()
	if !current || !commitAt.Before(h.Status.ConfirmBy) {
		return e.rollback(ctx, h, e.lastSeen)
	}
	// Bind the decision to this last check. Once Committed is durable, a
	// later release still requires authorization but cannot undo the commit.
	h = step(h, Committed, commitAt)
	if e.put(h) != nil {
		return e.rollback(ctx, h, commitAt)
	}
	if err := e.afterDurableCommit(ctx, h); err != nil {
		return step(h, LocalOnly, h.Status.At).Status, err
	}
	return e.observedStatus(ctx, h)
}

func (e *Engine) observedStatus(ctx context.Context, h history) (Status, error) {
	if h.Status.Phase == Committed {
		if _, holds := e.backend.(durableCommitRelease); holds {
			if observer, ok := e.backend.(durableCommitState); !ok || !observer.CommitEffective(ctx, clip(h.Plan)) {
				return step(h, LocalOnly, h.Status.At).Status, ErrLocal
			}
		}
	}
	return h.Status, nil
}

func (e *Engine) afterDurableCommit(ctx context.Context, h history) error {
	if b, ok := e.backend.(durableCommitRelease); ok {
		if !e.authorized(ctx, h.Plan.Actor, h.Plan) || b.AfterDurableCommit(ctx, clip(h.Plan)) != nil {
			return ErrLocal
		}
	}
	return nil
}

func (e *Engine) Status(ctx context.Context, actor Actor, id, digest string) (Status, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := e.safe(ctx); err != nil {
		return Status{}, err
	}
	h, err := e.lookup(ctx, actor, id, digest)
	if err != nil {
		return Status{}, err
	}
	return e.observedStatus(ctx, h)
}

func (e *Engine) Abort(ctx context.Context, actor Actor, id, digest string) (Status, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := e.safe(ctx); err != nil {
		return Status{}, err
	}
	h, err := e.lookup(ctx, actor, id, digest)
	if err != nil {
		return Status{}, err
	}
	if h.Status.Phase != Trial {
		return Status{}, ErrConflict
	}
	now, ok := e.clock()
	if !ok {
		now = h.Status.At
	}
	return e.rollback(ctx, h, now)
}

// Sweep needs no mobile session. Missing authority or elapsed trial time
// triggers rollback, not a later replay. A trusted startup must call
// Recover before permitting any work if an unresolved transaction existed.
func (e *Engine) Sweep(ctx context.Context) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.enabled {
		return ErrOff
	}
	if !e.ready || e.poisoned {
		return ErrLocal
	}
	now, sane := e.clock()
	var all error
	for _, h := range e.data.Records {
		if h.Status.Phase != Trial {
			continue
		}
		if !sane || !now.Before(h.Status.ConfirmBy) || !e.authorized(ctx, h.Plan.Actor, h.Plan) {
			when := now
			if !sane {
				when = h.Status.At
			}
			_, failed := e.rollback(ctx, h, when)
			all = errors.Join(all, failed)
		}
	}
	return all
}

func (e *Engine) Recover(ctx context.Context) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.enabled {
		return ErrOff
	}
	if e.ready {
		return nil
	}
	if e.poisoned {
		return ErrStore
	}
	now, sane := e.clock()
	var all error
	for _, h := range e.data.Records {
		if interrupted(h.Status.Phase) {
			when := now
			if !sane {
				when = h.Status.At
			}
			_, failed := e.rollback(ctx, h, when)
			all = errors.Join(all, failed)
		}
	}
	e.ready = !e.poisoned && sane
	return all
}
