package trustprep

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strconv"
)

// ProductReceiptPrincipal derives an opaque read-only association from the
// current locally registered device and its exact authorization generation.
// No permit is minted, presence is not recorded, and no secret is exported.
func (s *Store) ProductReceiptPrincipal(ctx context.Context, router, id string, p Principal, generation uint64) (string, error) {
	if s == nil || ctx == nil || ctx.Err() != nil || !idPattern.MatchString(router) ||
		!digestPattern.MatchString(id) || generation == 0 {
		return "", ErrDenied
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now().UTC()
	if ctx.Err() != nil || !s.active(now) || !validPrincipal(p, now) {
		return "", ErrDenied
	}
	d, ok := s.data.Devices[id]
	if !ok || d.Revoked || d.Issuer != p.Issuer || d.Subject != p.Subject || d.Generation != generation ||
		d.PublicKey == "" || !idPattern.MatchString(s.data.Identity) {
		return "", ErrDenied
	}
	body := scopedBytes("wayfinder-product-strict-read-receipt-owner-v1", s.data.Identity,
		router, p.Issuer, p.Subject, id, strconv.FormatUint(generation, 10))
	digest := sha256.Sum256(body)
	return hex.EncodeToString(digest[:]), nil
}
