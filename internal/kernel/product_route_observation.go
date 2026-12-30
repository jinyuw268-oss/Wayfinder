package kernel

import (
	"context"
	"time"

	"wayfinder/internal/model"
	"wayfinder/internal/ports"
)

type productRouteProof struct {
	revision int64
	current  func(context.Context) bool
}

func (m *Manager) captureProductRoutes(ctx context.Context, revision int64) productRouteProof {
	src, err := ports.Lookup[ports.NodeSource](m.hub)
	if p, ok := src.(ports.ProductRouteNodeSource); err == nil && ok {
		return productRouteProof{revision: revision, current: p.ProductRouteSource(ctx, revision)}
	}
	return productRouteProof{}
}

func (p productRouteProof) ready(ctx context.Context) *ports.ProductRouteGeneration {
	if p.current == nil || ctx.Err() != nil || !p.current(ctx) {
		return nil
	}
	return ports.NewProductRouteGeneration(p.revision, time.Now(), p.current)
}

func (m *Manager) invalidateProductRoutes(cur *runningKernel) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if cur != nil && m.proc == cur {
		cur.productRoutes, cur.productRouteProof = nil, productRouteProof{}
	}
}

func (m *Manager) publishProductRoutes(ctx context.Context, cur *runningKernel, proof productRouteProof) {
	next := proof.ready(ctx)
	m.mu.Lock()
	defer m.mu.Unlock()
	if cur != nil && m.proc == cur && !cur.stopping && !cur.fallback && m.state == model.KernelRunning && next != nil {
		cur.productRouteProof, cur.productRoutes = proof, next
	}
}

// No file/graph locks or external requests are taken here. A caller that has
// a candidate snapshot must check SourceCurrent separately.
func (m *Manager) ProductRouteGeneration(ctx context.Context) *ports.ProductRouteGeneration {
	if ctx == nil || ctx.Err() != nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	cur := m.proc
	if cur == nil || cur.p == nil || cur.stopping || cur.fallback || m.state != model.KernelRunning {
		return nil
	}
	select {
	case <-cur.p.Done():
		return nil
	default:
		return cur.productRoutes
	}
}
