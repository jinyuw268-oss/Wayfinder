package remote

import (
	"context"
	"crypto/tls"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"slices"
	"time"

	"wayfinder/internal/remote/readpreview"
	"wayfinder/internal/remote/trustprep"
)

type productReadRequest struct {
	readRequest
	Details   bool
	Evidence  bool
	Referrers bool
	Before    uint64
}

func (r *productReadRequest) UnmarshalJSON(raw []byte) error {
	*r = productReadRequest{}
	var fields map[string]jsontext.Value
	if err := json.Unmarshal(raw, &fields); err != nil {
		return errFrame
	}
	if detail, ok := fields["details"]; ok {
		if string(detail) != "true" || fields["targetId"] == nil {
			return errFrame
		}
		r.Details = true
		delete(fields, "details")
	}
	if evidence, ok := fields["evidence"]; ok {
		if !r.Details || string(evidence) != "true" {
			return errFrame
		}
		r.Evidence = true
		delete(fields, "evidence")
	}
	if refs, ok := fields["referrers"]; ok {
		if !r.Details || string(refs) != "true" {
			return errFrame
		}
		r.Referrers = true
		delete(fields, "referrers")
	}
	if before, ok := fields["before"]; ok {
		if !r.Details || json.Unmarshal(before, &r.Before) != nil || r.Before == 0 {
			return errFrame
		}
		delete(fields, "before")
	}
	clean, e := json.Marshal(fields)
	if e != nil || r.readRequest.UnmarshalJSON(clean) != nil || r.Before != 0 && r.Action != readpreview.Overview ||
		r.Action == readpreview.PolicySummary && !r.Details ||
		r.Referrers && (r.Target != "catalog" || r.Action != readpreview.ListRoutes) ||
		r.Evidence && (r.Target != "catalog" || r.Action != readpreview.Health && r.Action != readpreview.ListTerminals) {
		return errFrame
	}
	return nil
}

type ProductMember struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	Selected bool   `json:"selected"`
}

type ProductFeedEvent struct {
	Reason string    `json:"reason,omitempty"`
	At     time.Time `json:"at"`
	Result string    `json:"result"`
}

// ProductPolicySummary describes configured behavior, not live guard health.
// No host, matcher, target, DNS answer or network address belongs here.
type ProductPolicySummary struct {
	DNSHijack       bool   `json:"dnsHijack"`
	FakeIP          bool   `json:"fakeIP"`
	EnabledRules    int    `json:"enabledRules"`
	EnabledRewrites int    `json:"enabledRewrites"`
	EntryMode       string `json:"entryMode"`
}

type ProductChainChoice struct {
	ID    string `json:"id"`
	First string `json:"first"`
	Last  string `json:"last"`
}

type ProductRowDetails struct {
	ChainChoices    []ProductChainChoice  `json:"chainChoices,omitempty"`
	HomeAlias       string                `json:"homeAlias,omitempty"`
	Online          *bool                 `json:"online,omitempty"`
	Policy          *ProductPolicySummary `json:"policy,omitempty"`
	RefreshHistory  []ProductFeedEvent    `json:"refreshHistory,omitempty"`
	Actions         []string              `json:"actions,omitempty"`
	Up              *int64                `json:"upBps,omitempty"`
	Down            *int64                `json:"downBps,omitempty"`
	Memory          *int64                `json:"memoryBytes,omitempty"`
	SampledAt       *time.Time            `json:"sampledAt,omitempty"`
	MemorySampledAt *time.Time            `json:"memorySampledAt,omitempty"`
	Used            *int64                `json:"usedBytes,omitempty"`
	Total           *int64                `json:"totalBytes,omitempty"`
	Expires         *time.Time            `json:"expiresAt,omitempty"`
	Success         *time.Time            `json:"lastSuccess,omitempty"`
	Kind            string                `json:"kind,omitempty"`
	Hops            []string              `json:"hops,omitempty"`
	References      *int                  `json:"references,omitempty"`
	TerminalRefs    []string              `json:"-"`
	Members         []ProductMember       `json:"members,omitempty"`
	FailedHop       *int                  `json:"failedHop,omitempty"`
	VerifiedAt      *time.Time            `json:"verifiedAt,omitempty"`
}

type ProductSnapshotReader func(context.Context, readpreview.Action, readpreview.Snapshot, func(string) bool) (map[string]ProductRowDetails, error)

func (s readSession) writeDetails(ctx context.Context, wire *tls.Conn, q productReadRequest, v readpreview.Snapshot, live func() bool, evidence snapshotEvidence) bool {
	allowed := func(id string) bool {
		return ctx.Err() == nil && live() && s.lab.store.Allows(s.permit, trustprep.ReadSnapshot, id)
	}
	if !allowed(q.Target) {
		return false
	}
	// The metadata reader considers optional cross-catalog links, some of
	// which the requester cannot see. Keep explicit target and outgoing row
	// checks on Allows, including the final check before publishing a frame.
	visible := func(id string) bool {
		return ctx.Err() == nil && live() && s.lab.store.CanReadSnapshot(s.permit, id)
	}
	meta, e := s.lab.details(ctx, q.Action, v, visible)
	if e != nil {
		return false
	}
	account, e := s.lab.store.ProductAccount(s.permit, q.Before, q.Action == readpreview.Overview && len(v.Rows) > 0)
	if e != nil {
		return false
	}
	type row struct {
		readpreview.Row
		ProductRowDetails
		rowEvidence
		Referrers []string `json:"referrers,omitzero"`
	}
	type payload struct {
		ProtocolMajor uint64    `json:"protocolMajor"`
		ProtocolMinor uint64    `json:"protocolMinor"`
		Revision      uint64    `json:"revision"`
		SnapshotAt    time.Time `json:"snapshotAt"`
		Rows          []row     `json:"rows"`
		trustprep.ProductAccount
	}
	body := payload{v.ProtocolMajor, v.ProtocolMinor, v.Revision, v.SnapshotAt, make([]row, 0, len(v.Rows)), account}
	for _, r := range v.Rows {
		if !allowed(r.ID) {
			return false
		}
		detail := meta[r.ID]
		if q.Action == readpreview.PolicySummary {
			if r.ID != s.lab.source.PolicyID() {
				return false
			}
			detail = ProductRowDetails{Policy: detail.Policy}
		} else {
			detail.Policy = nil
			detail.Actions = s.lab.operations.productActions(s.permit, r.ID)
			if !slices.Contains(detail.Actions, "chain.edit") {
				detail.ChainChoices = nil
			}
		}
		entry := row{Row: r, ProductRowDetails: detail, rowEvidence: evidence.row(q.Action, r, v.SnapshotAt)}
		if q.Referrers {
			ids, valid := visibleRouteRefs(detail, s.lab.source.ApprovedTerminal, allowed)
			if !valid {
				return false
			}
			entry.Referrers = ids
		}
		body.Rows = append(body.Rows, entry)
	}
	if !allowed(q.Target) || writeFrame(wire, struct {
		ID     string  `json:"requestId"`
		Status string  `json:"status"`
		Data   payload `json:"data"`
	}{q.RequestID, "ok", body}) != nil {
		return false
	}
	_ = wire.CloseWrite()
	return true
}
