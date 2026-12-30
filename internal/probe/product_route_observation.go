package probe

import (
	"context"

	"wayfinder/internal/model"
	"wayfinder/internal/ports"
)

const maxProductCachedNodeTags = 10000

func (s *scheduler) productRouteGeneration(ctx context.Context) *ports.ProductRouteGeneration {
	kernel, err := ports.Lookup[ports.KernelController](s.hub)
	if reader, ok := kernel.(ports.ProductRouteKernel); err == nil && ok {
		return reader.ProductRouteGeneration(ctx)
	}
	return nil
}

// markProductRouteLocked associates only a direct node measurement with the
// generation observed on both sides of that request. Group delay writes the
// same ordinary cache but must not inherit evidence for any member.
func (s *scheduler) markProductRouteLocked(tag string, g *ports.ProductRouteGeneration) {
	if g == nil {
		delete(s.productRouteTags, tag)
		return
	}
	if s.productRouteGenerationSeen != g {
		s.productRouteGenerationSeen = g
		s.productRouteTags = make(map[string]struct{})
	}
	if len(s.productRouteTags) < maxProductCachedNodeTags {
		s.productRouteTags[tag] = struct{}{}
	}
}

func (s *scheduler) ProductCachedNodes(ctx context.Context, g *ports.ProductRouteGeneration, tags []string) map[string]model.NodeProbe {
	if ctx == nil || ctx.Err() != nil || g == nil || len(tags) > maxProductCachedNodeTags {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if g != s.productRouteGenerationSeen || s.stopped {
		return nil
	}
	out := make(map[string]model.NodeProbe, len(tags))
	for _, tag := range tags {
		if _, ok := s.productRouteTags[tag]; ok && s.testing[tag] == 0 {
			p := s.latest[tag]
			// Telemetry never needs a failure reason, endpoint or status body.
			if p.TestedAt != nil && !p.TestedAt.Before(g.Ready()) && passed(p) {
				at := p.TestedAt.UTC()
				out[tag] = model.NodeProbe{Status: p.Status, TestedAt: &at, DelayMs: p.DelayMs}
			}
		}
	}
	return out
}
