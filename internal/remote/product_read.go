package remote

import (
	"context"
	"crypto/tls"
	"errors"
	"strings"

	"wayfinder/internal/remote/productwrite"
	"wayfinder/internal/remote/readpreview"
	"wayfinder/internal/remote/trustprep"
)

const productProtocolPrefix = "wayfinder-product-"

// ProductReadOptions attaches a locally selected settings projection and local
// authority to the negotiated product protocol. Strict writes require
// the separate opt-in and the exact already-open local authority below.
type ProductReadOptions struct {
	Explicit            bool
	Trust               *trustprep.Store
	Source              *readpreview.SettingsSource
	Replacement         bool
	Recovery            VerifyIndependentFactor
	WebKeyRecovery      *ProductWebKeyRecovery
	Observations        *IsolatedReadObservations
	StrictPreview       *ScopedProductStrictPreview
	StrictWriteExplicit bool
	StrictWrite         *productwrite.Service
	FixedDiagnostic     *ProductFixedDiagnosticMount
	Details             ProductSnapshotReader
	PanelResponding     func(context.Context) bool
}

// NewProductReadServer never chooses a domain, a key, a trust store or an
// address for the owner. Pairing and every scoped read still require the same
// Access assertion, pinned inner TLS, device proof and fresh local authority.
func NewProductReadServer(access AssertionVerifier, identity tls.Certificate, router string, opt ProductReadOptions) (*Server, error) {
	if !opt.Explicit || access == nil || len(identity.Certificate) != 1 || identity.PrivateKey == nil ||
		!ident.MatchString(router) || opt.Trust == nil || opt.Source == nil {
		return nil, errors.New("product remote service requires a provisioned local authority and explicit read source")
	}
	if opt.Recovery != nil && opt.WebKeyRecovery != nil {
		return nil, errors.New("choose exactly one independent recovery mode")
	}
	if opt.StrictWriteExplicit != (opt.StrictWrite != nil) ||
		opt.StrictWrite != nil && !opt.StrictWrite.OwnsAuthority(router, opt.Trust) {
		return nil, errors.New("strict write requires an explicit live local backend with the same authority")
	}
	if opt.FixedDiagnostic != nil && !opt.FixedDiagnostic.owns(router, opt.Trust) {
		return nil, errors.New("fixed diagnostics requires an independent exact local authority")
	}
	s := newServer(access, identity, router)
	if e := s.EnableIsolatedPairing(true, opt.Trust); e != nil {
		return nil, e
	}
	if e := s.EnableIsolatedRead(true, opt.Trust, opt.Source); e != nil {
		return nil, e
	}
	if e := s.EnableIsolatedReadEvents(true); e != nil {
		return nil, e
	}
	if opt.Observations != nil {
		if e := s.EnableIsolatedLocalReadObservations(true, opt.Observations); e != nil {
			return nil, e
		}
	}
	if opt.Replacement {
		if e := s.EnableIsolatedReplacement(true, opt.Trust); e != nil {
			return nil, e
		}
	}
	if opt.Recovery != nil {
		if e := s.EnableIsolatedEmergencyRecovery(true, opt.Trust, opt.Recovery); e != nil {
			return nil, e
		}
	} else if opt.WebKeyRecovery != nil {
		if !opt.WebKeyRecovery.valid() {
			return nil, errors.New("independent web key recovery is unavailable")
		}
		if e := s.enableEmergencyRecovery(true, opt.Trust, nil, opt.WebKeyRecovery); e != nil {
			return nil, e
		}
	}
	s.product = true
	s.read.product = true
	s.read.replacement = opt.Replacement
	s.read.preview = opt.StrictPreview
	s.read.writer = opt.StrictWrite
	s.read.details = opt.Details
	s.read.panelResponding = opt.PanelResponding
	s.strictWrite = opt.StrictWrite
	s.fixedDiagnostic = opt.FixedDiagnostic
	return s, nil
}

func appProtocolOffer(offers []string) (base, wire string, accepted bool) {
	if len(offers) != 1 || offers[0] == "" {
		return "", "", false
	}
	name, ok := strings.CutPrefix(offers[0], productProtocolPrefix)
	if !ok {
		return "", "", false
	}
	original := "wayfinder-" + name
	switch original {
	case PairSubprotocol, ReadSubprotocol, EventsSubprotocol, ReplaceNewSubprotocol, ReplaceOldSubprotocol, RecoverySubprotocol,
		ProductStrictPreviewSubprotocol, ProductStrictWriteSubprotocol, ProductWebKeyRecoverySubprotocol, ProductFixedDiagnosticSubprotocol, ProductDeviceSubprotocol:
		return original, offers[0], true
	}
	return "", "", false
}
