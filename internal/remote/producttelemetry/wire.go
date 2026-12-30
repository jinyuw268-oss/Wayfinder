// Package producttelemetry is the typed, least-data read bridge from the
// local runtime to the independently authenticated mobile authority.
package producttelemetry

import (
	"context"
	"errors"
	"regexp"
	"time"

	"wayfinder/internal/model"
	"wayfinder/internal/remote/readpreview"
	"wayfinder/internal/settings"
)

const (
	RuntimeDirectory = "remote-product"
	SocketName       = "read.sock"
	maxWire          = 128 << 10
)

var ErrOff = errors.New("product runtime observations unavailable")
var objectID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

type Terminal struct {
	ID       string                  `json:"id"`
	State    model.StrictDeviceState `json:"state"`
	Observed time.Time               `json:"observed"`
	Resident bool                    `json:"resident"`
}

type Route struct {
	ID       string    `json:"id"`
	Observed time.Time `json:"observed"`
	Latency  int       `json:"latencyMs"`
}
type Subscription struct {
	ID      string    `json:"id"`
	Success time.Time `json:"success"`
	Nodes   int       `json:"nodes"`
	Failed  bool      `json:"failed"`
}

type GroupMetadata struct {
	ID     string `json:"id"`
	Hidden bool   `json:"hidden"`
}
type ActiveObject struct {
	ID      string `json:"id"`
	Enabled bool   `json:"enabled"`
}
type SettingsMetadata struct {
	Revision      int64           `json:"revision"`
	Groups        []GroupMetadata `json:"groups"`
	Chains        []ActiveObject  `json:"chains"`
	Terminals     []string        `json:"terminals"`
	Subscriptions []ActiveObject  `json:"subscriptions"`
}

type Snapshot struct {
	Config        *SettingsMetadata `json:"config,omitempty"`
	Version       int               `json:"version"`
	At            time.Time         `json:"at"`
	Kernel        model.KernelState `json:"kernel"`
	StrictPresent bool              `json:"strictPresent"`
	GuardHealthy  bool              `json:"guardHealthy"`
	Routes        []Route           `json:"routes"`
	Terminals     []Terminal        `json:"terminals"`
	Subscriptions []Subscription    `json:"subscriptions"`
}

type Read func(context.Context) (Snapshot, error)

// Bound is shared by both endpoints. It refuses stale or contradictory
// status, hidden labels, duplicate objects, and resource-heavy replies.
func (s Snapshot) Bound(now time.Time) bool {
	if s.Version != 1 || s.At.IsZero() || s.At.After(now.Add(3*time.Second)) ||
		s.At.Before(now.Add(-15*time.Second)) || len(s.Terminals) > 512 || len(s.Subscriptions) > 512 || len(s.Routes) > 512 ||
		(!s.StrictPresent && (s.GuardHealthy || len(s.Terminals) != 0)) {
		return false
	}
	if s.Config != nil && !s.Config.valid() {
		return false
	}
	switch s.Kernel {
	case "", model.KernelRunning, model.KernelStopped, model.KernelFailed, model.KernelStarting, model.KernelStopping:
	default:
		return false
	}
	seen := make(map[string]bool, len(s.Terminals)+len(s.Subscriptions)+len(s.Routes))
	for _, p := range s.Routes {
		if !objectID.MatchString(p.ID) || seen["r:"+p.ID] || p.Observed.IsZero() ||
			p.Observed.After(s.At) || p.Observed.Before(s.At.Add(-2*time.Minute)) || p.Latency <= 0 || p.Latency > 120000 {
			return false
		}
		seen["r:"+p.ID] = true
	}
	for _, v := range s.Terminals {
		if !objectID.MatchString(v.ID) || seen["t:"+v.ID] || v.Observed.IsZero() ||
			v.Observed.After(s.At) || v.Observed.Before(s.At.Add(-2*time.Minute)) {
			return false
		}
		seen["t:"+v.ID] = true
		switch v.State {
		case model.StrictReady:
			if !s.GuardHealthy || !v.Resident {
				return false
			}
		case model.StrictBlocked, model.StrictPaused, model.StrictGuardOnly:
		default:
			return false
		}
	}
	for _, v := range s.Subscriptions {
		if !objectID.MatchString(v.ID) || seen["s:"+v.ID] || v.Nodes < 0 || v.Nodes > 50000 ||
			v.Success.After(s.At) || (v.Success.IsZero() && v.Nodes != 0) {
			return false
		}
		seen["s:"+v.ID] = true
	}
	return true
}

