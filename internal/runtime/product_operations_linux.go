//go:build linux

package runtime

import (
	"context"
	"path/filepath"
	"slices"
	"time"

	"wayfinder/internal/ports"
	"wayfinder/internal/remote"
	"wayfinder/internal/remote/changeplan"
	"wayfinder/internal/remote/readpreview"
	"wayfinder/internal/strictproxy"
)

type productOperationsConfig struct {
	ChainEdits []productChainEdit                   `json:"chainEdits,omitempty"`
	Grants     []remote.ProductOperationGrant       `json:"grants"`
	Groups     []productMemberGroup                 `json:"groups,omitempty"`
	Chains     []string                             `json:"chains,omitempty"`
	Feeds      []productFeedSource                  `json:"feeds,omitempty"`
	Passwords  []strictproxy.ProductPasswordBinding `json:"passwords,omitempty"`
}
type operationAdapter interface {
	changeplan.LabBackend
	AfterDurableCommit(context.Context, changeplan.Plan) error
	CommitEffective(context.Context, changeplan.Plan) bool
}

type productOperations struct {
	edits             map[string][]productChainLabels
	controls          *strictproxy.ProductControls
	checks            productExitChecks
	devices, chains   map[string]string
	selectors         *productMemberBackend
	feeds             *productFeedBackend
	vault             *changeplan.SealedCredentials
	credentialTargets map[string]bool
}

func (o *productOperations) ProductOperationAvailable(k changeplan.Kind, id string) bool {
	switch k {
	case changeplan.PauseProtected, changeplan.ResumeProtected, changeplan.CheckProtected:
		return o.controls != nil && o.devices[id] != ""
	case changeplan.EditChain:
		return o.controls != nil && len(o.edits) > 0 && (len(o.edits[id]) > 0 || o.devices[id] != "")
	case changeplan.CheckChain:
		return id != "test" && o.controls != nil && len(o.chains) > 0 && (o.chains[id] != "" || o.devices[id] != "")
	case changeplan.UpdateApprovedChain:
		return o.controls != nil && len(o.chains) > 1 && (o.chains[id] != "" || o.devices[id] != "")
	case changeplan.SelectMember:
		return o.selectors != nil && o.selectors.groups[id].Target != ""
	case changeplan.RefreshApprovedFeed:
		return o.ProductFeedSource(id) || o.feeds != nil && o.feeds.includes(id)
	case "subscription.replaceSecret":
		return o.feeds != nil && o.feeds.sources[id].Parameter != ""
	case changeplan.ReplaceApprovedExit:
		return o.vault != nil && o.credentialTargets[id]
	}
	return false
}
func (o *productOperations) adapter(k changeplan.Kind, id string) operationAdapter {
	if !o.ProductOperationAvailable(k, id) {
		return nil
	}
	switch k {
	case changeplan.SelectMember:
		return o.selectors
	case changeplan.RefreshApprovedFeed:
		return o.feeds
	default:
		return o.controls
	}
}

func (o *productOperations) VerifiedNonProtected(ctx context.Context, p changeplan.Plan) bool {
	switch p.Intent.Kind {
	case changeplan.SelectMember:
		return o.selectors != nil && o.selectors.verify(ctx, p, false) == nil
	case changeplan.RefreshApprovedFeed:
		return o.feeds != nil && o.feeds.StillCurrent(ctx, p) == nil
	}
	return false
}

func (o *productOperations) FeedStagingAvailable() bool       { return o.feeds != nil }
func (o *productOperations) CredentialStagingAvailable() bool { return o.vault != nil }
func (o *productOperations) ProductCredentialInventory() changeplan.ProductCredentialInventory {
	if o.controls == nil || o.vault == nil {
		return nil
	}
	return o.controls.ProductCredentialInventory()
}

func (o *productOperations) StageCredential(ctx context.Context, id string, raw []byte, allow func(context.Context, string) bool) (changeplan.CredentialCandidate, error) {
	defer clear(raw)
	if o.vault == nil || o.controls == nil {
		return changeplan.CredentialCandidate{}, changeplan.ErrOff
	}
	return o.controls.StageCredential(ctx, id, raw, allow)
}
func (o *productOperations) StageApprovedFeed(ctx context.Context, id string, allow func(context.Context, string) bool) (changeplan.FeedRefreshCandidate, error) {
	if o.feeds == nil {
		return changeplan.FeedRefreshCandidate{}, changeplan.ErrOff
	}
	return o.prepareFeed(ctx, id, allow)
}

