// Package changeplan owns the opt-in maintenance ledger. The transaction
// engine handles opaque references, never raw credentials or commands.
package changeplan

import (
	"context"
	"errors"
	"regexp"
	"time"
)

var (
	ErrOff         = errors.New("maintenance capability disabled")
	ErrDenied      = errors.New("current authority insufficient")
	ErrEvidence    = errors.New("required independent verification failed")
	ErrInvalid     = errors.New("invalid maintenance request")
	ErrConflict    = errors.New("affected object changed; new preview required")
	ErrStore       = errors.New("maintenance journal unavailable")
	ErrLocal       = errors.New("hold protection; trusted local action required")
	ErrExpired     = errors.New("operation no longer confirmable")
	ErrUnavailable = errors.New("management adapter unavailable")
)

var ident = regexp.MustCompile("^[A-Za-z0-9_-]{1,64}$")
var digestPattern = regexp.MustCompile("^[a-f0-9]{64}$")

type Kind string

const (
	SelectMember        Kind = "proxy.select"
	ChangeProtectedExit Kind = "strict.changeExit"
	PauseProtected      Kind = "strict.pause"
	ResumeProtected     Kind = "strict.resume"
	CheckProtected      Kind = "strict.check"
	RefreshApprovedFeed Kind = "subscription.refresh"
	UpdateApprovedChain Kind = "chain.update"
	CheckChain          Kind = "chain.test"
	EditChain           Kind = "chain.edit"
	ReplaceApprovedExit Kind = "exit.replaceSecret"
)

type Phase string

const (
	Previewed  Phase = "preview"
	Preparing  Phase = "preparing"
	Rolling    Phase = "rollingBack"
	Trial      Phase = "awaitingConfirmation"
	Committing Phase = "committing"
	Committed  Phase = "confirmed"
	Reverted   Phase = "rolledBack"
	LocalOnly  Phase = "needsLocal"
	Expired    Phase = "expired"
	Conflict   Phase = "conflict"
)

const (
	PreviewLifetime = 2 * time.Minute
	TrialLifetime   = 60 * time.Second
	ResultLifetime  = 24 * time.Hour
	maxRecords      = 128
	maxChanges      = 32
)

// CredentialV11CounterFits is the v1.1 mobile wire range, not a limit
// on the persisted local uint64 state. Keep it in sync with Android Long.
func CredentialV11CounterFits(counter uint64) bool {
	return counter > 0 && counter <= 1<<63-1
}

// Actor is established by the trusted session adapter. Neither Kind nor any
// request accepts raw user role, verification bits or credentials.
type Actor struct {
	DeviceID   string `json:"deviceId"`
	Generation uint64 `json:"generation"`
}

type Intent struct {
	Kind             Kind   `json:"kind"`
	TargetID         string `json:"targetId"`
	CandidateID      string `json:"candidateId"`
	ExpectedRevision uint64 `json:"expectedRevision"`
}

// Change describes a single server-resolved affected object. Choice values
// are approved opaque IDs or secret handles, never arbitrary URLs or secrets.
type Change struct {
	ObjectID     string `json:"objectId"`
	Revision     uint64 `json:"revision"`
	Previous     string `json:"previous"`
	Next         string `json:"next"`
	Protected    bool   `json:"protected"`
	RequiredHops uint8  `json:"requiredHops"`
}

type Plan struct {
	ID        string    `json:"id"`
	Digest    string    `json:"digest"`
	Challenge string    `json:"challenge"`
	CreatedAt time.Time `json:"createdAt"`
	ExpiresAt time.Time `json:"expiresAt"`
	Actor     Actor     `json:"actor"`
	Intent    Intent    `json:"intent"`
	Changes   []Change  `json:"changes"`
}

type Status struct {
	ID        string    `json:"id"`
	Phase     Phase     `json:"phase"`
	At        time.Time `json:"at"`
	ConfirmBy time.Time `json:"confirmBy,omitempty"`
}

type Authz func(context.Context, Actor, Kind, string) bool

// CheckDeviceConfirmation must verify a new protected device signature over
// this plan (challenge, digest, original generation and expiry). No caller
// boolean may stand in for trusted user verification.
type CheckDeviceConfirmation func(context.Context, Actor, Plan, []byte) error

type Evidence struct {
	IndependentGuard bool
	DNSVerified      bool
	IdentityVerified bool
	ExitVerified     bool
	VerifiedHops     uint8
}

