package subscription

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"time"

	"wayfinder/internal/model"
	"wayfinder/internal/settings"
)

// ErrProductGraphUnavailable is intentionally coarse. No subscription
// credentials, configured destination, source fingerprint or node list may
// be sent in a diagnostics or remote response.
var ErrProductGraphUnavailable = errors.New("verified local node generation is unavailable")

// ProductGraphProof is process-local and deliberately opaque. It can detect
// source rebinding, including changes that return to the earlier contents.
// It is not serializable authority or a statement about deployed packet flow.
type ProductGraphProof struct {
	owner *Service
	epoch uint64
}

type productCatalogView struct {
	dependencies [sha256.Size]byte
	epoch        uint64
	signature    string
	exhausted    bool
}

func graphDependencies(d *settings.Document) ([sha256.Size]byte, error) {
	if d == nil {
		return [sha256.Size]byte{}, ErrProductGraphUnavailable
	}
	// Exactly the source settings and seeded label namespaces consumed by
	// recompute. Settings revision itself is checked independently so an
	// unrelated terminal edit cannot be mistaken for a new node selection.
	projection := struct {
		Subscriptions []model.Subscription
		Groups        []model.Group
		Chains        []model.Chain
	}{d.Subscriptions, d.Groups, d.Chains}
	raw, e := json.Marshal(projection)
	if e != nil {
		return [sha256.Size]byte{}, ErrProductGraphUnavailable
	}
	// This digest and the existing effective outbound signature never leave
	// the subscription producer or enter an artifact or log.
	return sha256.Sum256(raw), nil
}

// publishProductGraphLocked is called exactly where current Nodes is
// published, while the same Service mutex protects both snapshots.
func (s *Service) publishProductGraphLocked(dep [sha256.Size]byte, ready bool, nodes string) {
	prev := s.productGraph
	if !ready || prev.exhausted || prev.epoch == ^uint64(0) {
		s.productGraph = productCatalogView{exhausted: true}
		return
	}
	if prev.epoch != 0 && prev.dependencies == dep && prev.signature == nodes {
		return
	}
	s.productGraph = productCatalogView{dependencies: dep, epoch: prev.epoch + 1, signature: nodes}
}

// ProductRouteSource seals a non-mutating observation to the same local node
// producer and durable revision. Failure only disables the optional telemetry.
func (s *Service) ProductRouteSource(ctx context.Context, revision int64) func(context.Context) bool {
	if ctx == nil || ctx.Err() != nil {
		return nil
	}
	bounded, cancel := context.WithTimeout(ctx, 75*time.Millisecond)
	defer cancel()
	proof, err := s.CaptureProductGraph(bounded, revision)
	if err != nil {
		return nil
	}
	return func(ctx context.Context) bool {
		if ctx == nil || ctx.Err() != nil {
			return false
		}
		bounded, cancel := context.WithTimeout(ctx, 75*time.Millisecond)
		defer cancel()
		return s.WithSameProductGraph(bounded, revision, proof, func(context.Context) error { return nil }) == nil
	}
}

// CaptureProductGraph takes the exact current persistent settings revision
// and published subscription generation together. A settings edit whose
// node catalog has not caught up returns unavailable, not stale success.
func (s *Service) CaptureProductGraph(ctx context.Context, expectedRevision int64) (ProductGraphProof, error) {
	return s.withProductGraph(ctx, expectedRevision, ProductGraphProof{}, func(context.Context) error { return nil })
}

// WithSameProductGraph checks and holds the producer generation through a
// short trusted read-only observation. Lock order is Store operation+file
// lock, then the node snapshot mutex (nonblocking acquisition). The callback
// must not re-enter Settings/Nodes, perform a fetch, or use this as permission
// to modify traffic. There is no common kernel/identity latch here.
func (s *Service) WithSameProductGraph(ctx context.Context, expectedRevision int64, proof ProductGraphProof, inspect func(context.Context) error) error {
	if proof.owner != s || proof.epoch == 0 {
		return ErrProductGraphUnavailable
	}
	_, e := s.withProductGraph(ctx, expectedRevision, proof, inspect)
	return e
}

func (s *Service) withProductGraph(ctx context.Context, expectedRevision int64, expected ProductGraphProof, inspect func(context.Context) error) (ProductGraphProof, error) {
	if s == nil || s.ctx.Err() != nil || ctx == nil || ctx.Err() != nil || inspect == nil {
		return ProductGraphProof{}, ErrProductGraphUnavailable
	}
	var result ProductGraphProof
	e := settings.WithPinnedProductRevision(ctx, s.store, expectedRevision, func(bound context.Context, d *settings.Document) error {
		view, e := graphDependencies(d)
		// Fail immediately rather than waiting while the settings writer is
		// serialized. Background refresh and ordinary local controls remain
		// available; a caller may obtain new observed data normally.
		if e != nil || !s.mu.TryLock() {
			return ErrProductGraphUnavailable
		}
		defer s.mu.Unlock()
		g := s.productGraph
		if bound.Err() != nil || s.ctx.Err() != nil || g.exhausted || g.epoch == 0 || g.dependencies != view ||
			g.signature != s.sig || (expected.epoch != 0 && expected.epoch != g.epoch) {
			return ErrProductGraphUnavailable
		}
		if e = inspect(bound); e != nil {
			return e
		}
		if bound.Err() != nil || s.ctx.Err() != nil {
			return ErrProductGraphUnavailable
		}
		result = ProductGraphProof{owner: s, epoch: g.epoch}
		return nil
	})
	if e != nil {
		return ProductGraphProof{}, e
	}
	return result, nil
}
