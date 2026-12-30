package remote

import (
	"slices"

	"wayfinder/internal/remote/readpreview"
)

const routeReferencesCapability = "snapshot.references"

// A reference only links two approved catalogs. It confers no action or
// ability to read another object. Clients resolve names in their terminal list.
func advertiseRouteReferences(caps []string) []string {
	if len(caps) < 32 && slices.Contains(caps, "snapshot.details") &&
		slices.Contains(caps, string(readpreview.ListRoutes)) && slices.Contains(caps, string(readpreview.ListTerminals)) &&
		!slices.Contains(caps, routeReferencesCapability) {
		return append(caps, routeReferencesCapability)
	}
	return caps
}

// Keep the old count-only field on legacy requests. An unknown count is
// distinct from a confirmed empty set. Recheck each link at reply time.
func visibleRouteRefs(detail ProductRowDetails, approved, allowed func(string) bool) ([]string, bool) {
	if detail.References == nil {
		return nil, len(detail.TerminalRefs) == 0
	}
	n := *detail.References
	if n < 0 || n > 64 || n != len(detail.TerminalRefs) {
		return nil, false
	}
	ids := make([]string, 0, n)
	for _, id := range detail.TerminalRefs {
		if !ident.MatchString(id) || id == "catalog" || slices.Contains(ids, id) || !approved(id) || !allowed(id) {
			return nil, false
		}
		ids = append(ids, id)
	}
	return ids, true
}