// LabBackend is intentionally typed and closed to general execution.
// ApplyOwned and RestoreOwned must compare versions atomically and journal
// ownership with the object update. A displaced local edit is not overwritten.
type LabBackend interface {
	Resolve(context.Context, Intent) ([]Change, error)
	StillCurrent(context.Context, Plan) error
	BlockProtected(context.Context, Plan) error
	CloseOldFlows(context.Context, Plan) error
	VerifyCandidate(context.Context, Plan) (Evidence, error)
	ApplyOwned(context.Context, Plan) error
	VerifyTrial(context.Context, Plan) (Evidence, error)
	FinalizeOwned(context.Context, Plan) error
	// RestoreOwned restores only if this plan still owns the exact versions
	// and the old trust path is still valid; otherwise it leaves guard in
	// place and returns ErrConflict or ErrEvidence.
	RestoreOwned(context.Context, Plan) error
}

type history struct {
	Plan   Plan
	Status Status
	// Client idempotency values are represented only by an SHA256 checksum.
	KeyHash string
}

type ledger struct {
	Version uint64
	Records map[string]history
}

type journal interface {
	load() (ledger, error)
	save(ledger) error
}

func known(kind Kind) bool {
	switch kind {
	case SelectMember, ChangeProtectedExit, PauseProtected, ResumeProtected, CheckProtected, RefreshApprovedFeed, UpdateApprovedChain, CheckChain, EditChain, ReplaceApprovedExit:
		return true
	default:
		return false
	}
}

func validActor(actor Actor) bool {
	return digestPattern.MatchString(actor.DeviceID) && actor.Generation != 0
}

func validIntent(in Intent) bool {
	return known(in.Kind) && ident.MatchString(in.TargetID) && ident.MatchString(in.CandidateID) && in.ExpectedRevision != 0
}

func validChanges(changes []Change, intent Intent) bool {
	if len(changes) == 0 || len(changes) > maxChanges {
		return false
	}
	main, protected, prior := false, false, ""
	for _, c := range changes {
		if !ident.MatchString(c.ObjectID) || c.ObjectID <= prior || c.Revision == 0 || c.Revision == ^uint64(0) ||
			!ident.MatchString(c.Previous) || !ident.MatchString(c.Next) || c.Previous == c.Next ||
			(c.Protected && (c.RequiredHops < 1 || c.RequiredHops > 2)) || (!c.Protected && c.RequiredHops != 0) {
			return false
		}
		prior = c.ObjectID
		protected = protected || c.Protected
		if c.ObjectID == intent.TargetID {
			main = c.Revision == intent.ExpectedRevision && c.Next == intent.CandidateID
		}
	}
	if !main || (intent.Kind == ChangeProtectedExit && !protected) {
		return false
	}
	switch intent.Kind {
	case CheckChain, EditChain:
		if len(changes) < 2 || intent.Kind == CheckChain && intent.CandidateID != "test" {
			return false
		}
		for _, c := range changes {
			if !c.Protected || c.RequiredHops != 2 || c.Previous != intent.TargetID || c.Next != intent.CandidateID || c.Revision != intent.ExpectedRevision {
				return false
			}
		}
	case PauseProtected, ResumeProtected, CheckProtected:
		return len(changes) == 1 && protected && string(intent.Kind) == "strict."+intent.CandidateID
	}
	return true
}

// Pause verifies actual revocation, not a working egress path. The reduced
// predicate applies only to a single protected pause, never to activation.
type productNonRoutingEvidence interface {
	VerifiedNonProtected(context.Context, Plan) bool
}

func sufficientFor(ctx context.Context, b LabBackend, p Plan, ev Evidence) bool {
	if p.Intent.Kind == PauseProtected {
		return validChanges(p.Changes, p.Intent) && ev.IndependentGuard && ev.IdentityVerified
	}
	if (p.Intent.Kind == SelectMember || p.Intent.Kind == RefreshApprovedFeed) && len(p.Changes) == 1 && !p.Changes[0].Protected && validChanges(p.Changes, p.Intent) {
		if owner, ok := b.(productNonRoutingEvidence); ok {
			return ev.IdentityVerified && owner.VerifiedNonProtected(ctx, clip(p))
		}
	}
	return sufficient(p.Changes, ev)
}

func sufficient(changes []Change, ev Evidence) bool {
	if !ev.IdentityVerified || !ev.DNSVerified || !ev.ExitVerified {
		return false
	}
	for _, c := range changes {
		if c.Protected && (!ev.IndependentGuard || ev.VerifiedHops < c.RequiredHops) {
			return false
		}
	}
	return true
}

func clip(p Plan) Plan {
	out := p
	out.Changes = append([]Change(nil), p.Changes...)
	return out
}
