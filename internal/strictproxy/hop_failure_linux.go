//go:build linux

package strictproxy

import (
	"context"
	"slices"
	"time"

	"wayfinder/internal/model"
	"wayfinder/internal/ports"
	"wayfinder/internal/settings"
)

// ProductReadFailedHop returns only the one-based position and the exact
// check time. It cannot resolve names, fetch nodes, start probes or renew a
// lease. A missing, stale, replaced or unconfirmed sample returns zero.
func ProductReadFailedHop(ctx context.Context, device model.StrictDevice, revision uint64, asOf time.Time, nodes []string) (int, time.Time) {
	if ctx == nil || ctx.Err() != nil || !idPattern.MatchString(device.ID) || revision == 0 || asOf.IsZero() || len(nodes) == 0 || len(nodes) > 8 {
		return 0, time.Time{}
	}
	srv, e := ports.Use[service](ctx)
	m, ok := srv.(*manager)
	if e != nil || !ok || m == nil || !m.pinCheckRead(ctx) {
		return 0, time.Time{}
	}
	defer m.unpinCheckRead()
	view := m.view.Load()
	v := m.entries[device.ID]
	if view == nil || !view.view.Supported || !view.view.GuardHealthy || v == nil || v.failedHop == nil ||
		v.view.Device != device || device.Paused || !device.UpstreamConfirmed || device.Failover != (model.StrictPairPlan{}) ||
		v.view.State != model.StrictBlocked || !v.view.ResidentGuard || v.view.LastCheck == nil ||
		v.session != nil || v.pair != nil || !v.lease.IsZero() || v.productReceipt != "" || v.domain.uncertain || v.domain.fenceUnknown {
		return 0, time.Time{}
	}
	f := v.failedHop
	now := m.now()
	if f.owner != v || f.published != view || f.device != device || f.revision != revision || f.generation != v.fieldGeneration ||
		f.at.IsZero() || !v.view.LastCheck.Equal(f.at) || asOf.Before(f.at) || asOf.After(now) ||
		now.Sub(f.at) >= leaseSeconds*time.Second || f.position < 1 || f.position > len(nodes) || !slices.Equal(f.nodes, nodes) {
		return 0, time.Time{}
	}
	if err := settings.WithStrictCheckDevice(ctx, m.store, device.ID, func(rev uint64, current model.StrictDevice) error {
		if rev != revision || current != device {
			return errCheckBinding
		}
		return nil
	}); err != nil || ctx.Err() != nil {
		return 0, time.Time{}
	}
	return f.position, f.at
}