func (o *productOperations) Resolve(ctx context.Context, in changeplan.Intent) ([]changeplan.Change, error) {
	b := o.adapter(in.Kind, in.TargetID)
	if in.Kind == changeplan.RefreshApprovedFeed && o.controls != nil && o.feeds != nil && o.feeds.isGuarded(in) {
		b = o.controls
	}
	if b == nil {
		return nil, changeplan.ErrDenied
	}
	return b.Resolve(ctx, in)
}
func (o *productOperations) StillCurrent(ctx context.Context, p changeplan.Plan) error {
	b := o.planAdapter(p)
	if b == nil {
		return changeplan.ErrDenied
	}
	return b.StillCurrent(ctx, p)
}
func (o *productOperations) BlockProtected(ctx context.Context, p changeplan.Plan) error {
	b := o.planAdapter(p)
	if b == nil {
		return changeplan.ErrDenied
	}
	return b.BlockProtected(ctx, p)
}
func (o *productOperations) CloseOldFlows(ctx context.Context, p changeplan.Plan) error {
	b := o.planAdapter(p)
	if b == nil {
		return changeplan.ErrDenied
	}
	return b.CloseOldFlows(ctx, p)
}
func (o *productOperations) VerifyCandidate(ctx context.Context, p changeplan.Plan) (changeplan.Evidence, error) {
	b := o.planAdapter(p)
	if b == nil {
		return changeplan.Evidence{}, changeplan.ErrDenied
	}
	return b.VerifyCandidate(ctx, p)
}
func (o *productOperations) ApplyOwned(ctx context.Context, p changeplan.Plan) error {
	b := o.planAdapter(p)
	if b == nil {
		return changeplan.ErrDenied
	}
	return b.ApplyOwned(ctx, p)
}
func (o *productOperations) VerifyTrial(ctx context.Context, p changeplan.Plan) (changeplan.Evidence, error) {
	b := o.planAdapter(p)
	if b == nil {
		return changeplan.Evidence{}, changeplan.ErrDenied
	}
	ev, err := b.VerifyTrial(ctx, p)
	if err == nil && b == o.controls {
		o.checks.trial(p, ev, time.Now().UTC())
	}
	return ev, err
}
func (o *productOperations) FinalizeOwned(ctx context.Context, p changeplan.Plan) error {
	b := o.planAdapter(p)
	if b == nil {
		return changeplan.ErrDenied
	}
	return b.FinalizeOwned(ctx, p)
}
func (o *productOperations) RestoreOwned(ctx context.Context, p changeplan.Plan) error {
	b := o.planAdapter(p)
	if b == nil {
		return changeplan.ErrDenied
	}
	return b.RestoreOwned(ctx, p)
}
func (o *productOperations) AfterDurableCommit(ctx context.Context, p changeplan.Plan) error {
	b := o.planAdapter(p)
	if b == nil {
		return changeplan.ErrDenied
	}
	wasEffective := p.Intent.Kind == changeplan.RefreshApprovedFeed && b.CommitEffective(ctx, p)
	err := b.AfterDurableCommit(ctx, p)
	if err == nil && !wasEffective && p.Intent.Kind == changeplan.RefreshApprovedFeed && o.feeds != nil {
		if b == o.controls {
			o.feeds.drop(p.Intent.CandidateID)
		}
		if len(p.Changes) > 0 && p.Changes[0].Previous != "credential" {
			o.feeds.record(p.Intent.TargetID, "published")
		}
	}
	if err == nil && b == o.controls && ctx.Err() == nil {
		o.checks.committed(p, o.feeds)
	}
	return err
}
func (o *productOperations) CommitEffective(ctx context.Context, p changeplan.Plan) bool {
	b := o.planAdapter(p)
	if b == nil {
		return false
	}
	return b.CommitEffective(ctx, p)
}

func (o *productOperations) Close() error {
	if o.controls != nil {
		o.controls.Close()
	}
	if o.feeds != nil {
		o.feeds.Close()
	}
	if o.vault != nil {
		return o.vault.Close()
	}
	return nil
}

