package domainpolicy

import (
	"errors"
	"math"
	"slices"
)

// LocalCheckpointSchema versions the detached local review data. No file
// reader, store, approval service, installer or DNS runtime is owned here.
const LocalCheckpointSchema uint8 = 1

var (
	ErrInvalidCheckpoint = errors.New("invalid local domain policy checkpoint")
	ErrStaleCheckpoint   = errors.New("domain policy review no longer matches its base")
	ErrNoPreviousPolicy  = errors.New("no previous domain policy to review")
	ErrRevisionLimit     = errors.New("domain policy revision limit reached")
)

// LocalScope is an opaque process-owned target binding for this review. Any
// eventual caller must get it from trusted local selection, not edited JSON.
// Neither an identifier nor a version hash is proof of the owner's approval.
type LocalScope [16]byte

type VersionedLocalRules struct {
	Version string
	Config  Config
}

type LocalCheckpoint struct {
	Schema   uint8
	Scope    LocalScope
	Revision uint64
	Current  VersionedLocalRules
	Previous *VersionedLocalRules
}

// ReviewAnchor pins the exact existing local versions, including the rollback
// target, for one proposed edit. It is only a compare value, not authorization.
type ReviewAnchor struct {
	Scope                        LocalScope
	Revision                     uint64
	CurrentVersion, PriorVersion string
}

func NewLocalCheckpoint(scope LocalScope) (LocalCheckpoint, error) {
	if scope == (LocalScope{}) {
		return LocalCheckpoint{}, ErrInvalidCheckpoint
	}
	return LocalCheckpoint{Schema: LocalCheckpointSchema, Scope: scope}, nil
}

// PrepareLocalChange constructs an independent proposal only. It never
// enrolls a device, commits a checkpoint, or touches a settings/data plane.
func PrepareLocalChange(input LocalCheckpoint, base ReviewAnchor, requested Config) (LocalCheckpoint, error) {
	current, _, err := inspectLocalCheckpoint(input, base)
	if err != nil {
		return LocalCheckpoint{}, err
	}
	if input.Revision == math.MaxUint64 {
		return LocalCheckpoint{}, ErrRevisionLimit
	}
	next, err := normalizedLocalRules(requested)
	if err != nil {
		return LocalCheckpoint{}, err
	}
	return localProposal(input.Scope, input.Revision, next, current), nil
}

// PrepareLocalRollback produces a new revision proposal whose current rules
// are exactly the prior validated set. It never decrements/reuses a revision.
func PrepareLocalRollback(input LocalCheckpoint, base ReviewAnchor) (LocalCheckpoint, error) {
	current, previous, err := inspectLocalCheckpoint(input, base)
	if err != nil {
		return LocalCheckpoint{}, err
	}
	if previous == nil {
		return LocalCheckpoint{}, ErrNoPreviousPolicy
	}
	if input.Revision == math.MaxUint64 {
		return LocalCheckpoint{}, ErrRevisionLimit
	}
	return localProposal(input.Scope, input.Revision, *previous, current), nil
}

func localProposal(scope LocalScope, rev uint64, next, previous VersionedLocalRules) LocalCheckpoint {
	return LocalCheckpoint{Schema: LocalCheckpointSchema, Scope: scope, Revision: rev + 1, Current: next, Previous: &previous}
}

// Anchor returns the compare value only after checking both normalized rule
// versions. The caller must still compare to its real current local state.
func (c LocalCheckpoint) Anchor() (ReviewAnchor, error) {
	b := ReviewAnchor{Scope: c.Scope, Revision: c.Revision, CurrentVersion: c.Current.Version}
	if c.Previous != nil {
		b.PriorVersion = c.Previous.Version
	}
	_, _, err := inspectLocalCheckpoint(c, b)
	if err != nil {
		return ReviewAnchor{}, err
	}
	return b, nil
}

func inspectLocalCheckpoint(c LocalCheckpoint, a ReviewAnchor) (VersionedLocalRules, *VersionedLocalRules, error) {
	bad := func() (VersionedLocalRules, *VersionedLocalRules, error) {
		return VersionedLocalRules{}, nil, ErrInvalidCheckpoint
	}
	if c.Schema != LocalCheckpointSchema || c.Scope == (LocalScope{}) ||
		(c.Revision == 0 && (c.Previous != nil || c.Current.Version != "")) ||
		(c.Revision > 0 && c.Previous == nil) {
		return bad()
	}
	current, err := checkedLocalRules(c.Current)
	if err != nil {
		return bad()
	}
	var previous *VersionedLocalRules
	var priorVersion string
	if c.Previous != nil {
		p, err := checkedLocalRules(*c.Previous)
		if err != nil {
			return bad()
		}
		previous, priorVersion = &p, p.Version
	}
	if a.Scope != c.Scope || a.Revision != c.Revision || a.CurrentVersion != current.Version || a.PriorVersion != priorVersion {
		return VersionedLocalRules{}, nil, ErrStaleCheckpoint
	}
	return current, previous, nil
}

func checkedLocalRules(source VersionedLocalRules) (VersionedLocalRules, error) {
	n, err := normalizedLocalRules(source.Config)
	if err != nil || n.Version != source.Version || n.Config.Enabled != source.Config.Enabled ||
		!slices.Equal(n.Config.Rules, source.Config.Rules) || !slices.Equal(n.Config.Exceptions, source.Config.Exceptions) {
		return VersionedLocalRules{}, ErrInvalidCheckpoint
	}
	return n, nil
}

func normalizedLocalRules(source Config) (VersionedLocalRules, error) {
	p, err := Compile(source)
	if err != nil {
		return VersionedLocalRules{}, err
	}
	if p.LocalVersion() == "" {
		return VersionedLocalRules{}, nil // Empty rules are operationally off.
	}
	r := slices.Clone(source.Rules)
	for i := range r {
		r[i].Name, _ = canonicalName(r[i].Name) // Compile already verified input.
	}
	slices.SortFunc(r, func(a, b Rule) int {
		if a.Name < b.Name {
			return -1
		}
		if a.Name > b.Name {
			return 1
		}
		return int(a.Scope) - int(b.Scope)
	})
	exceptions := slices.Clone(source.Exceptions)
	for i := range exceptions {
		exceptions[i], _ = canonicalName(exceptions[i])
	}
	slices.Sort(exceptions)
	return VersionedLocalRules{
		Version: p.LocalVersion(), Config: Config{Enabled: true, Rules: r, Exceptions: exceptions},
	}, nil
}
