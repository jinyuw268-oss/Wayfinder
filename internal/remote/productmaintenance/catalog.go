package productmaintenance

import (
	"context"
	"strings"
	"unicode"
	"unicode/utf8"
)

type Choice struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

func (c Choice) Valid() bool {
	if !id.MatchString(c.ID) || !utf8.ValidString(c.Label) || strings.TrimSpace(c.Label) == "" || len(c.Label) > 120 {
		return false
	}
	for _, r := range c.Label {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != ' ' && r != '-' && r != '_' && r != '·' &&
			r != '(' && r != ')' && r != '（' && r != '）' {
			return false
		}
	}
	return true
}

type CatalogRequest struct {
	Target           string `json:"target"`
	ExpectedRevision uint64 `json:"expectedRevision"`
}

func (r CatalogRequest) Valid() bool {
	return Request{r.Target, "placeholder", r.ExpectedRevision}.Valid()
}

type Catalog struct {
	Target       string   `json:"target"`
	Revision     uint64   `json:"revision"`
	Active       string   `json:"active"`
	ActiveLabel  string   `json:"activeLabel,omitempty"`
	RequiredHops uint8    `json:"requiredHops"`
	Approved     []Choice `json:"approved"`
}

func (c Catalog) ValidFor(r CatalogRequest) bool {
	if !r.Valid() || c.Target != r.Target || c.Revision != r.ExpectedRevision || !id.MatchString(c.Active) ||
		(c.RequiredHops != 1 && c.RequiredHops != 2) || len(c.Approved) == 0 || len(c.Approved) > 16 ||
		(c.ActiveLabel != "" && !(Choice{ID: c.Active, Label: c.ActiveLabel}).Valid()) {
		return false
	}
	seen := make(map[string]bool, len(c.Approved))
	for _, candidate := range c.Approved {
		if !candidate.Valid() || candidate.ID == c.Active || seen[candidate.ID] {
			return false
		}
		seen[candidate.ID] = true
	}
	return true
}

// Catalog reports only operator-named choices that the real local strict
// resolver can currently inspect under the same settings revision. Reading
// this list does not schedule, reserve, or authorize a write.
func (s *Service) Catalog(ctx context.Context, in CatalogRequest) (Catalog, error) {
	if s == nil || !in.Valid() || ctx.Err() != nil {
		return Catalog{}, ErrOff
	}
	options := s.options[in.Target]
	if len(options) == 0 {
		return Catalog{}, ErrOff
	}
	out := Catalog{Target: in.Target, Revision: in.ExpectedRevision}
	for _, choice := range options {
		if ctx.Err() != nil {
			return Catalog{}, ErrOff
		}
		p, e := s.Preview(ctx, Request{in.Target, choice.ID, in.ExpectedRevision})
		if e != nil {
			continue
		}
		if out.Active == "" {
			out.Active, out.RequiredHops = p.Before, p.RequiredHops
		}
		if p.Before != out.Active || p.RequiredHops != out.RequiredHops {
			return Catalog{}, ErrOff
		}
		out.Approved = append(out.Approved, choice)
	}
	for _, current := range options {
		if current.ID == out.Active {
			out.ActiveLabel = current.Label
			break
		}
	}
	if ctx.Err() != nil || !out.ValidFor(in) {
		return Catalog{}, ErrOff
	}
	return out, nil
}
