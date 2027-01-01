package remote

import (
	"context"
	"slices"
	"sync/atomic"

	"wayfinder/internal/remote/changeplan"
	"wayfinder/internal/remote/trustprep"
)

type productActorKey struct{}

func withProductActor(ctx context.Context, a changeplan.Actor) context.Context {
	return context.WithValue(ctx, productActorKey{}, a)
}

// ProductActor is populated by the authenticated session, never a frame.
func ProductActor(ctx context.Context) (changeplan.Actor, bool) {
	a, ok := ctx.Value(productActorKey{}).(changeplan.Actor)
	return a, ok && a.Generation != 0 && hexHash.MatchString(a.DeviceID)
}

type ProductOperationGrant struct {
	DeviceID string          `json:"deviceId"`
	Action   changeplan.Kind `json:"action"`
	Targets  []string        `json:"targets"`
}

// The runtime owner must bind every kind to a real, revisioned operation.
type ProductOperationBackend interface {
	changeplan.LabBackend
	ProductOperationAvailable(changeplan.Kind, string) bool
	CommitEffective(context.Context, changeplan.Plan) bool
	AfterDurableCommit(context.Context, changeplan.Plan) error
}
type ProductOperations struct {
	enrolled *trustprep.Store
	grants   []ProductOperationGrant
	backend  ProductOperationBackend
}

func (o *ProductOperations) permits(device string, kind changeplan.Kind, id string) bool {
	if o == nil || !o.backend.ProductOperationAvailable(kind, id) {
		return false
	}
	return slices.ContainsFunc(o.grants, func(g ProductOperationGrant) bool {
		if g.Action != kind || !slices.Contains(g.Targets, id) {
			return false
		}
		if o.enrolled != nil {
			return kind == changeplan.SelectMember && o.enrolled.EnrolledSelector(device, id)
		}
		return g.DeviceID == device
	})
}

// OpenEnrolledSelectorJournal uses the installation's finite list of
// approved selectors as an upper bound. Each phone's distinct, affirmative
// local confirmation is persisted by ConfirmPhone. No other operation type
// may opt in. Manual product journals retain their fixed device allowlist.
func OpenEnrolledSelectorJournal(ctx context.Context, router string, local *trustprep.Store, backend ProductOperationBackend, grants []ProductOperationGrant, journal string) (*ProductOperationJournal, func() error, error) {
	if len(grants) != 1 || grants[0].Action != changeplan.SelectMember {
		return nil, nil, changeplan.ErrInvalid
	}
	return openProductOperationJournal(ctx, router, local, backend, grants, journal, true)
}

// ProductOperationJournal owns a recovered engine. It cannot serve a phone
// until mounted on the service with the same router and local authority.
type ProductOperationJournal struct {
	router      string
	maintenance *isolatedMaintenance
	mounted     atomic.Bool
}

func (j *ProductOperationJournal) ReadRejectionsLocally(ctx context.Context, fresh func(context.Context) error) ([]changeplan.Rejection, error) {
	if j == nil || !j.maintenance.active() || j.maintenance.engine == nil {
		return nil, changeplan.ErrOff
	}
	return j.maintenance.engine.ReadRejectionsLocally(ctx, fresh)
}

func OpenProductOperationJournal(ctx context.Context, router string, local *trustprep.Store, backend ProductOperationBackend, grants []ProductOperationGrant, journal string) (*ProductOperationJournal, func() error, error) {
	return openProductOperationJournal(ctx, router, local, backend, grants, journal, false)
}

