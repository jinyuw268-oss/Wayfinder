package readpreview

import (
	"context"
	"slices"
	"strings"
	"time"

	"wayfinder/internal/model"
	"wayfinder/internal/settings"
)

// ApprovedObject pairs a local settings object with the explicit opaque ID
// and friendly label chosen for the isolated remote view. Names, raw IDs,
// routes, hosts, keys and error messages in the source are not exported.
type ApprovedObject struct {
	Action   Action
	LocalID  string
	RemoteID string
	Label    string
}

type Sample[T any] struct {
	Value T
	At    time.Time
}

// SettingsTelemetry is a boundary for real typed model readers, not REST
// requests or an ability to run commands. Missing or stale evidence is unknown.
type SettingsTelemetry struct {
	Kernel        func(context.Context) Sample[model.KernelStatus]
	Routes        func(context.Context) Sample[model.ProxiesView]
	Terminals     func(context.Context) Sample[model.StrictDeviceList]
	Subscriptions func(context.Context) Sample[[]model.SubscriptionView]
}

type SettingsSource struct {
	unconfigured map[string]bool
	docs         settings.Store
	catalog      string
	refs         []ApprovedObject
	status       SettingsTelemetry
	now          func() time.Time
}

// NewSettingsSource requires an explicit settings store and approved object list.
func NewSettingsSource(optIn bool, docs settings.Store, catalog string, refs []ApprovedObject, telemetry SettingsTelemetry) (*SettingsSource, error) {
	if !optIn || docs == nil || !opaque.MatchString(catalog) || len(refs) == 0 || len(refs) > 64 {
		return nil, ErrUnsupported
	}
	ids, local := map[string]bool{}, map[string]bool{}
	var policyID string
	for _, ref := range refs {
		if ref.Action == PolicySummary {
			if ref.LocalID != "policy" {
				return nil, ErrUnsupported
			}
			policyID = ref.RemoteID
		}
		prefix := string(ref.Action) + "\x00"
		if !readAction(ref.Action) || !opaque.MatchString(ref.LocalID) || !opaque.MatchString(ref.RemoteID) ||
			ref.RemoteID == catalog || !validAlias(ref.Label) || strings.ContainsAny(ref.Label, "@:/\\?#") ||
			ids[prefix+ref.RemoteID] || local[prefix+ref.LocalID] ||
			((ref.Action == Overview || ref.Action == Health) && ref.LocalID != "kernel") {
			return nil, ErrUnsupported
		}
		ids[prefix+ref.RemoteID], local[prefix+ref.LocalID] = true, true
	}
	if policyID != "" && slices.ContainsFunc(refs, func(r ApprovedObject) bool {
		return r.Action != PolicySummary && r.RemoteID == policyID
	}) {
		return nil, ErrUnsupported
	}
	items := slices.Clone(refs)
	slices.SortFunc(items, func(a, b ApprovedObject) int { return strings.Compare(a.RemoteID, b.RemoteID) })
	return &SettingsSource{docs: docs, catalog: catalog, refs: items, status: telemetry, now: time.Now}, nil
}

// IncludeApprovedFeed is called before serving. It only permits a placeholder
// for an existing locally named subscription grant, never an unlisted object.
func (s *SettingsSource) IncludeApprovedFeed(id string) error {
	if !slices.ContainsFunc(s.refs, func(r ApprovedObject) bool { return r.Action == Subscriptions && r.RemoteID == id }) {
		return ErrDenied
	}
	if s.unconfigured == nil {
		s.unconfigured = make(map[string]bool)
	}
	s.unconfigured[id] = true
	return nil
}

// PolicyID is a separate product-only grant. Neither the preview nor
// event streams carry the product's detailed settings projection.
func (s *SettingsSource) PolicyID() string {
	for _, ref := range s.refs {
		if ref.Action == PolicySummary {
			return ref.RemoteID
		}
	}
	return ""
}

