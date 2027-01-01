package remote

import (
	"context"
	"crypto/tls"

	"wayfinder/internal/remote/productmaintenance"
	"wayfinder/internal/remote/productwrite"
	"wayfinder/internal/remote/trustprep"
)

const (
	// This protocol only inspects a current, locally-approved strict-exit
	// choice. It creates no operation identifier or confirmation ticket.
	ProductStrictPreviewSubprotocol = "wayfinder-strict-preview-v1.1"
	ProductStrictPreviewAction      = "strict.inspectExit"
	ProductStrictCatalogAction      = "strict.listExitChoices"
)

type ProductStrictPreviewGrant struct {
	DeviceID string   `json:"deviceId"`
	Targets  []string `json:"targets"`
}

type ScopedProductStrictPreview struct {
	inspect func(context.Context, productmaintenance.Request) (productmaintenance.Preview, error)
	catalog func(context.Context, productmaintenance.CatalogRequest) (productmaintenance.Catalog, error)
	grants  map[string]map[string]bool
}

// NewScopedProductStrictPreview requires a separately provisioned local
// device/target grant, in addition to a live product read permit. It neither
// grants this ability to every viewer nor configures a write path.
func NewScopedProductStrictPreview(explicit bool,
	inspect func(context.Context, productmaintenance.Request) (productmaintenance.Preview, error),
	set []ProductStrictPreviewGrant,
) (*ScopedProductStrictPreview, error) {
	return newScopedStrictPreview(explicit, inspect, nil, set)
}

func NewScopedProductStrictPreviewWithCatalog(explicit bool,
	inspect func(context.Context, productmaintenance.Request) (productmaintenance.Preview, error),
	catalog func(context.Context, productmaintenance.CatalogRequest) (productmaintenance.Catalog, error),
	set []ProductStrictPreviewGrant,
) (*ScopedProductStrictPreview, error) {
	if catalog == nil {
		return nil, productmaintenance.ErrOff
	}
	return newScopedStrictPreview(explicit, inspect, catalog, set)
}

func newScopedStrictPreview(explicit bool,
	inspect func(context.Context, productmaintenance.Request) (productmaintenance.Preview, error),
	catalog func(context.Context, productmaintenance.CatalogRequest) (productmaintenance.Catalog, error),
	set []ProductStrictPreviewGrant,
) (*ScopedProductStrictPreview, error) {
	if !explicit || inspect == nil || len(set) == 0 || len(set) > 64 {
		return nil, productmaintenance.ErrOff
	}
	grants := make(map[string]map[string]bool, len(set))
	for _, rule := range set {
		if !hexHash.MatchString(rule.DeviceID) || grants[rule.DeviceID] != nil || len(rule.Targets) == 0 || len(rule.Targets) > 64 {
			return nil, productmaintenance.ErrOff
		}
		targets := make(map[string]bool, len(rule.Targets))
		for _, target := range rule.Targets {
			if target == "catalog" || !ident.MatchString(target) || targets[target] {
				return nil, productmaintenance.ErrOff
			}
			targets[target] = true
		}
		grants[rule.DeviceID] = targets
	}
	return &ScopedProductStrictPreview{inspect, catalog, grants}, nil
}

func (p readSession) previewAllowed(target string) bool {
	guard := p.lab.preview
	return guard != nil && p.current() && guard.grants[p.permit.DeviceID()][target] &&
		p.lab.store.Allows(p.permit, trustprep.ReadSnapshot, target)
}

func (p readSession) previewAdvertised() bool {
	if p.lab.preview != nil {
		for target, granted := range p.lab.preview.grants[p.permit.DeviceID()] {
			if granted && p.current() && p.lab.store.CanReadSnapshot(p.permit, target) {
				return true
			}
		}
	}
	return false
}

type productStrictRequest struct {
	ID      string                             `json:"requestId"`
	Action  string                             `json:"action"`
	Input   *productmaintenance.Request        `json:"inspect,omitempty"`
	Catalog *productmaintenance.CatalogRequest `json:"catalog,omitempty"`
}

type productStrictResult struct {
	ID              string                      `json:"requestId"`
	Status          string                      `json:"status"`
	Preview         *productmaintenance.Preview `json:"preview,omitempty"`
	Choices         *productmaintenance.Catalog `json:"choices,omitempty"`
	WritableChoices []string                    `json:"writableChoices,omitempty"`
}

func (p readSession) productStrictPreview(ctx context.Context, wire *tls.Conn, ready Ready, live func() bool) {
	if !live() || !p.previewAdvertised() {
		return
	}
	app := p.lab.preview
	ready.Capabilities = []string{ProductStrictPreviewAction}
	if app.catalog != nil {
		ready.Capabilities = append(ready.Capabilities, ProductStrictCatalogAction)
	}
	if writeFrame(wire, ready) != nil {
		return
	}
	var r productStrictRequest
	if readFrame(wire, &r) != nil || !live() || !ident.MatchString(r.ID) ||
		(r.Input == nil) == (r.Catalog == nil) {
		return
	}
	out := productStrictResult{ID: r.ID, Status: "readOnly"}
	if r.Action == ProductStrictPreviewAction && r.Input != nil && r.Input.Valid() && p.previewAllowed(r.Input.Target) {
		answer, e := app.inspect(ctx, *r.Input)
		if e != nil || !answer.ValidFor(*r.Input) || !live() || !p.previewAllowed(r.Input.Target) {
			return
		}
		out.Preview = &answer
	} else if r.Action == ProductStrictCatalogAction && app.catalog != nil && r.Catalog != nil &&
		r.Catalog.Valid() && p.previewAllowed(r.Catalog.Target) {
		answer, e := app.catalog(ctx, *r.Catalog)
		if e != nil || !answer.ValidFor(*r.Catalog) || !live() || !p.previewAllowed(r.Catalog.Target) {
			return
		}
		out.Choices = &answer
		if p.lab.writer != nil {
			for _, c := range answer.Approved {
				if p.lab.writer.AllowsCommand(p.permit, productwrite.Command{Step: productwrite.StepPreview,
					Target: answer.Target, Choice: c.ID, ExpectedRevision: answer.Revision}) {
					out.WritableChoices = append(out.WritableChoices, c.ID)
				}
			}
		}
	} else {
		return
	}
	// Eligibility is a hint, not a write permit. No change plan, nonce or
	// handle is generated by either read operation.
	if !live() {
		return
	}
	_ = writeFrame(wire, out)
	_ = wire.CloseWrite()
}
