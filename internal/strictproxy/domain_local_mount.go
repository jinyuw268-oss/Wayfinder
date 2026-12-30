package strictproxy

import (
	"context"
	"encoding/json"
	"sync/atomic"

	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/option"
	singJSON "github.com/sagernet/sing/common/json"
	"wayfinder/internal/model"
	"wayfinder/internal/ports"
	"wayfinder/internal/settings"
	dp "wayfinder/internal/strictpolicy/domainpolicy"
)

// DomainLocalReviewAuthority is a trusted, process-local dependency, not a
// service provided to requests. No HTTP, settings, CLI or preview registers it.
// The authority authenticates the local principal and supplies a presentation
// callback that returns the checkpoint actually shown and explicitly approved.
type DomainLocalReviewAuthority interface {
	BindLocalDomainReview(context.Context, func(context.Context, DomainLocalReview) (DomainLocalRevoke, error)) error
}

// DomainLocalRevoke is returned only to the local authority after approval. It
// revokes that exact process-local principal and instance, never a successor.
type DomainLocalRevoke func(context.Context) bool

type DomainLocalReview struct {
	Device, Principal string
	Scope             dp.LocalScope
	Config            dp.Config
	Operation         dp.LocalReviewOperation
	Present           func(context.Context, dp.LocalCheckpoint) (dp.LocalCheckpoint, error)
	// The concrete local controller receives the exact base/draft and binds
	// the independently authenticated live session to the shared commit path.
	presentBound     func(context.Context, DomainLocalReviewPreview) (dp.LocalCheckpoint, error)
	authorityCurrent func(context.Context) error
	recovery         bool
}

type domainLocalMount struct {
	m         *manager
	owner     *domainOwner
	reviewing atomic.Bool
}

// Same composition point for module startup and the in-memory offline checks.
// Pair and ordinary legacy backends retain their original construction.
func newSingleOutletManager(ctx context.Context, env *ports.Env, s settings.Store, nodes ports.NodeSource, b backend, guard string) (*manager, error) {
	m := newManager(s, nodes, b, guard)
	if err := mountPlatformDomain(ctx, env, m); err != nil {
		return nil, err
	}
	return m, nil
}

// Only the held, independently instrumented instance can supply its observed
// binding. No desired key, generation, version or configuration is passed in.
type installedDomainInstance interface {
	ReadLocalDomainInstallation(context.Context) (dp.ActivationKey, uint64, string, bool, bool, error)
}

func readLocalDomainInstall(ctx context.Context, in instance) (domainInstallWitness, error) {
	if !domainContext(ctx) || !heldDomainInstance(in) || !in.Alive() {
		return domainInstallWitness{}, errDomainOwner
	}
	r, ok := in.(installedDomainInstance)
	if !ok {
		return domainInstallWitness{}, errDomainOwner
	}
	k, g, v, i, h, err := r.ReadLocalDomainInstallation(ctx)
	if err != nil || !validDomainKey(k) || g == 0 || v == "" || !i || !h {
		return domainInstallWitness{}, errDomainOwner
	}
	return domainInstallWitness{key: k, generation: g, version: v, installed: i, healthy: h}, nil
}

// Parse exactly the additional scoped DNS tuple with the pinned kernel types.
// Not an installation/health assertion. Ordinary full config stays on the
// original builder and backend, with no additional resolver or outbound.
func validateLocalDomainRules(ctx context.Context, raw []byte) error {
	var root struct {
		DNS struct {
			Final string
			Rules []json.RawMessage
		}
	}
	if !domainContext(ctx) || json.Unmarshal(raw, &root) != nil || root.DNS.Final != "wfs-dns" || len(root.DNS.Rules) == 0 || len(root.DNS.Rules) > dp.MaxRules {
		return errDomainConfigUnsupported
	}
	for _, b := range root.DNS.Rules {
		o, err := singJSON.UnmarshalExtendedContext[option.DNSRule](ctx, b)
		if err != nil || o.Type != C.RuleTypeDefault || !o.IsValid() {
			return errDomainConfigUnsupported
		}
		var rule localDNSRule
		if json.Unmarshal(b, &rule) != nil || len(rule.Inbound) != 1 || rule.Inbound[0] != "device-in" || len(rule.Domain)+len(rule.DomainRegex) != 1 {
			return errDomainConfigUnsupported
		}
		if !(rule.Action == "reject" && rule.Server == "" || rule.Action == "route" && rule.Server == "wfs-dns" && len(rule.Domain) == 1) {
			return errDomainConfigUnsupported
		}
	}
	return ctx.Err()
}
func (c *domainLocalMount) device(ctx context.Context, id string) (model.StrictDevice, uint64, error) {
	if !domainContext(ctx) || c.m.store == nil || !idPattern.MatchString(id) {
		return model.StrictDevice{}, 0, errDomainOwner
	}
	doc, err := c.m.store.Load(ctx)
	if err != nil || doc == nil || doc.Revision <= 0 {
		return model.StrictDevice{}, 0, errDomainOwner
	}
	var sel model.StrictDevice
	for _, d := range doc.StrictDevices {
		if d.ID == id {
			if sel.ID != "" || d.Failover != (model.StrictPairPlan{}) {
				return model.StrictDevice{}, 0, errDomainOwner
			}
			sel = d
		}
	}
	if sel.ID == "" {
		return sel, 0, errDomainOwner
	}
	return sel, uint64(doc.Revision), nil
}