// ApprovedTerminal checks the catalog type without loading device data.
// It must be combined with the caller's live object permission.
func (s *SettingsSource) ApprovedTerminal(id string) bool {
	return slices.ContainsFunc(s.refs, func(ref ApprovedObject) bool {
		return ref.Action == ListTerminals && ref.RemoteID == id
	})
}

func (s *SettingsSource) Capabilities() []string {
	if s == nil {
		return nil
	}
	caps := make([]string, 0, 5)
	for _, ref := range s.refs {
		if ref.Action == PolicySummary {
			continue
		}
		v := string(ref.Action)
		if !slices.Contains(caps, v) {
			caps = append(caps, v)
		}
	}
	slices.Sort(caps)
	return caps
}

func freshAt(stamp, now time.Time) bool {
	return !stamp.IsZero() && !stamp.After(now) && !stamp.Before(now.Add(-2*time.Minute))
}

func (s *SettingsSource) Fetch(ctx context.Context, action Action, target string) (SourceSnapshot, error) {
	return s.fetch(ctx, action, target, nil)
}

// CatalogObservers are local to one negotiated product read. Data captured by
// these callbacks never enters a base snapshot or an event frame.
type CatalogObservers struct {
	Allowed func(string) bool
	Health  func(context.Context)
	Guards  func(id string, at time.Time, global, resident bool)
}

func (s *SettingsSource) FetchObserved(ctx context.Context, action Action, target string, obs CatalogObservers) (SourceSnapshot, error) {
	if s == nil || target != s.catalog || (action != Health && action != ListTerminals) ||
		ctx.Err() != nil || obs.Allowed == nil || !obs.Allowed(target) {
		return SourceSnapshot{}, ErrDenied
	}
	return s.fetch(ctx, action, target, &obs)
}

