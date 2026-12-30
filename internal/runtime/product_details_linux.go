package runtime

import (
	"context"
	"math"
	"sync"
	"time"

	"wayfinder/internal/model"
	"wayfinder/internal/ports"
	"wayfinder/internal/remote"
	"wayfinder/internal/remote/changeplan"
	"wayfinder/internal/remote/readpreview"
	"wayfinder/internal/settings"
	"wayfinder/internal/strictproxy"
	"wayfinder/internal/subscription"
)

// Only an explicit protected probe checks the designated exit. A normal
// LastCheck is a liveness sample and cannot supply this timestamp. The
// transaction engine serializes trial verification and durable publication.
type productExitChecks struct {
	mu        sync.Mutex
	digest    string
	at        time.Time
	revision  uint64
	terminals map[string]time.Time
}

func (c *productExitChecks) trial(p changeplan.Plan, ev changeplan.Evidence, at time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.digest = ""
	if p.Intent.ExpectedRevision == 0 || len(p.Changes) == 0 || !ev.IndependentGuard || !ev.DNSVerified || !ev.IdentityVerified || !ev.ExitVerified || ev.VerifiedHops == 0 {
		return
	}
	for _, change := range p.Changes {
		if !change.Protected || change.RequiredHops == 0 || change.RequiredHops > ev.VerifiedHops {
			return
		}
	}
	c.digest, c.at = p.Digest, at
}

// The signed feed plan is sorted by opaque ID. Recover the terminal roles
// only from the owner's matching, immutable scope, never from row positions.
func (b *productFeedBackend) verifiedTerminals(p changeplan.Plan) []string {
	if b == nil || p.Intent.CandidateID == "" || p.Intent.TargetID == "" {
		return nil
	}
	scope := b.scopes[p.Intent.TargetID]
	if len(scope) < 2 || len(scope) > 9 || len(p.Changes) != len(scope)+1 {
		return nil
	}
	var terminals []string
	var chain, previous string
	i := 0
	for _, ch := range p.Changes {
		if ch.ObjectID <= previous || ch.Revision != p.Intent.ExpectedRevision || ch.Previous != "guardedFeed" ||
			ch.Next != p.Intent.CandidateID || !ch.Protected || ch.RequiredHops != 2 {
			return nil
		}
		previous = ch.ObjectID
		if ch.ObjectID == p.Intent.TargetID {
			continue
		}
		if i >= len(scope) || scope[i].ID != ch.ObjectID {
			return nil
		}
		switch scope[i].Kind {
		case "terminal":
			terminals = append(terminals, ch.ObjectID)
		case "chain":
			if chain != "" {
				return nil
			}
			chain = ch.ObjectID
		default:
			return nil
		}
		i++
	}
	if i != len(scope) || chain == "" {
		return nil
	}
	return terminals
}

func (c *productExitChecks) committed(p changeplan.Plan, feeds *productFeedBackend) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.digest == "" || c.digest != p.Digest {
		return
	}
	c.digest = ""
	rev := p.Intent.ExpectedRevision
	var ids []string
	switch p.Intent.Kind {
	case changeplan.CheckProtected:
		if len(p.Changes) != 1 || p.Changes[0].Previous != "active" || p.Changes[0].ObjectID != p.Intent.TargetID {
			return
		}
		ids = []string{p.Intent.TargetID}
	case changeplan.RefreshApprovedFeed:
		ids = feeds.verifiedTerminals(p)
		rev++
	case changeplan.ReplaceApprovedExit, changeplan.UpdateApprovedChain, changeplan.EditChain, changeplan.CheckChain, changeplan.ResumeProtected:
		for _, ch := range p.Changes {
			if p.Intent.Kind == changeplan.ResumeProtected || ch.ObjectID != p.Intent.TargetID {
				ids = append(ids, ch.ObjectID)
			}
		}
		if p.Intent.Kind != changeplan.CheckChain {
			rev++
		}
	default:
		return
	}
	if len(ids) == 0 || rev == 0 {
		return
	}
	if c.terminals == nil || c.revision != rev {
		c.revision, c.terminals = rev, make(map[string]time.Time)
	}
	for _, id := range ids {
		c.terminals[id] = c.at
	}
}

