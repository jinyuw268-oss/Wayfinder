package ports

import (
	"context"
	"time"

	"wayfinder/internal/model"
)

// ProductRouteNodeSource is the optional, process-local proof that the same
// durable settings revision and published outbound catalog remain current.
// It is not a lease, a serializable identifier, or permission to change traffic.
type ProductRouteNodeSource interface {
	ProductRouteSource(ctx context.Context, revision int64) func(context.Context) bool
}

// ProductRouteGeneration joins the settings and catalog read used by
// configuration generation to one observed ready kernel configuration. Its
// pointer has identity: a same-PID/outbound-tag apply or a process restart must
// publish a different value. It is valid only in the same local process.
type ProductRouteGeneration struct {
	revision int64
	ready    time.Time
	current  func(context.Context) bool
}

func NewProductRouteGeneration(revision int64, ready time.Time, current func(context.Context) bool) *ProductRouteGeneration {
	if revision < 1 || ready.IsZero() || current == nil {
		return nil
	}
	return &ProductRouteGeneration{revision: revision, ready: ready.UTC(), current: current}
}

func (g *ProductRouteGeneration) Revision() int64  { return g.revision }
func (g *ProductRouteGeneration) Ready() time.Time { return g.ready }
func (g *ProductRouteGeneration) SourceCurrent(ctx context.Context) bool {
	return g != nil && ctx != nil && ctx.Err() == nil && g.current(ctx)
}

// ProductRouteKernel is read-only. Callers must separately check the source
// and must never treat an observation as a lease on future kernel activity.
type ProductRouteKernel interface {
	ProductRouteGeneration(context.Context) *ProductRouteGeneration
}

// ProductRouteCache only reads observations bound to this exact generation
// before and after the direct node request. It never queues a measurement.
type ProductRouteCache interface {
	ProductCachedNodes(context.Context, *ProductRouteGeneration, []string) map[string]model.NodeProbe
}
