// Package readpreview contains an opt-in, isolated-contract projection.
// It is not mounted on any API listener and does not call local HTTP handlers.
package readpreview

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

type Action string

const (
	Overview      Action = "overview.get"
	Health        Action = "health.get"
	ListRoutes    Action = "proxies.list"
	ListTerminals Action = "strict.list"
	Subscriptions Action = "subscription.list"
	PolicySummary Action = "policy.summary"
)

var ErrUnsupported = errors.New("verified read capability is unavailable")
var ErrDenied = errors.New("verified read scope denied")
var ErrUnavailable = errors.New("source data unavailable")

var opaque = regexp.MustCompile("^[A-Za-z0-9_-]{1,64}$")

// Permit is supplied by the already authenticated server session adapter,
// not a role, scope, or generation asserted by the phone.
type Permit func(context.Context, Action, string) bool

type Fetch func(context.Context, Action, string) (SourceSnapshot, error)

type SourceSnapshot struct {
	Version    uint64
	ObservedAt time.Time
	Rows       []SourceRow
}

type SourceRow struct {
	ID          string
	Alias       string
	State       string
	LastChecked time.Time
	Latency     *uint64
	Count       *uint64
	GuardOK     *bool

	// These fields must never cross the projection. V2 interfaces retain
	// separate secret ownership.
	InternalURL string
	Credential  string
}

type Snapshot struct {
	ProtocolMajor uint64    `json:"protocolMajor"`
	ProtocolMinor uint64    `json:"protocolMinor"`
	Revision      uint64    `json:"revision"`
	SnapshotAt    time.Time `json:"snapshotAt"`
	Rows          []Row     `json:"rows"`
}

type Row struct {
	ID          string     `json:"id"`
	Alias       string     `json:"alias"`
	State       string     `json:"state"`
	LastChecked *time.Time `json:"lastChecked,omitempty"`
	LatencyMS   *uint64    `json:"latencyMs,omitempty"`
	NodeCount   *uint64    `json:"nodeCount,omitempty"`
	GuardOK     *bool      `json:"guardHealthy,omitempty"`
}

type Service struct {
	enabled bool
	permit  Permit
	read    Fetch
	now     func() time.Time
}

// NewLabProjection is switchable only by its caller. With no configured
// capability and authorization transport there is no fallback or data path.
func NewLabProjection(explicitLabEnable bool, authorize Permit, read Fetch) *Service {
	return &Service{explicitLabEnable, authorize, read, time.Now}
}

func readAction(action Action) bool {
	switch action {
	case Overview, Health, ListRoutes, ListTerminals, Subscriptions, PolicySummary:
		return true
	default:
		return false
	}
}

func ReadCapability(action Action, major, minor uint64, negotiated []string) bool {
	if !readAction(action) || major != 1 || minor < 1 || len(negotiated) > 32 {
		return false
	}
	seen, found := make(map[string]bool, len(negotiated)), false
	for _, id := range negotiated {
		if seen[id] || id == "" {
			return false
		}
		seen[id] = true
		found = found || id == string(action)
	}
	return found
}

func (s *Service) Read(ctx context.Context, action Action, target string, major, minor uint64, negotiated []string) (Snapshot, error) {
	if s == nil || !s.enabled || s.read == nil || s.permit == nil || !ReadCapability(action, major, minor, negotiated) {
		return Snapshot{}, ErrUnsupported
	}
	if ctx.Err() != nil || !opaque.MatchString(target) || !s.permit(ctx, action, target) {
		return Snapshot{}, ErrDenied
	}
	raw, err := s.read(ctx, action, target)
	if err != nil {
		return Snapshot{}, ErrUnavailable
	}
	if ctx.Err() != nil || !s.permit(ctx, action, target) {
		return Snapshot{}, ErrDenied
	}
	now := s.now().UTC()
	if raw.Version == 0 || raw.ObservedAt.IsZero() || raw.ObservedAt.After(now.Add(5*time.Second)) ||
		raw.ObservedAt.Before(now.Add(-5*time.Minute)) || len(raw.Rows) > 64 {
		return Snapshot{}, ErrUnavailable
	}
	out := Snapshot{1, 1, raw.Version, raw.ObservedAt.UTC(), make([]Row, 0, len(raw.Rows))}
	complete := make(map[string]bool, len(raw.Rows))
	for _, from := range raw.Rows {
		if !opaque.MatchString(from.ID) || complete[from.ID] || !validAlias(from.Alias) ||
			!s.permit(ctx, action, from.ID) {
			continue
		}
		complete[from.ID] = true
		out.Rows = append(out.Rows, render(action, from, raw.ObservedAt))
	}
	if ctx.Err() != nil || !s.permit(ctx, action, target) {
		return Snapshot{}, ErrDenied
	}
	for _, row := range out.Rows {
		if !s.permit(ctx, action, row.ID) {
			return Snapshot{}, ErrDenied
		}
	}
	return out, nil
}

func validAlias(s string) bool {
	return s != "" && len(s) <= 96 && utf8.ValidString(s) && strings.TrimSpace(s) == s &&
		!strings.ContainsFunc(s, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) })
}

func render(action Action, in SourceRow, at time.Time) Row {
	out := Row{ID: in.ID, Alias: in.Alias, State: "unknown"}
	if !in.LastChecked.IsZero() && !in.LastChecked.After(at) {
		stamp := in.LastChecked.UTC()
		out.LastChecked = &stamp
	}
	switch action {
	case ListTerminals:
		switch in.State {
		case "ready", "blocked", "paused", "guardOnly":
			if out.LastChecked != nil {
				out.State = in.State
			}
		}
		if out.LastChecked != nil && in.GuardOK != nil {
			observed := *in.GuardOK
			out.GuardOK = &observed
		}
	case ListRoutes:
		if out.LastChecked != nil && in.Latency != nil && *in.Latency <= 120000 {
			latency := *in.Latency
			out.LatencyMS = &latency
		}
	case Subscriptions:
		if in.Count != nil && *in.Count <= 50000 {
			count := *in.Count
			out.NodeCount = &count
		}
		switch in.State {
		case "ok", "stale", "error":
			out.State = in.State
		}
	case Overview, Health:
		switch in.State {
		case "available", "unavailable", "degraded":
			if out.LastChecked != nil {
				out.State = in.State
			}
		}
	}
	return out
}
