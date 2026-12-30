package remote

import (
	"context"
	"encoding/json/jsontext"
	"fmt"
	"io"
	"time"

	"wayfinder/internal/remote/productdiagnosticgate"
	"wayfinder/internal/remote/trustprep"
)

const ProductFixedDiagnosticSubprotocol = "wayfinder-fixed-diagnostic-v1"

type ProductFixedDiagnosticProfile struct {
	Node, Target string
	Revision     uint64
	// Policy is local owner configuration, never chosen in a phone frame.
	RequireIndependentConfirmation bool
	Capture                        func(context.Context, productdiagnosticgate.Scope) (productdiagnosticgate.ApprovedNode, error)
	Transport                      productdiagnosticgate.OwnerSingleTransport
}

type ProductFixedDiagnosticMount struct {
	router   string
	trust    *trustprep.Store
	profile  ProductFixedDiagnosticProfile
	presence *DiagnosticAttestationOwner
	ledger   *fixedDiagnosticLedger
}

func NewProductFixedDiagnosticMount(explicit bool, router string, trust *trustprep.Store,
	p *ProductFixedDiagnosticProfile, presence ...*DiagnosticAttestationOwner) (*ProductFixedDiagnosticMount, error) {
	if !explicit || !ident.MatchString(router) || trust == nil || p == nil || !ident.MatchString(p.Node) ||
		!ident.MatchString(p.Target) || p.Revision == 0 || p.Capture == nil || p.Transport == nil {
		return nil, productdiagnosticgate.ErrUnavailable
	}
	var a *DiagnosticAttestationOwner
	if p.RequireIndependentConfirmation {
		if len(presence) != 1 || !presence[0].Owns(router, trust) {
			return nil, productdiagnosticgate.ErrUnavailable
		}
		a = presence[0]
	} else if len(presence) != 0 {
		return nil, productdiagnosticgate.ErrUnavailable
	}
	return &ProductFixedDiagnosticMount{router, trust, *p, a, newFixedDiagnosticLedger()}, nil
}
func (m *ProductFixedDiagnosticMount) owns(router string, trust *trustprep.Store) bool {
	return m != nil && trust != nil && m.trust == trust && m.router == router && m.profile.Revision != 0 && m.ledger != nil &&
		(!m.profile.RequireIndependentConfirmation || m.presence.Owns(router, trust))
}
func (m *ProductFixedDiagnosticMount) descriptor(generation uint64) string {
	return fmt.Sprintf("diag.fixed.v1:%s:%s:%d:%d", m.profile.Node, m.profile.Target, generation, m.profile.Revision)
}

// Read handshake advertises a UI-only hint to the exact approved device. A
// later diagnostic still must open a freshly proved session and authorize.
func (s *Server) fixedDiagnosticHint(ctx context.Context, p trustprep.Principal, device string, permit trustprep.Permit, live func() bool) string {
	m := s.fixedDiagnostic
	if s.read == nil || !m.owns(s.RouterID, s.read.store) || m.profile.RequireIndependentConfirmation ||
		!live() || !m.trust.AllowsProductDiagnostic(ctx, permit, m.profile.Target) {
		return ""
	}
	_, gen, err := m.trust.CurrentDeviceProofBinding(ctx, device, p)
	if err != nil || !live() || !m.trust.AllowsProductDiagnostic(ctx, permit, m.profile.Target) {
		return ""
	}
	scope := productdiagnosticgate.Scope{
		Router: m.router, PrincipalDigest: fingerprint([]byte(p.Issuer + "\x00" + p.Subject)), DeviceDigest: device,
		TargetID: m.profile.Target, Generation: gen, ProfileRevision: m.profile.Revision,
	}
	node, e := m.profile.Capture(ctx, scope)
	if e != nil || node.Scope != scope || node.NodeInstanceDigest == "" || node.DestinationSeal == "" || !live() || !m.trust.AllowsProductDiagnostic(ctx, permit, m.profile.Target) {
		return ""
	}
	hint := m.descriptor(gen)
	if len(hint) > 64 {
		return ""
	}
	return hint
}

// Only the preapproved profile is used; the client cannot supply a native tag,
// URL, fallback, hardware policy or a substitute authority.
func (s *Server) runProductFixedDiagnostic(ctx context.Context, wire io.ReadWriter, ready Ready,
	principal trustprep.Principal, device, principalDigest string, permit trustprep.Permit, live func() bool) {
	m := s.fixedDiagnostic
	if s.read == nil || !m.owns(s.RouterID, s.read.store) {
		return
	}
	m.run(ctx, wire, ready, principal, device, principalDigest, permit, live, s.now)
}

