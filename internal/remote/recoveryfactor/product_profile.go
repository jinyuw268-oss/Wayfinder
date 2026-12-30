package recoveryfactor

import (
	"context"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"wayfinder/internal/remote/trustprep"
)

var productAccessIssuer = regexp.MustCompile("^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\\.cloudflareaccess\\.com$")

// ProductRecoveryProfile is locally provisioned, never parsed from an APK
// request. Factor public keys must belong to a separately operated signer
// capable of user-presence verification. This type deliberately takes no
// private key, provider credentials, issuer URL to contact, or Access JWT.
// Product Access uses RS256; the independent pin accepts only Ed25519.
type ProductRecoveryProfile struct {
	AccessIssuer    string
	FactorIssuerID  string
	FactorPublicKey string
	RouterID        string
}

// ProductRecoveryVerifier adds the configured primary issuer boundary to the
// locally pinned independent signature, which still binds the exact principal,
// fresh inner TLS challenge and one-use nonce. This is not an IdP and cannot
// assert that an operator picked a truly independent factor.
type ProductRecoveryVerifier struct {
	issuer string
	pin    *Verifier
}

func NewProductRecoveryVerifier(explicit bool, profile ProductRecoveryProfile) (*ProductRecoveryVerifier, error) {
	host, ok := strings.CutPrefix(profile.AccessIssuer, "https://")
	if !explicit || !ok || !productAccessIssuer.MatchString(host) {
		return nil, trustprep.ErrDenied
	}
	// Do not accept a configuration that directly reuses the Access team's
	// identifier. External provisioning must separately verify ownership
	// and independent factor enrollment; a different label alone is not MFA.
	team := strings.TrimSuffix(host, ".cloudflareaccess.com")
	if profile.FactorIssuerID == team {
		return nil, trustprep.ErrDenied
	}
	pin, err := NewPinned(true, profile.FactorIssuerID, profile.RouterID, profile.FactorPublicKey)
	if err != nil {
		return nil, trustprep.ErrDenied
	}
	return &ProductRecoveryVerifier{profile.AccessIssuer, pin}, nil
}

func (v *ProductRecoveryVerifier) Verify(ctx context.Context, p trustprep.Principal, channel, assertion string) (time.Time, error) {
	if v == nil || v.pin == nil || p.Issuer != v.issuer || ctx.Err() != nil ||
		len(p.Subject) == 0 || len(p.Subject) > 256 || !utf8.ValidString(p.Subject) ||
		strings.TrimSpace(p.Subject) != p.Subject || strings.ContainsFunc(p.Subject, unicode.IsControl) {
		return time.Time{}, trustprep.ErrDenied
	}
	return v.pin.Verify(ctx, p, channel, assertion)
}