func (m *SettingsMetadata) valid() bool {
	if m == nil || m.Revision < 1 || len(m.Groups)+len(m.Chains)+len(m.Terminals)+len(m.Subscriptions) > 1024 {
		return false
	}
	seen := map[string]bool{}
	add := func(prefix, id string) bool {
		if !objectID.MatchString(id) || seen[prefix+id] {
			return false
		}
		seen[prefix+id] = true
		return true
	}
	for _, g := range m.Groups {
		if !add("g:", g.ID) {
			return false
		}
	}
	for _, g := range m.Chains {
		if !add("c:", g.ID) {
			return false
		}
	}
	for _, id := range m.Terminals {
		if !add("t:", id) {
			return false
		}
	}
	for _, g := range m.Subscriptions {
		if !add("s:", g.ID) {
			return false
		}
	}
	return true
}

func DescribeSettings(doc *settings.Document) *SettingsMetadata {
	if doc == nil {
		return nil
	}
	m := &SettingsMetadata{Revision: doc.Revision}
	for _, g := range doc.Groups {
		m.Groups = append(m.Groups, GroupMetadata{g.ID, g.Hidden})
	}
	for _, g := range doc.Chains {
		m.Chains = append(m.Chains, ActiveObject{g.ID, g.Enabled})
	}
	for _, t := range doc.StrictDevices {
		m.Terminals = append(m.Terminals, t.ID)
	}
	for _, f := range doc.Subscriptions {
		m.Subscriptions = append(m.Subscriptions, ActiveObject{f.ID, f.Enabled})
	}
	if !m.valid() {
		return nil
	}
	return m
}

func Project(read Read) readpreview.SettingsTelemetry {
	if read == nil {
		return readpreview.SettingsTelemetry{}
	}
	return readpreview.SettingsTelemetry{
		Kernel: func(ctx context.Context) readpreview.Sample[model.KernelStatus] {
			s, e := read(ctx)
			if e != nil || !s.Bound(time.Now()) || s.Kernel == "" {
				return readpreview.Sample[model.KernelStatus]{}
			}
			return readpreview.Sample[model.KernelStatus]{Value: model.KernelStatus{State: s.Kernel}, At: s.At}
		},
		Routes: func(ctx context.Context) readpreview.Sample[model.ProxiesView] {
			s, e := read(ctx)
			if e != nil || !s.Bound(time.Now()) {
				return readpreview.Sample[model.ProxiesView]{}
			}
			v := model.ProxiesView{}
			for _, p := range s.Routes {
				stamp := p.Observed
				v.Groups = append(v.Groups, model.GroupView{ID: p.ID, Members: []model.GroupMemberView{{Selected: true, Probe: model.NodeProbe{DelayMs: p.Latency, TestedAt: &stamp}}}})
			}
			return readpreview.Sample[model.ProxiesView]{Value: v, At: s.At}
		},
		Terminals: func(ctx context.Context) readpreview.Sample[model.StrictDeviceList] {
			s, e := read(ctx)
			if e != nil || !s.Bound(time.Now()) || !s.StrictPresent {
				return readpreview.Sample[model.StrictDeviceList]{}
			}
			v := model.StrictDeviceList{Supported: true, GuardHealthy: s.GuardHealthy}
			for _, d := range s.Terminals {
				observed := d.Observed
				v.Devices = append(v.Devices, model.StrictDeviceStatus{Device: model.StrictDevice{ID: d.ID}, State: d.State, LastCheck: &observed, ResidentGuard: d.Resident})
			}
			return readpreview.Sample[model.StrictDeviceList]{Value: v, At: s.At}
		},
		Subscriptions: func(ctx context.Context) readpreview.Sample[[]model.SubscriptionView] {
			s, e := read(ctx)
			if e != nil || !s.Bound(time.Now()) {
				return readpreview.Sample[[]model.SubscriptionView]{}
			}
			v := make([]model.SubscriptionView, 0, len(s.Subscriptions))
			for _, e := range s.Subscriptions {
				status := model.SubscriptionStatus{NodeCount: e.Nodes}
				if e.Failed {
					status.FailCount = 1
				}
				if !e.Success.IsZero() {
					stamp := e.Success
					status.UpdatedAt = &stamp
				}
				v = append(v, model.SubscriptionView{ID: e.ID, Enabled: true, Status: status})
			}
			return readpreview.Sample[[]model.SubscriptionView]{Value: v, At: s.At}
		},
	}
}
