package productwrite

import (
	"context"
	"time"

	"wayfinder/internal/remote/changeplan"
)

// The deadline reaches the engine before it acquires its mutex. Recheck at
// each backend operation that can advance or release the candidate, including
// after engine-local journal fsyncs. This cannot cancel a completed effect;
// backend implementations must also honor context while they hold their locks.
// A restrictive guard hold and RestoreOwned intentionally bypass this wrapper:
// compensating rollback is independent of expired mobile authorization.
type deadlineBackend struct {
	GuardedBackend
	now func() time.Time
}

func permitsWriteEffect(ctx context.Context, now time.Time, plan changeplan.Plan, step Step) bool {
	p, ok := ctx.Value(writeWindowKey{}).(pending)
	cmd := p.c.Command
	return ok && ctx.Err() == nil && p.live(now) && cmd.Step == step && cmd.OperationID == plan.ID &&
		cmd.Digest == plan.Digest && cmd.Choice == plan.Intent.CandidateID && cmd.ExpectedRevision == plan.Intent.ExpectedRevision
}

func (b deadlineBackend) CloseOldFlows(ctx context.Context, plan changeplan.Plan) error {
	if !permitsWriteEffect(ctx, b.now(), plan, StepTrial) {
		return changeplan.ErrExpired
	}
	return b.GuardedBackend.CloseOldFlows(ctx, plan)
}

func (b deadlineBackend) VerifyCandidate(ctx context.Context, plan changeplan.Plan) (changeplan.Evidence, error) {
	if !permitsWriteEffect(ctx, b.now(), plan, StepTrial) {
		return changeplan.Evidence{}, changeplan.ErrExpired
	}
	return b.GuardedBackend.VerifyCandidate(ctx, plan)
}

func (b deadlineBackend) ApplyOwned(ctx context.Context, plan changeplan.Plan) error {
	if !permitsWriteEffect(ctx, b.now(), plan, StepTrial) {
		return changeplan.ErrExpired
	}
	return b.GuardedBackend.ApplyOwned(ctx, plan)
}

func (b deadlineBackend) VerifyTrial(ctx context.Context, plan changeplan.Plan) (changeplan.Evidence, error) {
	if !permitsWriteEffect(ctx, b.now(), plan, StepConfirm) {
		return changeplan.Evidence{}, changeplan.ErrExpired
	}
	return b.GuardedBackend.VerifyTrial(ctx, plan)
}

func (b deadlineBackend) FinalizeOwned(ctx context.Context, plan changeplan.Plan) error {
	if !permitsWriteEffect(ctx, b.now(), plan, StepConfirm) {
		return changeplan.ErrExpired
	}
	return b.GuardedBackend.FinalizeOwned(ctx, plan)
}

func (b deadlineBackend) AfterDurableCommit(ctx context.Context, plan changeplan.Plan) error {
	if !permitsWriteEffect(ctx, b.now(), plan, StepConfirm) {
		return changeplan.ErrExpired
	}
	return b.GuardedBackend.AfterDurableCommit(ctx, plan)
}