func (c *productSessionConfig) prepareOperations(ctx context.Context, h *ports.Hub, graph *strictWriteGraph) (*productOperations, error) {
	cfg := c.Maintenance
	if cfg == nil || len(cfg.Grants) == 0 || len(cfg.Grants) > 128 {
		return nil, changeplan.ErrInvalid
	}
	ops := &productOperations{devices: map[string]string{}, chains: map[string]string{}}
	success := false
	defer func() {
		if !success {
			_ = ops.Close()
		}
	}()
	routes, feeds := map[string]string{}, map[string]string{}
	for _, ref := range c.Reads {
		switch ref.Action {
		case readpreview.ListRoutes:
			routes[ref.RemoteID] = ref.LocalID
		case readpreview.Subscriptions:
			feeds[ref.RemoteID] = ref.LocalID
		}
	}
	if graph != nil {
		approved := map[string]bool{}
		for _, t := range graph.targets {
			ops.devices[t.RemoteID] = t.LocalID
		}
		for _, a := range graph.approvals {
			for _, v := range a.Choices {
				if v.RequiredHops == 2 {
					approved[v.Exit.ID] = true
				}
			}
		}
		for _, id := range cfg.Chains {
			if ops.chains[id] != "" || !approved[routes[id]] {
				return nil, changeplan.ErrInvalid
			}
			ops.chains[id] = routes[id]
		}
		raw, err := strictproxy.NewProductMaintenanceBackend(ports.WithHub(ctx, h), strictproxy.ProductMaintenanceOptions{Explicit: true, Approvals: graph.approvals})
		if err != nil {
			return nil, err
		}
		ops.controls, err = raw.Controls(ops.devices, ops.chains)
		if err != nil {
			raw.Close()
			return nil, err
		}
	} else if len(cfg.Chains) != 0 {
		return nil, changeplan.ErrInvalid
	}
	if err := ops.configureEdits(c); err != nil {
		return nil, err
	}
	if len(cfg.Groups) != 0 {
		selectors, e := newMemberBackend(h, cfg.Groups, routes)
		if e != nil {
			return nil, e
		}
		ops.selectors = selectors
	}
	if len(cfg.Feeds) != 0 {
		backend, e := newFeedBackend(ctx, h, cfg.Feeds, feeds)
		if e != nil {
			return nil, e
		}
		ops.feeds = backend
		backend.openHistory(c.State)
		if e := ops.bindFeeds(c); e != nil {
			return nil, e
		}
	}
	if len(cfg.Passwords) > 0 {
		if ops.controls == nil {
			return nil, changeplan.ErrDenied
		}
		key, e := readRemoteOwnerFile(filepath.Join(c.State, "vault.key"))
		defer clear(key)
		if e != nil || len(key) != 32 {
			return nil, changeplan.ErrStore
		}
		ops.vault, e = changeplan.OpenSealedCredentialFixture(filepath.Join(c.State, "vault"), true, key)
		if e != nil {
			return nil, e
		}
		if e = ops.controls.ConfigurePasswords(ops.vault, cfg.Passwords, remote.ProductActor); e != nil {
			return nil, e
		}
		ops.credentialTargets = map[string]bool{}
		for _, v := range cfg.Passwords {
			ops.credentialTargets[v.Target] = true
			for _, id := range v.Terminals {
				ops.credentialTargets[id] = true
			}
			for _, feed := range cfg.Feeds {
				if feeds[feed.Target] == v.Subscription {
					return nil, changeplan.ErrDenied
				}
			}
		}
	}
	for _, g := range cfg.Grants {
		for _, id := range g.Targets {
			if !ops.ProductOperationAvailable(g.Action, id) {
				return nil, changeplan.ErrInvalid
			}
			if ops.devices[id] != "" && !slices.ContainsFunc(c.Strict.Grants, func(rule remote.ProductStrictPreviewGrant) bool {
				return g.DeviceID == rule.DeviceID && slices.Contains(rule.Targets, id)
			}) {
				return nil, changeplan.ErrDenied
			}
		}
	}
	success = true
	return ops, nil
}

func (o *productOperations) enrich(read remote.ProductSnapshotReader) remote.ProductSnapshotReader {
	return func(ctx context.Context, action readpreview.Action, v readpreview.Snapshot, allowed func(string) bool) (map[string]remote.ProductRowDetails, error) {
		data, e := read(ctx, action, v, allowed)
		if e == nil && action == readpreview.Subscriptions && o.feeds != nil {
			for _, row := range v.Rows {
				if !allowed(row.ID) {
					return nil, readpreview.ErrDenied
				}
				extra := data[row.ID]
				extra.RefreshHistory = o.feeds.events(row.ID, v.SnapshotAt)
				data[row.ID] = extra
			}
			return data, nil
		}
		if e != nil || action != readpreview.ListRoutes {
			return data, e
		}
		for _, row := range v.Rows {
			if !allowed(row.ID) {
				return nil, readpreview.ErrDenied
			}
			extra := data[row.ID]
			if o.selectors != nil && o.selectors.groups[row.ID].Target != "" {
				if members, e := o.selectors.members(ctx, row.ID, v.Revision); e == nil {
					extra.Members = members
				}
			}
			if o.chains[row.ID] != "" {
				for _, choice := range o.edits[row.ID] {
					if allowed(choice.first) && allowed(choice.last) && len(extra.Hops) == 2 && (extra.Hops[0] != choice.choice.First || extra.Hops[1] != choice.choice.Last) {
						extra.ChainChoices = append(extra.ChainChoices, choice.choice)
					}
				}
				for _, r := range v.Rows {
					if r.ID != row.ID && o.chains[r.ID] != "" && allowed(r.ID) {
						extra.Members = append(extra.Members, remote.ProductMember{ID: r.ID, Label: r.Alias})
					}
				}
			}
			data[row.ID] = extra
		}
		return data, nil
	}
}
