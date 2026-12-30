//go:build linux

package runtime

import (
	"context"
	"path/filepath"
	"strings"

	"wayfinder/internal/remote"
	"wayfinder/internal/remote/changeplan"
	"wayfinder/internal/remote/recoveryfactor/localprovider"
	"wayfinder/internal/remote/trustprep"
)

type productWebKeyConfig struct {
	State  string `json:"state"`
	RPID   string `json:"rpId"`
	Origin string `json:"origin"`
}

func (c *productSessionConfig) validWebKey() bool {
	w := c.WebKey
	if w == nil {
		return true
	}
	return c.Recovery == nil && c.Origin != "" && w.Origin != c.Origin && w.Origin != c.Issuer && w.Origin == "https://"+w.RPID &&
		len(w.Origin) <= 180 && ownerPairOrigin.MatchString(w.Origin) && w.RPID != "cloudflareaccess.com" &&
		!strings.HasSuffix(w.RPID, ".cloudflareaccess.com") && filepath.IsAbs(w.State) && w.State != "/" && filepath.Clean(w.State) == w.State &&
		!strings.ContainsAny(w.State, "\x00\r\n") && w.State != c.State
}

// The independent factor and the remote trust store have separate writer
// locks. The owner process can verify a preprovisioned key, never enroll one.
func (c *productSessionConfig) mountWebKey(life context.Context, opt *remote.ProductReadOptions) (func() error, error) {
	if c.WebKey == nil || !c.validWebKey() || opt == nil || opt.Recovery != nil || opt.WebKeyRecovery != nil || life.Err() != nil {
		return nil, changeplan.ErrInvalid
	}
	w := c.WebKey
	provider, err := localprovider.OpenProvisioned(life, w.State, c.State, localprovider.Profile{
		AccessIssuer: c.Issuer, RouterID: c.Router, RPID: w.RPID, Origin: w.Origin,
	})
	if err != nil {
		return nil, changeplan.ErrStore
	}
	issue := func(ctx context.Context, p trustprep.Principal, channel string) (string, error) {
		if life.Err() != nil {
			return "", changeplan.ErrOff
		}
		challenge, err := provider.Challenge(ctx, p, channel)
		if err != nil || life.Err() != nil {
			return "", changeplan.ErrDenied
		}
		return challenge, nil
	}
	verify := func(ctx context.Context, p trustprep.Principal, channel, assertion string) (remote.WebKeyRecoveryEvidence, error) {
		if life.Err() != nil {
			return remote.WebKeyRecoveryEvidence{}, changeplan.ErrOff
		}
		verified, err := provider.VerifyKey(ctx, p, channel, assertion)
		if err != nil || life.Err() != nil {
			return remote.WebKeyRecoveryEvidence{}, changeplan.ErrDenied
		}
		return remote.WebKeyRecoveryEvidence{
			Factor: remote.IndependentFactorEvidence{Channel: channel, AccessIssuer: p.Issuer, AccessSubject: p.Subject, VerifiedAt: verified.At},
			KeyID:  verified.KeyID,
		}, nil
	}
	factor, err := remote.NewProductWebKeyRecovery(true, w.Origin, c.Issuer, c.Origin, issue, verify)
	if err != nil || life.Err() != nil {
		_ = provider.Close()
		return nil, changeplan.ErrOff
	}
	opt.WebKeyRecovery = factor
	return provider.Close, nil
}
