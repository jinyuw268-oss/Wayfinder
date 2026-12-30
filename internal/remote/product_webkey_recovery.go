package remote

import (
	"context"
	"encoding/base64"
	"errors"
	"net/url"
	"regexp"
	"strings"
	"time"

	"wayfinder/internal/remote/trustprep"
)

const ProductWebKeyRecoverySubprotocol = "wayfinder-recovery-webkey-v1.1"

var productRecoveryDNS = regexp.MustCompile(`^(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z][a-z0-9-]{0,61}[a-z0-9]$`)
var errProductWebKeyRecovery = errors.New("independent web key recovery is unavailable")

// ProductWebKeyRecovery enables an exact owner-provisioned independent RP;
// this session never creates a signer, opens a browser or forwards credentials.
type WebKeyRecoveryEvidence struct {
	Factor IndependentFactorEvidence
	KeyID  string
}

// VerifyWebKeyFactor returns a canonical public-key fingerprint from an
// actual verified WebAuthn credential, never a client-supplied identifier.
type VerifyWebKeyFactor func(context.Context, trustprep.Principal, string, string) (WebKeyRecoveryEvidence, error)

type ProductWebKeyRecovery struct {
	origin string
	issue  func(context.Context, trustprep.Principal, string) (string, error)
	verify VerifyWebKeyFactor
}

func NewProductWebKeyRecovery(explicit bool, origin, issuer, productOrigin string,
	issue func(context.Context, trustprep.Principal, string) (string, error),
	verify VerifyWebKeyFactor,
) (*ProductWebKeyRecovery, error) {
	u, err := url.Parse(origin)
	if !explicit || err != nil || u.Scheme != "https" || u.User != nil || u.Host != u.Hostname() ||
		!productRecoveryDNS.MatchString(u.Host) || origin != "https://"+u.Host || len(origin) > 180 ||
		origin == issuer || origin == productOrigin || strings.HasSuffix(u.Host, ".cloudflareaccess.com") ||
		issuer == "" || productOrigin == "" || issue == nil || verify == nil {
		return nil, errProductWebKeyRecovery
	}
	return &ProductWebKeyRecovery{origin: origin, issue: issue, verify: verify}, nil
}

func (r *ProductWebKeyRecovery) valid() bool {
	return r != nil && r.origin != "" && r.issue != nil && r.verify != nil
}

func (r *ProductWebKeyRecovery) offer(ctx context.Context, p trustprep.Principal, base factorChallenge,
	until time.Time,
) (factorChallenge, error) {
	if !r.valid() || ctx.Err() != nil || !hexHash.MatchString(base.Channel) || p.Issuer == "" || p.Subject == "" {
		return factorChallenge{}, errProductWebKeyRecovery
	}
	raw, err := r.issue(ctx, p, base.Channel)
	value, e := base64.RawURLEncoding.Strict().DecodeString(raw)
	if err != nil || e != nil || len(value) != 32 || ctx.Err() != nil {
		return factorChallenge{}, errProductWebKeyRecovery
	}
	base.ExpiresAt, base.WebKeyOrigin, base.WebKeyChallenge = timeField(until), r.origin, raw
	return base, nil
}