func (m *ProductFixedDiagnosticMount) run(ctx context.Context, wire io.ReadWriter, ready Ready,
	principal trustprep.Principal, device, principalDigest string, permit trustprep.Permit, live func() bool, now func() time.Time) {
	if !live() || principalDigest != fingerprint([]byte(principal.Issuer+"\x00"+principal.Subject)) ||
		!m.trust.AllowsProductDiagnostic(ctx, permit, m.profile.Target) {
		return
	}
	login, gen, err := m.trust.CurrentDeviceProofBinding(ctx, device, principal)
	if err != nil {
		return
	}
	scope := productdiagnosticgate.Scope{Router: m.router, PrincipalDigest: principalDigest, DeviceDigest: device,
		TargetID: m.profile.Target, Generation: gen, ProfileRevision: m.profile.Revision}
	current := func(active context.Context, test productdiagnosticgate.Scope) bool {
		if active.Err() != nil || ctx.Err() != nil || test != scope || !live() ||
			!m.trust.AllowsProductDiagnostic(active, permit, scope.TargetID) {
			return false
		}
		key, latest, err := m.trust.CurrentDeviceProofBinding(active, device, principal)
		if err != nil || key != login || latest != gen {
			return false
		}
		if m.profile.RequireIndependentConfirmation {
			_, err = m.presence.Lookup(active, productdiagnosticgate.RegistrationIdentity{Router: m.router, Principal: principalDigest, Device: device, Generation: gen}, login)
			if err != nil {
				return false
			}
		}
		return live() && active.Err() == nil && m.trust.AllowsProductDiagnostic(active, permit, scope.TargetID)
	}
	capture := func(active context.Context, test productdiagnosticgate.Scope) (productdiagnosticgate.ApprovedNode, error) {
		if !current(active, test) {
			return productdiagnosticgate.ApprovedNode{}, productdiagnosticgate.ErrUnavailable
		}
		n, err := m.profile.Capture(active, test)
		if err != nil || n.Scope != scope || !current(active, test) {
			return productdiagnosticgate.ApprovedNode{}, productdiagnosticgate.ErrUnavailable
		}
		return n, nil
	}
	lease, err := productdiagnosticgate.NewFixedFirstIOLease(true, capture, func(c context.Context, n productdiagnosticgate.ApprovedNode) bool { return current(c, n.Scope) }, m.profile.Transport)
	if err != nil {
		return
	}
	measure, err := productdiagnosticgate.NewSingleMeasurement(lease, now)
	if err != nil {
		return
	}
	provider, err := productdiagnosticgate.New(productdiagnosticgate.Options{EnableLocally: true, Current: capture,
		ConsumePresence: func(c context.Context, r productdiagnosticgate.Request) bool { return current(c, r.Scope) },
		Reserve: func(c context.Context, r productdiagnosticgate.Request, approved productdiagnosticgate.ApprovedNode) (func(), bool) {
			if !current(c, r.Scope) {
				return nil, false
			}
			return m.ledger.reserve(c, r, m.profile.Node, approved)
		}, Measure: measure, Now: now})
	if err != nil {
		return
	}
	session, err := productdiagnosticgate.NewSession(true, scope, provider, current, now)
	if err != nil || !current(ctx, scope) {
		return
	}
	if _, e := capture(ctx, scope); e != nil {
		return
	}
	liveFrame := func() bool { return current(ctx, scope) }
	if !m.profile.RequireIndependentConfirmation {
		if len(m.descriptor(gen)) > 64 {
			return
		}
		serveProductFixedDiagnosticFrames(ctx, wire, ready, session, liveFrame, "probe.start", "probe.status", m.descriptor(gen))
		return
	}
	proof, err := productdiagnosticgate.NewPresenceSession(ctx, session, ready.SessionID, login, func(active context.Context) (string, error) {
		if !current(active, scope) {
			return "", productdiagnosticgate.ErrUnavailable
		}
		return m.presence.Lookup(active, productdiagnosticgate.RegistrationIdentity{Router: m.router, Principal: principalDigest, Device: device, Generation: gen}, login)
	})
	if err != nil || !liveFrame() {
		return
	}
	serveProductFixedDiagnosticFrames(ctx, wire, ready, proof, liveFrame, "probe.prepare", "probe.start", "probe.status", m.descriptor(gen))
}
func serveProductFixedDiagnosticFrames(ctx context.Context, wire io.ReadWriter, ready Ready,
	session interface {
		Handle(context.Context, []byte) ([]byte, error)
	}, live func() bool, capabilities ...string,
) {
	if session == nil || ctx.Err() != nil || !live() {
		return
	}
	ready.Capabilities = capabilities
	if writeFrame(wire, ready) != nil {
		return
	}
	// Bounded frame count and existing connection deadline; status is never
	// allowed to dispatch an execution. A revocation discards any late result.
	for n := 0; n < 8; n++ {
		var raw jsontext.Value
		if !live() || readFrame(wire, &raw) != nil || !live() {
			return
		}
		reply, err := session.Handle(ctx, raw)
		if err != nil || ctx.Err() != nil || !live() || writeFrame(wire, jsontext.Value(reply)) != nil {
			return
		}
	}
}