func openProductOperationJournal(ctx context.Context, router string, local *trustprep.Store, backend ProductOperationBackend, grants []ProductOperationGrant, journal string, enrolled bool) (*ProductOperationJournal, func() error, error) {
	if !ident.MatchString(router) || local == nil ||
		ctx == nil || ctx.Err() != nil || backend == nil || len(grants) == 0 || len(grants) > 128 {
		return nil, nil, changeplan.ErrOff
	}
	o := &ProductOperations{backend: backend}
	if enrolled {
		o.enrolled = local
	}
	seen := make(map[struct {
		device string
		kind   changeplan.Kind
		target string
	}]bool)
	for _, g := range grants {
		if !hexHash.MatchString(g.DeviceID) || len(g.Targets) == 0 || len(g.Targets) > 32 {
			return nil, nil, changeplan.ErrInvalid
		}
		for _, id := range g.Targets {
			key := struct {
				device string
				kind   changeplan.Kind
				target string
			}{g.DeviceID, g.Action, id}
			if seen[key] || !ident.MatchString(id) || !backend.ProductOperationAvailable(g.Action, id) {
				return nil, nil, changeplan.ErrInvalid
			}
			seen[key] = true
		}
		g.Targets = slices.Clone(g.Targets)
		o.grants = append(o.grants, g)
	}
	m, stop, err := openLocalOperations(ctx, local, backend, journal, nil, o)
	if err != nil {
		return nil, nil, err
	}
	return &ProductOperationJournal{router: router, maintenance: m}, stop, nil
}

func (s *Server) MountProductOperations(j *ProductOperationJournal) error {
	if j == nil || !j.maintenance.active() || s == nil || !s.product || s.RouterID != j.router ||
		s.read == nil || s.read.store != j.maintenance.local || s.maint != nil || !j.mounted.CompareAndSwap(false, true) {
		return changeplan.ErrOff
	}
	s.maint = j.maintenance
	s.read.operations = s.maint
	return nil
}

func (m *isolatedMaintenance) chainScope(p trustprep.Permit, kind changeplan.Kind, id string) bool {
	if m.product == nil || kind != changeplan.EditChain {
		return true
	}
	reader, ok := m.product.backend.(interface{ ProductChainReadScope(string) []string })
	if !ok {
		return false
	}
	// Related exits are internal probes. The engine records a refusal of
	// the actual chain operation, not each exit or repeated lease check.
	for _, r := range reader.ProductChainReadScope(id) {
		if !m.local.CanReadSnapshot(p, r) {
			return false
		}
	}
	return true
}

func (m *isolatedMaintenance) productCapabilities(p trustprep.Permit) []string {
	caps := m.productActions(p, "")
	if len(caps) > 0 {
		caps = append(caps, "maintenance.authorized")
	}
	return caps
}
func (m *isolatedMaintenance) productActions(p trustprep.Permit, target string) []string {
	if !m.active() || m.product == nil {
		return nil
	}
	var caps []string
	for _, g := range m.product.grants {
		if m.product.enrolled == nil && g.DeviceID != p.DeviceID() {
			continue
		}
		for _, id := range g.Targets {
			if target != "" && id != target {
				continue
			}
			if !m.product.permits(p.DeviceID(), g.Action, id) || !m.local.AllowsLabMaintenance(p, string(g.Action), id) {
				continue
			}
			label := string(g.Action)
			switch g.Action {
			case changeplan.EditChain, changeplan.CheckChain, changeplan.UpdateApprovedChain:
				reader, ok := m.product.backend.(interface{ ProductChainTarget(string) bool })
				if !ok || !reader.ProductChainTarget(id) || !m.chainScope(p, g.Action, id) {
					continue
				}
			case "subscription.replaceSecret":
				if !m.feedEnabled || !m.product.permits(g.DeviceID, changeplan.RefreshApprovedFeed, id) || !m.local.AllowsLabMaintenance(p, string(changeplan.RefreshApprovedFeed), id) {
					continue
				}
				label = "subscription.stageCredential"
			case changeplan.RefreshApprovedFeed:
				// A terminal/chain grant permits inclusion in a specific signed plan.
				// It does not make that object a subscription source.
				if provider, ok := m.product.backend.(interface{ ProductFeedSource(string) bool }); ok && !provider.ProductFeedSource(id) {
					continue
				}
				if !m.feedEnabled {
					continue
				}
				label = feedStageCapability
			case changeplan.ReplaceApprovedExit:
				if !m.stageEnabled {
					continue
				}
				label = stageOnlyCapability
			}
			if !slices.Contains(caps, label) {
				caps = append(caps, label)
			}
			break
		}
	}
	return caps
}
