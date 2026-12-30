package remote

import (
	"context"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

const feedImpactsCapability = "feed.impacts"
const maxFeedImpacts = 32

// Independent of the credential deadline and of the guarded write set.
type feedImpactsOptIn bool

func (v *feedImpactsOptIn) UnmarshalJSON(raw []byte) error {
	if string(raw) != "true" {
		return errFrame
	}
	*v = true
	return nil
}

type feedImpactReader interface {
	ProductFeedImpacts(context.Context, string) ([]ProductFeedImpact, bool)
}

type feedImpactList struct {
	Items   []ProductFeedImpact `json:"items"`
	Partial bool                `json:"partial"`
}

func feedImpactRank(kind string) int {
	switch kind {
	case "terminal":
		return 0
	case "chain":
		return 1
	case "group":
		return 2
	case "dynamicGroup":
		return 3
	}
	return -1
}

// Counts can include private local consumers and non-displayable references.
// Only the approved intersection is shown. Never interpret it as the list
// of targets required to approve a mutation.
func visibleFeedImpacts(target string, d ProductFeedDifference, rows []ProductFeedImpact, readable func(string) bool) (*feedImpactList, bool) {
	if len(rows) > 64 || readable == nil || d.Referenced < 0 || d.DynamicGroups < 0 {
		return nil, false
	}
	out := &feedImpactList{Items: []ProductFeedImpact{}}
	seen := map[string]bool{target: true, "catalog": true}
	dynamic := 0
	for _, r := range rows {
		if !ident.MatchString(r.ID) || seen[r.ID] || feedImpactRank(r.Kind) < 0 ||
			len(r.Alias) == 0 || len(r.Alias) > 96 || !utf8.ValidString(r.Alias) ||
			strings.TrimSpace(r.Alias) != r.Alias || strings.ContainsAny(r.Alias, "@:/\\?#") ||
			strings.ContainsFunc(r.Alias, func(c rune) bool { return unicode.IsControl(c) || unicode.Is(unicode.Cf, c) }) {
			return nil, false
		}
		seen[r.ID] = true
		if r.Kind == "dynamicGroup" {
			dynamic++
		}
		if readable(r.ID) {
			out.Items = append(out.Items, r)
		}
	}
	if dynamic > d.DynamicGroups || len(rows)-dynamic > d.Referenced {
		return nil, false
	}
	slices.SortFunc(out.Items, func(a, b ProductFeedImpact) int {
		if a.Kind != b.Kind {
			return feedImpactRank(a.Kind) - feedImpactRank(b.Kind)
		}
		return strings.Compare(a.ID, b.ID)
	})
	if len(out.Items) > maxFeedImpacts {
		out.Items = out.Items[:maxFeedImpacts]
	}
	// A guarded plan is supplied only after the runtime approved every
	// mandatory consumer. Do not show an inconsistent subset as actionable.
	if d.Application == "guarded" {
		if len(d.Impact) < 2 || len(d.Impact) > 9 || len(d.Impact) != d.Referenced {
			return nil, false
		}
		for _, required := range d.Impact {
			if !slices.Contains(out.Items, required) {
				return nil, false
			}
		}
	}
	out.Partial = len(out.Items) < len(rows) || dynamic < d.DynamicGroups || len(rows)-dynamic < d.Referenced
	return out, true
}
