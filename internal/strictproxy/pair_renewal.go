package strictproxy

import (
	"context"
	"errors"
	"time"
)

var (
	errPairKernelUnsupported = errors.New("pair gate: full commit-time capability unavailable")
	errPairKernelStale       = errors.New("pair gate: stale owner or cutoff")
	errPairKernelRejected    = errors.New("pair gate: executor rejected without mutation")
	errPairKernelUncertain   = errors.New("pair gate: execution outcome uncertain")
)

// Reject an unchanged compare token: accepting a no-op as a successful renewal
// would permit multiple callers to get success with the same old cutoff. A
// shorter future cutoff is allowed; the executor checks liveness at commit.
func pairKernelRenewShape(old, until time.Time) bool {
	return !old.IsZero() && !until.IsZero() && !old.Equal(until)
}

type pairLiveRenewer interface {
	Renew(ctx context.Context, old, until time.Time) error
}

// The pinned writer is also the only possible authority for continuing that
// namespace's already-live gate. A Grant-only owner cannot renew.
func (r *pairProbeRuntime) Renew(ctx context.Context, old, until time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !pairKernelRenewShape(old, until) {
		return errPairKernelStale
	}
	if r == nil {
		return errors.Join(errPairKernelUnsupported, errPair)
	}
	owner, ok := r.owner.(pairLiveRenewer)
	if !ok {
		return errors.Join(errPairKernelUnsupported, errPair)
	}
	return owner.Renew(ctx, old, until)
}
