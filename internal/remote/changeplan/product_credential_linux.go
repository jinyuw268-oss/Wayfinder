//go:build linux

package changeplan

import (
	"context"
	"slices"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

// ProductCredentialObject is the local coordinator's current view of one
// affected, independently protected object. None of these fields are taken
// from the APK. Revision must cover configuration and graph membership.
type ProductCredentialObject struct {
	TargetID  string
	Revision  uint64
	Hops      uint8
	Protected bool
}

// ProductCredentialGraph binds an opaque, locally configured endpoint to ALL
// of its current protected objects. It must read from one consistent snapshot
// of the local guard and configuration. It must never use the endpoint as a
// URL, path or shell argument, or return credentials.
type ProductCredentialGraph func(context.Context, string) ([]ProductCredentialObject, error)

type retainedProductCandidate struct {
	endpoint string
	target   string
	graph    []ProductCredentialObject
	expires  time.Time
}

// ProductCredentialStager only seals prospective credentials. It never
// activates a credential, edits a routing object, releases a guard, or reads
// a credential back. A separate maintenance coordinator must resolve the candidate,
// verify all members independently, and revalidate the same object revisions
// at apply/confirmation time. The service stays disabled unless locally
// provisioned with an explicit sharing graph and a sealed store.
// The sealed store enforces a durable vault-wide quota across time windows
// and process restarts. A full vault fails closed; reclaiming a published
// handle requires trusted local reconciliation with the transaction ledger.
type ProductCredentialStager struct {
	mu      sync.Mutex
	byID    map[string]CredentialScope
	groups  map[string][]CredentialScope
	box     *SealedCredentials
	graph   ProductCredentialGraph
	pending map[string]retainedProductCandidate
	now     func() time.Time
}

// NewProductCredentialStager does not create or mount a vault or start a
// listener. Scope must enumerate exactly all targets sharing each endpoint.
// Callers are responsible for independently provisioning that scope and the
// wrapping key. Changes to local topology require a new stager.
func NewProductCredentialStager(explicit bool, box *SealedCredentials, scope []CredentialScope, graph ProductCredentialGraph) (*ProductCredentialStager, error) {
	if !explicit || box == nil || graph == nil {
		return nil, ErrOff
	}
	if len(scope) == 0 || len(scope) > maxChanges {
		return nil, ErrInvalid
	}
	box.mu.Lock()
	ready := box.healthy()
	box.mu.Unlock()
	if !ready {
		return nil, ErrStore
	}
	stager := &ProductCredentialStager{byID: make(map[string]CredentialScope), groups: make(map[string][]CredentialScope),
		box: box, graph: graph, pending: make(map[string]retainedProductCandidate), now: time.Now}
	for _, s := range scope {
		if !ident.MatchString(s.Endpoint) || !ident.MatchString(s.TargetID) || s.Hops < 1 || s.Hops > 2 {
			return nil, ErrInvalid
		}
		if _, exists := stager.byID[s.TargetID]; exists {
			return nil, ErrInvalid
		}
		stager.byID[s.TargetID] = s
		stager.groups[s.Endpoint] = append(stager.groups[s.Endpoint], s)
	}
	for _, group := range stager.groups {
		slices.SortFunc(group, func(a, b CredentialScope) int {
			if a.TargetID < b.TargetID {
				return -1
			}
			if a.TargetID > b.TargetID {
				return 1
			}
			return 0
		})
	}
	return stager, nil
}

var _ CredentialStageBackend = (*ProductCredentialStager)(nil)

func (s *ProductCredentialStager) CredentialStagingAvailable() bool {
	if s == nil || s.box == nil || s.graph == nil {
		return false
	}
	s.box.mu.Lock()
	defer s.box.mu.Unlock()
	return s.box.healthy()
}

func (s *ProductCredentialStager) current(ctx context.Context, endpoint string, allow func(context.Context, string) bool) ([]ProductCredentialObject, error) {
	local := s.groups[endpoint]
	if len(local) == 0 || ctx.Err() != nil || allow == nil {
		return nil, ErrDenied
	}
	for _, row := range local {
		if ctx.Err() != nil || !allow(ctx, row.TargetID) {
			return nil, ErrDenied
		}
	}
	actual, err := s.graph(ctx, endpoint)
	if err != nil || len(actual) != len(local) || ctx.Err() != nil {
		return nil, ErrDenied
	}
	actual = slices.Clone(actual)
	slices.SortFunc(actual, func(a, b ProductCredentialObject) int {
		if a.TargetID < b.TargetID {
			return -1
		}
		if a.TargetID > b.TargetID {
			return 1
		}
		return 0
	})
	for i, row := range actual {
		if row.TargetID != local[i].TargetID || row.Hops != local[i].Hops || row.Revision == 0 || !row.Protected || ctx.Err() != nil || !allow(ctx, row.TargetID) {
			return nil, ErrDenied
		}
	}
	return actual, nil
}

func productReceipt(ref, target string, snapshot []ProductCredentialObject, until time.Time) CredentialCandidate {
	result := CredentialCandidate{Reference: ref, Targets: make([]string, 0, len(snapshot)), ValidUntil: until}
	for _, obj := range snapshot {
		result.Targets = append(result.Targets, obj.TargetID)
		if obj.TargetID == target {
			result.Revision = obj.Revision
		}
	}
	return result
}

// StageCredential consumes and clears raw, even on refusal. Complete scope
// and the authoritative graph are checked before and after the sealed write.
// A candidate received by a remote requester is not authority to apply it.
func (s *ProductCredentialStager) StageCredential(ctx context.Context, target string, raw []byte, allow func(context.Context, string) bool) (CredentialCandidate, error) {
	defer clear(raw)
	if s == nil || ctx.Err() != nil || len(raw) == 0 || len(raw) > maxCredential || allow == nil || !s.CredentialStagingAvailable() {
		return CredentialCandidate{}, ErrDenied
	}
	scope, ok := s.byID[target]
	if !ok {
		return CredentialCandidate{}, ErrDenied
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	for ref, candidate := range s.pending {
		if !now.Before(candidate.expires) {
			// Once returned, the opaque reference might be incorporated in
			// a durable trial. Do not delete any published ciphertext here.
			delete(s.pending, ref)
		}
	}
	if len(s.pending) >= maxChanges {
		return CredentialCandidate{}, ErrStore
	}
	before, err := s.current(ctx, scope.Endpoint, allow)
	if err != nil {
		return CredentialCandidate{}, err
	}
	ref, err := s.box.Stage(ctx, scope.Endpoint, raw)
	if err != nil {
		return CredentialCandidate{}, ErrStore
	}
	after, err := s.current(ctx, scope.Endpoint, allow)
	until := now.Add(PreviewLifetime)
	expired := !s.now().Before(until)
	if err != nil || ctx.Err() != nil || expired || !slices.Equal(before, after) {
		if s.box.discardUnpublishedCandidate(ref) != nil {
			return CredentialCandidate{}, ErrStore
		}
		if err != nil || ctx.Err() != nil || expired {
			return CredentialCandidate{}, ErrDenied
		}
		return CredentialCandidate{}, ErrConflict
	}
	s.pending[ref] = retainedProductCandidate{scope.Endpoint, target, before, until}
	return productReceipt(ref, target, before, until), nil
}

// ResolveStagedCredential supplies only current opaque candidate metadata
// to a trusted maintenance planner. Expired or unknown handles (including handles
// from a previous process) and changed or partially allowed graphs fail
// closed. This lookup does not extend the lifetime or supply plaintext.
func (s *ProductCredentialStager) ResolveStagedCredential(ctx context.Context, target, reference string, expectedRevision uint64, allow func(context.Context, string) bool) (CredentialCandidate, error) {
	if s == nil || !refCredential.MatchString(reference) || expectedRevision == 0 || !s.CredentialStagingAvailable() {
		return CredentialCandidate{}, ErrDenied
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.pending[reference]
	if !ok || c.target != target || !s.now().Before(c.expires) {
		return CredentialCandidate{}, ErrDenied
	}
	fresh, err := s.current(ctx, c.endpoint, allow)
	if err != nil {
		return CredentialCandidate{}, err
	}
	if ctx.Err() != nil || !s.now().Before(c.expires) {
		return CredentialCandidate{}, ErrDenied
	}
	result := productReceipt(reference, target, fresh, c.expires)
	if !slices.Equal(fresh, c.graph) || result.Revision != expectedRevision {
		return CredentialCandidate{}, ErrConflict
	}
	return result, nil
}

// This can only be called before any receipt for this freshly minted ref is
// returned. Never delete an active, expired-but-published, or external ref.
func (c *SealedCredentials) discardUnpublishedCandidate(ref string) error {
	if !refCredential.MatchString(ref) {
		return ErrStore
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.healthy() || unix.Unlinkat(int(c.dir.Fd()), "secret-"+ref, 0) != nil || c.dir.Sync() != nil {
		return ErrStore
	}
	return nil
}
