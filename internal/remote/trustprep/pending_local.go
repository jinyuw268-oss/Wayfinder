package trustprep

import (
	"context"
	"slices"
	"strings"
	"time"
)

// This local-only view contains no raw invitations, device key material,
// OAuth tokens, recovery secrets, or arbitrary user-supplied request details.
type PendingPair struct {
	RemoteApproval bool `json:"RemoteApproval,omitempty"`
	Reference      string
	Fingerprint    string
	Alias          string
	Scope          []string
	Code           string
	ExpiresAt      time.Time
}

func (a *Admin) PendingPairs(ctx context.Context) ([]PendingPair, error) {
	if !a.confirmed(ctx, "pair-pending") {
		return nil, ErrDenied
	}
	s := a.store
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.intact() {
		return nil, ErrUnsafe
	}
	now := s.now().UTC()
	if !s.active(now) {
		return nil, ErrDenied
	}
	result := make([]PendingPair, 0)
	for ref, invite := range s.data.Invites {
		if invite.Proved && invite.Claim.Until.After(now) {
			item := PendingPair{Reference: ref, Fingerprint: invite.Device.ID, Alias: invite.Device.Alias,
				Scope: slices.Clone(invite.Scope), ExpiresAt: invite.Claim.Until, RemoteApproval: invite.Sponsor != nil}
			if !item.RemoteApproval {
				item.Code = invite.Claim.ConfirmationCode()
			}
			result = append(result, item)
		}
	}
	slices.SortFunc(result, func(a, b PendingPair) int { return strings.Compare(a.Reference, b.Reference) })
	return result, nil
}
