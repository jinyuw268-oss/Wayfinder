package remote

import (
	"context"
	"crypto/tls"
	"errors"
	"slices"

	"wayfinder/internal/remote/productwrite"
	"wayfinder/internal/remote/readpreview"
	"wayfinder/internal/remote/trustprep"
)

// ReadSubprotocol requires explicit negotiation without a fallback protocol.
const ReadSubprotocol = "wayfinder-read-v1.1"

type isolatedRead struct {
	store           *trustprep.Store
	source          *readpreview.SettingsSource
	product         bool
	replacement     bool
	preview         *ScopedProductStrictPreview
	writer          *productwrite.Service
	details         ProductSnapshotReader
	panelResponding func(context.Context) bool
	operations      *isolatedMaintenance
}

type readRequest struct {
	RequestID string             `json:"requestId"`
	Action    readpreview.Action `json:"action"`
	Target    string             `json:"targetId"`
}

type readResult struct {
	RequestID string                `json:"requestId"`
	Status    string                `json:"status"`
	Error     string                `json:"error,omitempty"`
	Data      *readpreview.Snapshot `json:"data,omitempty"`
}

type readSession struct {
	lab    *isolatedRead
	permit trustprep.Permit
}

func (s readSession) current() bool {
	return s.lab != nil && s.lab.store.SessionCurrent(s.permit)
}

// EnableIsolatedRead requires trust and an approved source before serving.
func (s *Server) EnableIsolatedRead(explicit bool, local *trustprep.Store, source *readpreview.SettingsSource) error {
	if !explicit || !s.sameLabAuthority(local) || source == nil || len(source.Capabilities()) == 0 && source.PolicyID() == "" || s.read != nil {
		return readpreview.ErrUnsupported
	}
	s.read = &isolatedRead{store: local, source: source}
	return nil
}

func (p readSession) run(ctx context.Context, wire *tls.Conn, ready Ready, live func() bool) bool {
	allowed := func(id string) bool {
		return ctx.Err() == nil && live() && p.lab.store.Allows(p.permit, trustprep.ReadSnapshot, id)
	}
	ready.ProtocolMinor = 1
	diagnosticHints := ready.Capabilities
	ready.Capabilities = p.lab.source.Capabilities()
	if p.lab.product {
		ready.Capabilities = append(ready.Capabilities, diagnosticHints...)
		ready.Capabilities = append(ready.Capabilities, p.lab.operations.productCapabilities(p.permit)...)
		// The sealed product constructor always mounts typed events. The
		// handshake advertises discovery only; each request rechecks scope.
		ready.Capabilities = append(ready.Capabilities, EventsAction)
		if p.lab.details != nil {
			ready.Capabilities = append(ready.Capabilities, "snapshot.details")
			ready.Capabilities = append(ready.Capabilities, p.deviceCapabilities()...)
			// Advertising a visible policy is discovery, not an explicit policy read.
			if id := p.lab.source.PolicyID(); id != "" && p.lab.store.CanReadSnapshot(p.permit, id) {
				ready.Capabilities = append(ready.Capabilities, string(readpreview.PolicySummary))
			}
		}
		if p.previewAdvertised() {
			ready.Capabilities = append(ready.Capabilities, ProductStrictPreviewAction)
			if p.lab.preview.catalog != nil {
				ready.Capabilities = append(ready.Capabilities, ProductStrictCatalogAction)
				if p.lab.writer != nil && p.lab.writer.CanBeginOperation(p.permit) {
					ready.Capabilities = append(ready.Capabilities, ProductStrictWriteCapability)
				}
			}
		}
		ready.Capabilities = advertiseSnapshotEvidence(ready.Capabilities, p.lab.panelResponding != nil)
		ready.Capabilities = advertiseRouteReferences(ready.Capabilities)
	}
	if !live() || writeFrame(wire, ready) != nil {
		return false
	}
	var call productReadRequest
	if readFrame(wire, &call) != nil || !ident.MatchString(call.RequestID) || !live() ||
		call.Details && (!p.lab.product || p.lab.details == nil) ||
		call.Evidence && !slices.Contains(ready.Capabilities, snapshotEvidenceCapability) ||
		call.Referrers && !slices.Contains(ready.Capabilities, routeReferencesCapability) {
		return false
	}
	req := call.readRequest
	fetch := p.lab.source.Fetch
	var evidence snapshotEvidence
	if call.Evidence {
		fetch = evidence.fetch(p.lab, allowed)
	}
	project := readpreview.NewLabProjection(true, func(ctx context.Context, _ readpreview.Action, target string) bool {
		return allowed(target)
	}, fetch)
	snapshot, err := project.Read(ctx, req.Action, req.Target, 1, 1, ready.Capabilities)
	if err == nil && call.Details {
		return p.writeDetails(ctx, wire, call, snapshot, live, evidence)
	}
	out := readResult{RequestID: req.RequestID, Status: "error", Error: "unavailable"}
	switch {
	case err == nil:
		out.Status, out.Error, out.Data = "ok", "", &snapshot
	case errors.Is(err, readpreview.ErrUnsupported):
		out.Error = "unsupported"
	case errors.Is(err, readpreview.ErrDenied):
		out.Error = "denied"
	}
	written := live() && writeFrame(wire, out) == nil
	_ = wire.CloseWrite()
	return written && out.Status == "ok"
}