func (c *productExitChecks) verified(id string, snapshot readpreview.Snapshot) *time.Time {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	at := c.terminals[id]
	if snapshot.Revision != c.revision || at.IsZero() || at.After(snapshot.SnapshotAt) {
		return nil
	}
	return &at
}

// Enrich only rows already selected by the authenticated projection. Runtime
// samples are optional. A missing sample is not reported as zero traffic.
func productDetails(h *ports.Hub, refs []readpreview.ApprovedObject, checks *productExitChecks) remote.ProductSnapshotReader {
	return productSnapshotDetails(h, refs, checks, strictproxy.ProductReadFailedHop)
}

type productHopReader func(context.Context, model.StrictDevice, uint64, time.Time, []string) (int, time.Time)

// productQuota publishes what the provider reported. Usage the latest response
// did not report stays absent; the phone never receives it as zero.
func productQuota(s subscription.ProductSubscription, extra *remote.ProductRowDetails) {
	usage := s.Status.Traffic
	if usage == nil {
		return
	}
	if s.UsageKnown && usage.UploadBytes >= 0 && usage.DownloadBytes >= 0 && usage.UploadBytes <= math.MaxInt64-usage.DownloadBytes {
		used := usage.UploadBytes + usage.DownloadBytes
		extra.Used = &used
	}
	if usage.TotalBytes > 0 {
		extra.Total = &usage.TotalBytes
	}
	if usage.ExpireAt != nil && !usage.ExpireAt.IsZero() {
		at := usage.ExpireAt.UTC()
		extra.Expires = &at
	}
}

func productPolicy(doc *settings.Document) *remote.ProductPolicySummary {
	if doc.Routing.EntryMode != model.EntryWhitelist && doc.Routing.EntryMode != model.EntryBlacklist ||
		len(doc.Routing.Entries) > 50000 || len(doc.DNS.Rewrites) > 50000 {
		return nil
	}
	summary := &remote.ProductPolicySummary{
		EntryMode: string(doc.Routing.EntryMode), DNSHijack: doc.DNS.Hijack, FakeIP: doc.DNS.FakeIP.Enabled,
	}
	for _, rule := range doc.Routing.Entries {
		if rule.Enabled {
			summary.EnabledRules++
		}
	}
	for _, rewrite := range doc.DNS.Rewrites {
		if rewrite.Enabled {
			summary.EnabledRewrites++
		}
	}
	return summary
}

func withHomeAlias(alias string, read remote.ProductSnapshotReader) remote.ProductSnapshotReader {
	if alias == "" {
		return read
	}
	return func(ctx context.Context, action readpreview.Action, snap readpreview.Snapshot, allowed func(string) bool) (map[string]remote.ProductRowDetails, error) {
		rows, e := read(ctx, action, snap, allowed)
		if e != nil || action != readpreview.Overview {
			return rows, e
		}
		for _, r := range snap.Rows {
			if !allowed(r.ID) {
				return nil, readpreview.ErrDenied
			}
			row, ok := rows[r.ID]
			if !ok {
				continue
			}
			row.HomeAlias = alias
			rows[r.ID] = row
		}
		return rows, nil
	}
}

// An unreachable or unread neighbor entry cannot prove the device is offline.
// Require a positive, fresh sample from the exact snapshot and device.
func productOnline(terminal model.StrictDevice, status model.StrictDeviceStatus, row readpreview.Row, at time.Time) *bool {
	if terminal != status.Device || !status.Online || status.LastCheck == nil || row.LastChecked == nil ||
		!status.LastCheck.Equal(*row.LastChecked) || status.LastCheck.After(at) || at.Sub(*status.LastCheck) > 2*time.Minute {
		return nil
	}
	online := true
	return &online
}