func (s *SettingsSource) fetch(ctx context.Context, action Action, target string, obs *CatalogObservers) (SourceSnapshot, error) {
	if s == nil || !readAction(action) || !opaque.MatchString(target) || ctx.Err() != nil {
		return SourceSnapshot{}, ErrUnsupported
	}
	doc, err := s.docs.Load(ctx)
	if err != nil || doc == nil || doc.Revision < 1 {
		return SourceSnapshot{}, ErrUnavailable
	}
	match := func(ref ApprovedObject) bool {
		return ref.Action == action && (target == s.catalog || target == ref.RemoteID)
	}
	if !slices.ContainsFunc(s.refs, match) {
		return SourceSnapshot{}, ErrDenied
	}
	var kernel Sample[model.KernelStatus]
	var routes Sample[model.ProxiesView]
	var terminals Sample[model.StrictDeviceList]
	var subs Sample[[]model.SubscriptionView]
	switch action {
	case Overview, Health:
		if s.status.Kernel != nil {
			kernel = s.status.Kernel(ctx)
		}
	case ListRoutes:
		if s.status.Routes != nil {
			routes = s.status.Routes(ctx)
		}
	case ListTerminals:
		if s.status.Terminals != nil {
			terminals = s.status.Terminals(ctx)
		}
	case Subscriptions:
		if s.status.Subscriptions != nil {
			subs = s.status.Subscriptions(ctx)
		}
	}
	now := s.now().UTC()
	rows := make([]SourceRow, 0, len(s.refs))
	for _, ref := range s.refs {
		if !match(ref) || obs != nil && !obs.Allowed(ref.RemoteID) {
			continue
		}
		row := SourceRow{ID: ref.RemoteID, Alias: ref.Label}
		switch action {
		case Overview, Health:
			if action == Health && obs != nil && obs.Health != nil {
				// Only one kernel row is permitted. Include the completed
				// check in this snapshot's observation window.
				obs.Health(ctx)
				now = s.now().UTC()
			}
			if freshAt(kernel.At, now) {
				switch kernel.Value.State {
				case model.KernelRunning:
					row.State = "available"
				case model.KernelStopped, model.KernelFailed:
					row.State = "unavailable"
				case model.KernelStarting, model.KernelStopping:
					row.State = "degraded"
				}
				row.LastChecked = kernel.At
			}
		case ListRoutes:
			if !slices.ContainsFunc(doc.Groups, func(g model.Group) bool { return g.ID == ref.LocalID && !g.Hidden }) &&
				!slices.ContainsFunc(doc.Chains, func(c model.Chain) bool { return c.ID == ref.LocalID && c.Enabled }) {
				continue
			}
			if freshAt(routes.At, now) && len(routes.Value.Groups) <= 512 {
				for _, group := range routes.Value.Groups {
					if group.ID == ref.LocalID && len(group.Members) <= 2048 {
						selected := 0
						for _, member := range group.Members {
							if !member.Selected {
								continue
							}
							selected++
							probe := member.Probe
							if probe.TestedAt != nil && freshAt(*probe.TestedAt, now) && probe.DelayMs > 0 && probe.DelayMs <= 120000 {
								latency := uint64(probe.DelayMs)
								row.LastChecked, row.Latency = *probe.TestedAt, &latency
							}
						}
						if selected != 1 {
							row.LastChecked, row.Latency = time.Time{}, nil
						}
					}
				}
			}
		case ListTerminals:
			if !slices.ContainsFunc(doc.StrictDevices, func(d model.StrictDevice) bool { return d.ID == ref.LocalID }) {
				continue
			}
			if freshAt(terminals.At, now) && terminals.Value.Supported && len(terminals.Value.Devices) <= 512 {
				for _, dev := range terminals.Value.Devices {
					if dev.Device.ID != ref.LocalID || dev.LastCheck == nil || !freshAt(*dev.LastCheck, now) {
						continue
					}
					row.State, row.LastChecked = string(dev.State), *dev.LastCheck
					effective := terminals.Value.GuardHealthy && dev.ResidentGuard
					// Never label an independently unprotected device ready.
					if !effective && dev.State == model.StrictReady {
						row.State = "guardOnly"
					}
					row.GuardOK = &effective
					if obs != nil && obs.Guards != nil {
						obs.Guards(row.ID, row.LastChecked, terminals.Value.GuardHealthy, dev.ResidentGuard)
					}
				}
			}
		case Subscriptions:
			if !slices.ContainsFunc(doc.Subscriptions, func(v model.Subscription) bool { return v.ID == ref.LocalID && v.Enabled }) {
				if s.unconfigured[ref.RemoteID] && !slices.ContainsFunc(doc.Subscriptions, func(v model.Subscription) bool { return v.ID == ref.LocalID }) {
					rows = append(rows, row)
				}
				continue
			}
			if freshAt(subs.At, now) && len(subs.Value) <= 512 {
				for _, sub := range subs.Value {
					if sub.ID != ref.LocalID || !sub.Enabled {
						continue
					}
					if sub.Status.FailCount > 0 || sub.Status.LastError != "" {
						row.State = "error"
					}
					if sub.Status.UpdatedAt != nil && !sub.Status.UpdatedAt.After(now) {
						row.LastChecked = *sub.Status.UpdatedAt
						if row.State == "" {
							row.State = "ok"
							if !freshAt(row.LastChecked, now) {
								row.State = "stale"
							}
						}
						if sub.Status.NodeCount >= 0 && sub.Status.NodeCount <= 50000 {
							count := uint64(sub.Status.NodeCount)
							row.Count = &count
						}
					}
				}
			}
		}
		rows = append(rows, row)
	}
	latest, err := s.docs.Load(ctx)
	if err != nil || latest == nil || latest.Revision != doc.Revision || ctx.Err() != nil {
		return SourceSnapshot{}, ErrUnavailable
	}
	return SourceSnapshot{Version: uint64(doc.Revision), ObservedAt: now, Rows: rows}, nil
}
