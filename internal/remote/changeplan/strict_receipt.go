package changeplan

import (
	"context"
	"crypto/subtle"
	"time"
)

// ReadStrictReceipt redacts one exact journal record. Unlike Status, it never
// creates or resumes a writer Actor. Only product code can derive its trusted
// receipt scope and install a fresh, same-generation authorization check.
func (e *Engine) ReadStrictReceipt(ctx context.Context, scope, id, digest string, intent Intent,
	stillAuthorized func() bool,
) (Status, error) {
	if ctx == nil || ctx.Err() != nil || !validActor(Actor{DeviceID: scope, Generation: 1}) ||
		intent.Kind != ChangeProtectedExit || stillAuthorized == nil || !stillAuthorized() {
		return Status{}, ErrDenied
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := e.safe(ctx); err != nil {
		return Status{}, err
	}
	h, found := e.data.Records[id]
	if !found || len(digest) != len(h.Plan.Digest) ||
		subtle.ConstantTimeCompare([]byte(digest), []byte(h.Plan.Digest)) != 1 ||
		subtle.ConstantTimeCompare([]byte(scope), []byte(h.Plan.Actor.DeviceID)) != 1 || h.Plan.Intent != intent ||
		len(h.Plan.Changes) != 1 || !h.Plan.Changes[0].Protected || h.Plan.Changes[0].ObjectID != intent.TargetID ||
		h.Plan.Changes[0].Next != intent.CandidateID || h.Plan.Changes[0].Revision != intent.ExpectedRevision {
		return Status{}, ErrDenied
	}
	// A rollback of the wall clock, or an observation before a durable
	// status timestamp, must not resurrect an expired receipt.
	eligible := func() bool {
		now, sane := e.clock()
		return sane && ctx.Err() == nil && strictReceiptWindow(now, h.Plan.CreatedAt, h.Status.At) && stillAuthorized()
	}
	if !eligible() {
		return Status{}, ErrDenied
	}
	status, err := e.observedStatus(ctx, h)
	if !eligible() {
		return Status{}, ErrDenied
	}
	return strictReceiptProjection(status, h.Plan.ExpiresAt, e.lastSeen), err
}

// A preview is not evidence that no pending caller could still start. Only
// at its original expiry may that still-unchanged journal entry read as
// expired. The query does not activate, roll back, or update the journal.
func strictReceiptProjection(status Status, previewUntil, checked time.Time) Status {
	if status.Phase == Previewed && !previewUntil.IsZero() && !checked.Before(previewUntil) {
		status.Phase = Expired
		status.At = checked
		status.ConfirmBy = time.Time{}
	}
	return status
}

func strictReceiptWindow(now, created, at time.Time) bool {
	return validClock(now) && validClock(created) && validClock(at) && !at.Before(created) &&
		!now.Before(created) && !now.Before(at) && now.Before(created.Add(ResultLifetime))
}
