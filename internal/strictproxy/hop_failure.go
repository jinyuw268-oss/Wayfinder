package strictproxy

import (
	"context"
	"time"

	"wayfinder/internal/model"
	"wayfinder/internal/settings"
)

// Only the builder, while inspecting one exact hop of a resolved path, creates
// this type. Health checks that cover DNS and the entire chain are ambiguous.
type hopConfigError struct {
	cause    error
	nodes    []string
	position int
}

func (e *hopConfigError) Error() string { return e.cause.Error() }
func (e *hopConfigError) Unwrap() error { return e.cause }

// An unsuccessful configuration check precedes a new child. Bind it to the
// exact blocked manager entry and publication, never a prior running child.
type hopFailure struct {
	owner                *observed
	published            *snapshot
	device               model.StrictDevice
	revision, generation uint64
	at                   time.Time
	position             int
	nodes                []string
}

func (m *manager) recordFailedHop(ctx context.Context, doc *settings.Document, v *observed, status *model.StrictDeviceStatus, err error) {
	failure, ok := err.(*hopConfigError)
	if !ok || ctx.Err() != nil || doc.Revision < 1 || !status.ResidentGuard || status.State != model.StrictBlocked ||
		status.Device.Paused || !status.Device.UpstreamConfirmed || status.Device.Failover != (model.StrictPairPlan{}) ||
		v.session != nil || v.pair != nil || !v.lease.IsZero() || v.productReceipt != "" || v.domain.uncertain || v.domain.fenceUnknown {
		return
	}
	at := m.now().UTC()
	if at.IsZero() {
		return
	}
	status.LastCheck = &at
	v.failedHop = &hopFailure{owner: v, device: status.Device, revision: uint64(doc.Revision), generation: v.fieldGeneration,
		at: at, position: failure.position, nodes: failure.nodes}
}
