package domainpolicy

import (
	"errors"
	"math"
)

var ErrReviewDraftMismatch = errors.New("local domain policy draft does not match review")

type LocalReviewOperation uint8

const (
	ReviewLocalEdit LocalReviewOperation = iota + 1
	ReviewLocalRollback
)

// LocalReviewBinding records which exact preview the trusted local owner UI
// displayed. It is an in-process comparison value, not an approval, token,
// receipt for a DNS refusal, or active policy. The fields stay private; do
// not serialize this value or reconstruct it from a confirmation request.
type LocalReviewBinding struct {
	operation LocalReviewOperation
	base      ReviewAnchor
	draft     ReviewAnchor
}

// BindLocalReview checks draft shape and captures its presentation identity.
// This does not decide who can approve it or activate anything.
func BindLocalReview(base, draft LocalCheckpoint, op LocalReviewOperation) (LocalReviewBinding, error) {
	b, err := base.Anchor()
	if err != nil {
		return LocalReviewBinding{}, err
	}
	d, err := draft.Anchor()
	if err != nil {
		return LocalReviewBinding{}, err
	}
	if b.Scope != d.Scope || b.Revision == math.MaxUint64 ||
		d.Revision != b.Revision+1 || d.PriorVersion != b.CurrentVersion {
		return LocalReviewBinding{}, ErrReviewDraftMismatch
	}
	switch op {
	case ReviewLocalEdit:
	case ReviewLocalRollback:
		if base.Previous == nil || d.CurrentVersion != b.PriorVersion {
			return LocalReviewBinding{}, ErrReviewDraftMismatch
		}
	default:
		return LocalReviewBinding{}, ErrReviewDraftMismatch
	}
	return LocalReviewBinding{operation: op, base: b, draft: d}, nil
}

// CheckLocalReview only compares the still-live local base and candidate with
// the review retained before owner confirmation. A nil error means "same
// preview", not "authorized" or "enabled". A future caller must independently
// authenticate the owner, preserve the original review in its local session,
// enforce confirmation lifetime and one-use, and atomically recheck the
// genuine live base. Never replace original with a binding derived from the
// candidate supplied at confirmation.
func CheckLocalReview(original LocalReviewBinding, live, draft LocalCheckpoint, op LocalReviewOperation) error {
	if original.operation == 0 {
		return ErrReviewDraftMismatch
	}
	now, err := BindLocalReview(live, draft, op)
	if err != nil {
		return err
	}
	if now != original {
		return ErrReviewDraftMismatch
	}
	return nil
}
