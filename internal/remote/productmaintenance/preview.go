// Package productmaintenance exposes the locally approved, read-only
// strict-exit preview. It does not own approval, transaction or commit rights.
package productmaintenance

import (
	"context"
	"errors"
	"math"
	"regexp"

	"wayfinder/internal/remote/changeplan"
)

const (
	version          = 1
	RuntimeDirectory = "remote-maintenance"
	SocketName       = "preview.sock"
)

var (
	ErrOff = errors.New("product maintenance preview unavailable")
	id     = regexp.MustCompile("^[A-Za-z0-9_-]{1,64}$")
)

// Inspect is the existing local strict guard's read-only resolution method.
// No socket layer can call ApplyOwned, FinalizeOwned, or RestoreOwned.
type Inspect interface {
	Resolve(context.Context, changeplan.Intent) ([]changeplan.Change, error)
}

type Target struct {
	RemoteID string
	LocalID  string
	Choices  []Choice
}

type Request struct {
	Target           string `json:"target"`
	Choice           string `json:"choice"`
	ExpectedRevision uint64 `json:"expectedRevision"`
}

type Preview struct {
	Target       string `json:"target"`
	Before       string `json:"before"`
	After        string `json:"after"`
	Revision     uint64 `json:"revision"`
	RequiredHops uint8  `json:"requiredHops"`
}

type Service struct {
	inspector Inspect
	targets   map[string]string
	localIDs  map[string]bool
	options   map[string][]Choice
}

func New(explicit bool, inspector Inspect, targets []Target) (*Service, error) {
	if !explicit || inspector == nil || len(targets) == 0 || len(targets) > 128 {
		return nil, ErrOff
	}
	mapping := make(map[string]string, len(targets))
	seen := make(map[string]bool, len(targets))
	options := make(map[string][]Choice, len(targets))
	for _, t := range targets {
		if t.RemoteID == "catalog" || !id.MatchString(t.RemoteID) || !id.MatchString(t.LocalID) ||
			t.RemoteID == t.LocalID || mapping[t.RemoteID] != "" || seen[t.LocalID] {
			return nil, ErrOff
		}
		if len(t.Choices) > 16 {
			return nil, ErrOff
		}
		catalog := make(map[string]bool, len(t.Choices))
		for _, candidate := range t.Choices {
			if !candidate.Valid() || catalog[candidate.ID] {
				return nil, ErrOff
			}
			catalog[candidate.ID] = true
		}
		options[t.RemoteID] = append([]Choice(nil), t.Choices...)
		mapping[t.RemoteID] = t.LocalID
		seen[t.LocalID] = true
	}
	for remote := range mapping {
		if seen[remote] {
			return nil, ErrOff
		}
	}
	return &Service{inspector, mapping, seen, options}, nil
}

func (req Request) Valid() bool {
	return req.Target != "catalog" && id.MatchString(req.Target) && id.MatchString(req.Choice) &&
		req.ExpectedRevision >= 1 && req.ExpectedRevision <= math.MaxInt64
}

func (p Preview) ValidFor(req Request) bool {
	return p.Target == req.Target && p.After == req.Choice && p.Before != p.After &&
		id.MatchString(p.Before) && p.Revision == req.ExpectedRevision &&
		(p.RequiredHops == 1 || p.RequiredHops == 2)
}

func (s *Service) Preview(ctx context.Context, req Request) (Preview, error) {
	if s == nil || ctx.Err() != nil || !req.Valid() {
		return Preview{}, ErrOff
	}
	local := s.targets[req.Target]
	if local == "" {
		return Preview{}, ErrOff
	}
	if provided := s.options[req.Target]; len(provided) != 0 {
		known := false
		for _, choice := range provided {
			known = known || choice.ID == req.Choice
		}
		if !known {
			return Preview{}, ErrOff
		}
	}
	changes, err := s.inspector.Resolve(ctx, changeplan.Intent{
		Kind: changeplan.ChangeProtectedExit, TargetID: local,
		CandidateID: req.Choice, ExpectedRevision: req.ExpectedRevision,
	})
	if err != nil || ctx.Err() != nil || len(changes) != 1 {
		return Preview{}, ErrOff
	}
	current := changes[0]
	p := Preview{req.Target, current.Previous, current.Next, current.Revision, current.RequiredHops}
	if current.ObjectID != local || !current.Protected || !p.ValidFor(req) ||
		s.localIDs[p.Before] || s.localIDs[p.After] {
		return Preview{}, ErrOff
	}
	return p, nil
}
