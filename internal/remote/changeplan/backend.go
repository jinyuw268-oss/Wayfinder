package changeplan

import (
	"context"
	"time"
)

// durableCommitRelease is optional. A separate protection plane may not
// release a confirmed path until the transaction ledger is durably committed.
type durableCommitRelease interface {
	AfterDurableCommit(context.Context, Plan) error
}

// A journal commit can precede the guard's independent acknowledgement.
// Status and idempotent retries must not report effectiveness from the
// journal line alone and never trigger release while merely reading.
type durableCommitState interface {
	CommitEffective(context.Context, Plan) bool
}

// CredentialCandidate is an opaque reference to an authorized isolated
// candidate, never either credential. A separate maintenance preview must confirm it.
type CredentialCandidate struct {
	Reference string   `json:"reference"`
	Revision  uint64   `json:"revision"`
	Targets   []string `json:"targets"`
	// The product stager owns this deadline. Only an explicitly negotiated
	// product response may include it. It does not schedule data deletion.
	ValidUntil time.Time `json:"-"`
}

type CredentialStageBackend interface {
	CredentialStagingAvailable() bool
	StageCredential(context.Context, string, []byte, func(context.Context, string) bool) (CredentialCandidate, error)
}
