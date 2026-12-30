//go:build linux

package changeplan

import "context"

// UseProductCandidate never exposes an existing configuration secret. The
// owner may use a newly staged value only while its full graph is current.
func (s *ProductCredentialStager) UseProductCandidate(ctx context.Context, target, ref string, revision uint64, allow func(context.Context, string) bool, consume func([]byte) error) error {
	if s == nil || consume == nil {
		return ErrDenied
	}
	receipt, e := s.ResolveStagedCredential(ctx, target, ref, revision, allow)
	if e != nil || receipt.Reference != ref || receipt.Revision != revision {
		return ErrDenied
	}
	scope, ok := s.byID[target]
	if !ok {
		return ErrDenied
	}
	s.box.mu.Lock()
	defer s.box.mu.Unlock()
	return s.box.useLocked(ctx, scope.Endpoint, ref, consume)
}
