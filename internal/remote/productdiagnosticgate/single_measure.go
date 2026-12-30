package productdiagnosticgate

import (
	"context"
	"sync/atomic"
	"time"
)

// ExactNodeLease must hold the approved concrete instance and target seal at
// the effect boundary, not look up a mutable node name again. It exposes only
// the head-only, no-retry primitive from the local owner, never a URL or selector.
// No legacy scheduler or fallback route is accepted by this adapter.
type ExactNodeLease interface {
	WithApprovedInstance(ctx context.Context, node ApprovedNode,
		use func(headOnce func(context.Context) (int, error)) error) error
}

// NewSingleMeasurement adapts only a provisioned exact-instance lease. A
// caller must keep diagnostics off on stock kernels that do not provide one.
func NewSingleMeasurement(lease ExactNodeLease, now func() time.Time) (func(context.Context, ApprovedNode) (int, error), error) {
	if lease == nil || now == nil {
		return nil, ErrUnavailable
	}
	return func(ctx context.Context, approved ApprovedNode) (int, error) {
		if ctx == nil || ctx.Err() != nil || !approved.Scope.valid() ||
			!digest.MatchString(approved.NodeInstanceDigest) || !digest.MatchString(approved.DestinationSeal) {
			return 0, ErrUnavailable
		}
		var invoked atomic.Bool
		var result int
		err := lease.WithApprovedInstance(ctx, approved, func(head func(context.Context) (int, error)) error {
			if !invoked.CompareAndSwap(false, true) || head == nil || ctx.Err() != nil {
				return ErrUnavailable
			}
			start := now()
			status, err := head(ctx)
			duration := now().Sub(start)
			if err != nil || status < 200 || status >= 300 || ctx.Err() != nil ||
				duration < 0 || duration > 1500*time.Millisecond {
				return ErrUnavailable
			}
			result = int(max(1, duration.Milliseconds()))
			return nil
		})
		if err != nil || result == 0 || ctx.Err() != nil {
			return 0, ErrUnavailable
		}
		return result, nil
	}, nil
}