func productSnapshotDetails(h *ports.Hub, refs []readpreview.ApprovedObject, checks *productExitChecks, readHop productHopReader) remote.ProductSnapshotReader {
	return func(ctx context.Context, action readpreview.Action, snapshot readpreview.Snapshot, allowed func(string) bool) (map[string]remote.ProductRowDetails, error) {
		ctx = ports.WithHub(ctx, h)
		store, e := ports.Use[settings.Store](ctx)
		if e != nil {
			return nil, readpreview.ErrUnavailable
		}
		doc, e := store.Load(ctx)
		if e != nil || doc == nil || doc.Revision < 1 || uint64(doc.Revision) != snapshot.Revision {
			return nil, readpreview.ErrUnavailable
		}
		var observed map[string]model.StrictDeviceStatus
		if action == readpreview.ListTerminals {
			if live, err := strictproxy.ProductReadStatus(ctx); err == nil && live.Supported && len(live.Devices) <= 512 {
				observed = make(map[string]model.StrictDeviceStatus, len(live.Devices))
				for _, d := range live.Devices {
					observed[d.Device.ID] = d
				}
			}
		}
		subscriptions := make(map[string]subscription.ProductSubscription)
		if action == readpreview.Subscriptions {
			if list, e := subscription.ProductReadStatus(ctx); e == nil && len(list) <= 512 {
				for _, s := range list {
					if s.Enabled {
						subscriptions[s.ID] = s
					}
				}
			}
		}
		routes := make(map[string]readpreview.ApprovedObject)
		ids := make(map[string]string)
		for _, ref := range refs {
			if ref.Action == action {
				ids[ref.RemoteID] = ref.LocalID
			}
			if ref.Action == readpreview.ListRoutes {
				routes[ref.LocalID] = ref
			}
		}
		show := func(exit model.MemberRef) string {
			r, ok := routes[exit.ID]
			if !ok || !allowed(r.RemoteID) {
				return ""
			}
			return r.Label
		}
		// Publish the ordinal only when every actual hop has its own approved
		// label. A nested chain's displayed alias does not identify an inner node.
		path := func(exit model.MemberRef) ([]string, []string) {
			switch exit.Kind {
			case model.RefNode:
				if label := show(exit); label != "" {
					return []string{label}, []string{exit.ID}
				}
			case model.RefChain:
				for _, chain := range doc.Chains {
					if chain.ID != exit.ID || !chain.Enabled || len(chain.Hops) > 8 {
						continue
					}
					var labels, nodes []string
					for _, hop := range chain.Hops {
						label := show(hop)
						if label == "" {
							return nil, nil
						}
						labels = append(labels, label)
						if hop.Kind == model.RefNode {
							nodes = append(nodes, hop.ID)
						}
					}
					if len(nodes) != len(labels) || len(nodes) < 2 {
						return labels, nil
					}
					return labels, nodes
				}
			}
			return nil, nil
		}
		failure := func(d model.StrictDevice, nodes []string) (int, time.Time) {
			if len(nodes) == 0 || readHop == nil || d.Paused || d.Failover != (model.StrictPairPlan{}) {
				return 0, time.Time{}
			}
			pos, at := readHop(ctx, d, snapshot.Revision, snapshot.SnapshotAt, nodes)
			if pos < 1 || pos > len(nodes) || at.IsZero() || at.After(snapshot.SnapshotAt) {
				return 0, time.Time{}
			}
			return pos, at
		}
		out := make(map[string]remote.ProductRowDetails)
		for _, row := range snapshot.Rows {
			id, ok := ids[row.ID]
			if !ok || !allowed(row.ID) {
				return nil, readpreview.ErrDenied
			}
			var extra remote.ProductRowDetails
			switch action {
			case readpreview.PolicySummary:
				if id != "policy" {
					return nil, readpreview.ErrDenied
				}
				extra.Policy = productPolicy(doc)
			case readpreview.Overview, readpreview.Health:
				if row.State == "available" {
					if s, e := use(ctx); e == nil {
						now := s.clk.Now()
						if v, _, ok := s.traffic.freshSample(now, sampleFresh); ok && v.UpBps >= 0 && v.DownBps >= 0 && !v.At.IsZero() && !v.At.After(now) && !v.At.After(snapshot.SnapshotAt) && now.Sub(v.At) <= sampleFresh {
							at := v.At.UTC()
							extra.Up, extra.Down, extra.SampledAt = &v.UpBps, &v.DownBps, &at
						}
						if v, _, ok := s.memory.freshSample(now, sampleFresh); ok && !v.At.IsZero() && !v.At.After(now) && !v.At.After(snapshot.SnapshotAt) && now.Sub(v.At) <= sampleFresh {
							if v.Source == model.MemRSS && v.RSSBytes > 0 {
								extra.Memory = &v.RSSBytes
							}
							if v.Source == model.MemInuse && v.InuseBytes > 0 {
								extra.Memory = &v.InuseBytes
							}
							if extra.Memory != nil {
								at := v.At.UTC()
								extra.MemorySampledAt = &at
							}
						}
					}
				}
			case readpreview.ListTerminals:
				for _, terminal := range doc.StrictDevices {
					if terminal.ID != id {
						continue
					}
					extra.Online = productOnline(terminal, observed[id], row, snapshot.SnapshotAt)
					if pair := terminal.Failover; pair != (model.StrictPairPlan{}) {
						extra.Kind = "pair"
						a, b := show(model.MemberRef{Kind: model.RefNode, ID: pair.Primary.Node}), show(model.MemberRef{Kind: model.RefNode, ID: pair.Standby.Node})
						if a != "" && b != "" && a != b {
							extra.Hops = []string{a, b}
						}
						continue
					}
					extra.Kind = string(terminal.Exit.Kind)
					var nodes []string
					extra.Hops, nodes = path(terminal.Exit)
					if terminal.Paused || len(extra.Hops) == 0 {
						continue
					}
					if row.State == "ready" {
						extra.VerifiedAt = checks.verified(row.ID, snapshot)
					} else if row.State == "blocked" && row.GuardOK != nil && *row.GuardOK && row.LastChecked != nil {
						if pos, at := failure(terminal, nodes); pos != 0 && row.LastChecked.Equal(at) {
							extra.FailedHop = &pos
						}
					}
				}
			case readpreview.ListRoutes:
				var nodes []string
				for _, chain := range doc.Chains {
					if chain.ID == id && chain.Enabled {
						extra.Kind = "chain"
						extra.Hops, nodes = path(model.MemberRef{Kind: model.RefChain, ID: id})
					}
				}
				for _, group := range doc.Groups {
					if group.ID == id && !group.Hidden {
						extra.Kind = "group"
					}
				}
				count, failures, position := 0, 0, 0
				for _, ref := range refs {
					if ref.Action != readpreview.ListTerminals || !allowed(ref.RemoteID) {
						continue
					}
					for _, d := range doc.StrictDevices {
						if d.ID != ref.LocalID || (d.Exit.ID != id && d.Failover.Primary.Node != id && d.Failover.Standby.Node != id) {
							continue
						}
						count++
						extra.TerminalRefs = append(extra.TerminalRefs, ref.RemoteID)
						if extra.Kind != "chain" || d.Exit.Kind != model.RefChain || d.Paused || d.Failover != (model.StrictPairPlan{}) {
							continue
						}
						if pos, _ := failure(d, nodes); pos != 0 {
							failures++
							if failures == 1 {
								position = pos
							} else if pos != position {
								position = 0
							}
						} else if len(nodes) == 2 {
							at := checks.verified(ref.RemoteID, snapshot)
							if at != nil && (extra.VerifiedAt == nil || at.After(*extra.VerifiedAt)) {
								extra.VerifiedAt = at
							}
						}
					}
				}
				// A device-specific result is not a chain-wide claim unless every
				// visible direct reference has the same current, independent failure.
				if failures > 0 {
					extra.VerifiedAt = nil
					if failures == count && position > 0 {
						extra.FailedHop = &position
					}
				}
				extra.References = &count
			case readpreview.Subscriptions:
				s, ok := subscriptions[id]
				if !ok {
					break
				}
				if t := s.Status.UpdatedAt; t != nil && !t.IsZero() && !t.After(snapshot.SnapshotAt) {
					at := t.UTC()
					extra.Success = &at
				}
				productQuota(s, &extra)
			}
			out[row.ID] = extra
		}
		latest, e := store.Load(ctx)
		if e != nil || latest == nil || latest.Revision != doc.Revision || ctx.Err() != nil {
			return nil, readpreview.ErrUnavailable
		}
		return out, nil
	}
}
