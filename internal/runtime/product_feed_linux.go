//go:build linux

package runtime

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"wayfinder/internal/model"
	"wayfinder/internal/ports"
	"wayfinder/internal/remote"
	"wayfinder/internal/remote/changeplan"
	"wayfinder/internal/remote/feedpreview"
	"wayfinder/internal/remote/readpreview"
	"wayfinder/internal/settings"
	"wayfinder/internal/subscription"
)

type productFeedSource struct {
	Target     string            `json:"target"`
	SourceFile string            `json:"sourceFile"`
	Host       string            `json:"host"`
	Name       string            `json:"name"`
	Parameter  string            `json:"credentialParameter,omitempty"`
	Guard      *productFeedGuard `json:"guardedExit,omitempty"`
	pin        *feedSourcePin
	local      string
	check      *feedpreview.ApprovedFeed
}
type pendingFeed struct {
	candidate   changeplan.FeedRefreshCandidate
	target      string
	delta       subscription.ProductFeedDelta
	actor       changeplan.Actor
	create      bool
	data        []byte
	replacement []byte
	sourceHash  [32]byte
	impact      []remote.ProductFeedImpact
	affected    []remote.ProductFeedImpact
}
type productFeedBackend struct {
	mu         sync.Mutex
	sources    map[string]productFeedSource
	store      settings.Store
	nodes      ports.NodeSource
	entries    map[string]pendingFeed
	complete   map[string][32]byte
	rotated    map[string][32]byte
	closed     bool
	history    map[string][]remote.ProductFeedEvent
	historyDir *os.File
	scopes     map[string][]remote.ProductFeedImpact
	reads      []readpreview.ApprovedObject
}

func newFeedBackend(ctx context.Context, h *ports.Hub, list []productFeedSource, refs map[string]string) (*productFeedBackend, error) {
	store, e := ports.Lookup[settings.Store](h)
	if e != nil || len(list) > 8 {
		return nil, changeplan.ErrInvalid
	}
	nodes, e := ports.Lookup[ports.NodeSource](h)
	if e != nil {
		return nil, e
	}
	b := &productFeedBackend{store: store, nodes: nodes, sources: map[string]productFeedSource{}, entries: map[string]pendingFeed{}, complete: map[string][32]byte{}}
	b.rotated = map[string][32]byte{}
	b.scopes = map[string][]remote.ProductFeedImpact{}
	b.history = map[string][]remote.ProductFeedEvent{}
	for _, s := range list {
		s.local = refs[s.Target]
		if !strictWriteOpaque.MatchString(s.local) || !productMemberLabel.MatchString(s.Name) || !filepath.IsAbs(s.SourceFile) || b.sources[s.Target].Target != "" || ctx.Err() != nil {
			return nil, changeplan.ErrInvalid
		}
		if s.Parameter != "" && !strictWriteOpaque.MatchString(s.Parameter) {
			return nil, changeplan.ErrInvalid
		}
		for _, prior := range b.sources {
			if prior.SourceFile == s.SourceFile {
				return nil, changeplan.ErrInvalid
			}
		}
		b.sources[s.Target] = s
	}
	return b, nil
}

// Opening source files is only needed to start new refreshes. Recovery
// uses the approved local mapping and must not wait on source credentials.
func (b *productFeedBackend) loadSources() error {
	for id, s := range b.sources {
		raw, e := readRemoteOwnerFile(s.SourceFile)
		if e != nil {
			return changeplan.ErrStore
		}
		s.pin = &feedSourcePin{hash: sha256.Sum256(raw)}
		var key [32]byte
		rand.Read(key[:])
		s.check, e = feedpreview.NewApprovedFeed(true, s.Target, strings.TrimSpace(string(raw)), []string{s.Host}, key[:])
		clear(raw)
		clear(key[:])
		if e != nil {
			return changeplan.ErrDenied
		}
		b.sources[id] = s
	}
	return nil
}
func (b *productFeedBackend) Close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.closed = true
	if b.historyDir != nil {
		_ = b.historyDir.Close()
		b.historyDir = nil
	}
	for ref, r := range b.entries {
		clear(r.data)
		clear(r.replacement)
		delete(b.entries, ref)
	}
}

func (s productFeedSource) latest() (string, error) {
	if s.pin == nil {
		return "", changeplan.ErrUnavailable
	}
	s.pin.mu.Lock()
	defer s.pin.mu.Unlock()
	raw, e := readRemoteOwnerFile(s.SourceFile)
	defer clear(raw)
	if e != nil || sha256.Sum256(raw) != s.pin.hash {
		return "", changeplan.ErrConflict
	}
	return strings.TrimSpace(string(raw)), nil
}
func (s productFeedSource) subscription(doc *settings.Document) (model.Subscription, bool, error) {
	for _, sub := range doc.Subscriptions {
		if sub.ID != s.local {
			if sub.Name == s.Name {
				return sub, false, changeplan.ErrConflict
			}
			continue
		}
		if sub.Name != s.Name || !sub.Enabled || sub.Source != model.SourceInline || sub.Inline == "" || sub.Include != "" || sub.Exclude != "" || len(sub.DisabledNodes) > 0 || sub.AutoUpdate.Enabled {
			return sub, false, changeplan.ErrDenied
		}
		return sub, false, nil
	}
	return model.Subscription{ID: s.local, Name: s.Name, Source: model.SourceInline, Enabled: true, NamePrefix: true, VerifyTLS: true}, true, nil
}

func (b *productFeedBackend) StageApprovedFeed(ctx context.Context, target string, allow func(context.Context, string) bool) (changeplan.FeedRefreshCandidate, error) {
	return b.stage(ctx, target, nil, allow)
}
func (b *productFeedBackend) stage(ctx context.Context, target string, secret []byte, allow func(context.Context, string) bool) (changeplan.FeedRefreshCandidate, error) {
	var out changeplan.FeedRefreshCandidate
	s, ok := b.sources[target]
	actor, auth := remote.ProductActor(ctx)
	if !ok || s.check == nil || !auth || allow == nil || !allow(ctx, target) {
		return out, changeplan.ErrDenied
	}
	doc, e := b.store.Load(ctx)
	if e != nil || doc == nil || doc.Revision <= 0 {
		return out, changeplan.ErrUnavailable
	}
	sub, create, e := s.subscription(doc)
	if e != nil {
		return out, e
	}
	source, e := s.latest()
	if e != nil || !allow(ctx, target) {
		return out, changeplan.ErrDenied
	}
	sourceHash := sha256.Sum256([]byte(source))
	if secret != nil {
		if create {
			return out, changeplan.ErrDenied
		}
		source, e = rotatedSource(source, s.Parameter, secret)
		if e != nil {
			return out, e
		}
	}
	candidate, e := feedpreview.FetchLab(ctx, true, source, []string{s.Host}, nil)
	if e != nil {
		return out, changeplan.ErrUnavailable
	}
	var staged pendingFeed
	staged.sourceHash = sourceHash
	e = candidate.WithBytes(func(data []byte) error {
		if !allow(ctx, target) || !utf8.Valid(data) {
			return changeplan.ErrDenied
		}
		if _, e := s.check.Inventory(ctx, data); e != nil {
			return changeplan.ErrEvidence
		}
		old := sub
		if create {
			old = model.Subscription{}
		}
		sub.Inline = string(data)
		var observe func(string, string)
		if secret == nil && len(b.reads) != 0 {
			observe = func(kind, id string) {
				if item, ok := b.approvedFeedConsumer(kind, id); ok {
					staged.affected = append(staged.affected, item)
				}
			}
		}
		d, e := subscription.ProductCompareWithReferences(ctx, doc, old, sub, observe)
		if e != nil {
			return changeplan.ErrEvidence
		}
		if secret != nil {
			if d.Added != 0 || d.Removed != 0 || d.Changed != 0 || d.Reordered != 0 {
				return changeplan.ErrEvidence
			}
			staged.replacement = []byte(source)
		}
		staged.delta = d
		staged.data = append([]byte(nil), data...)
		return nil
	})
	if e != nil {
		return out, e
	}
	keep := false
	defer func() {
		if !keep {
			clear(staged.data)
			clear(staged.replacement)
		}
	}()
	if value, e := s.latest(); e != nil || sha256.Sum256([]byte(value)) != sourceHash {
		return out, changeplan.ErrConflict
	}
	latest, e := b.store.Load(ctx)
	if e != nil || latest == nil || latest.Revision != doc.Revision || !allow(ctx, target) {
		return out, changeplan.ErrConflict
	}
	var token [32]byte
	rand.Read(token[:])
	now := time.Now().UTC()
	out = changeplan.FeedRefreshCandidate{Reference: hex.EncodeToString(token[:]), Targets: []string{target}, Revision: uint64(doc.Revision), ObservedAt: now, Added: staged.delta.Added}
	if !create {
		if list, e := subscription.ProductReadStatus(ctx); e == nil {
			for _, v := range list {
				if v.ID == s.local && v.Status.UpdatedAt != nil && v.Status.UpdatedAt.Before(now) {
					out.LastSuccess = v.Status.UpdatedAt.UTC()
				}
			}
		}
	}
	staged.actor, staged.create, staged.candidate, staged.target = actor, create, out, target
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || len(b.entries) >= 8 || !allow(ctx, target) {
		return changeplan.FeedRefreshCandidate{}, changeplan.ErrUnavailable
	}
	b.entries[out.Reference] = staged
	keep = true
	time.AfterFunc(changeplan.PreviewLifetime, func() { b.drop(out.Reference) })
	return out, nil
}

func (o *productOperations) ProductFeedDiff(ctx context.Context, ref string) (remote.ProductFeedDifference, bool) {
	a, ok := remote.ProductActor(ctx)
	b := o.feeds
	if !ok || b == nil {
		return remote.ProductFeedDifference{}, false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	t, ok := b.entries[ref]
	if !ok || a != t.actor || b.closed || ctx.Err() != nil {
		return remote.ProductFeedDifference{}, false
	}
	d := t.delta
	mode := "localOnly"
	if d.Referenced == 0 && !d.RemovedActive {
		mode = "catalog"
	} else if len(t.impact) > 0 {
		mode = "guarded"
	}
	return remote.ProductFeedDifference{DynamicGroups: d.DynamicGroups, Removed: d.Removed, Changed: d.Changed, Reordered: d.Reordered, Referenced: d.Referenced, RemovedActive: d.RemovedActive, Site: d.SiteRoutingChanged, Application: mode, Impact: slices.Clone(t.impact)}, true
}

// ProductFeedImpacts supplies only aliases currently present in the local
// allowlist. The channel checks the live phone read scope before emission.
func (o *productOperations) ProductFeedImpacts(ctx context.Context, ref string) ([]remote.ProductFeedImpact, bool) {
	a, ok := remote.ProductActor(ctx)
	b := o.feeds
	if !ok || b == nil {
		return nil, false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	t, ok := b.entries[ref]
	age := time.Since(t.candidate.ObservedAt)
	if !ok || a != t.actor || b.closed || ctx.Err() != nil || t.replacement != nil ||
		age < 0 || age >= changeplan.PreviewLifetime {
		return nil, false
	}
	return slices.Clone(t.affected), true
}

func (b *productFeedBackend) drop(ref string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	clear(b.entries[ref].data)
	clear(b.entries[ref].replacement)
	delete(b.entries, ref)
}

func (b *productFeedBackend) candidate(ctx context.Context, in changeplan.Intent, protected bool) (pendingFeed, model.Subscription, error) {
	var sub model.Subscription
	a, auth := remote.ProductActor(ctx)
	s, ok := b.sources[in.TargetID]
	r, exists := b.entries[in.CandidateID]
	if !ok || !exists || b.closed || !auth || r.actor != a || in.Kind != changeplan.RefreshApprovedFeed || in.ExpectedRevision != r.candidate.Revision ||
		r.target != in.TargetID || time.Since(r.candidate.ObservedAt) < 0 || time.Since(r.candidate.ObservedAt) >= changeplan.PreviewLifetime {
		return r, sub, changeplan.ErrDenied
	}
	if value, e := s.latest(); e != nil || sha256.Sum256([]byte(value)) != r.sourceHash {
		return r, sub, changeplan.ErrConflict
	}
	doc, e := b.store.Load(ctx)
	if e != nil || doc == nil || uint64(doc.Revision) != in.ExpectedRevision {
		return r, sub, changeplan.ErrConflict
	}
	sub, create, e := s.subscription(doc)
	if e != nil || create != r.create {
		return r, sub, changeplan.ErrConflict
	}
	old := sub
	if create {
		old = model.Subscription{}
	}
	sub.Inline = string(r.data)
	delta, e := subscription.ProductCompare(ctx, doc, old, sub)
	if e != nil || delta != r.delta || delta.RemovedActive || protected != (len(r.impact) > 0) || protected != (delta.Referenced != 0) || protected && (r.create || r.replacement != nil || !rotationOnly(delta, len(r.impact))) {
		return r, sub, changeplan.ErrEvidence
	}
	if r.replacement != nil && (create || delta.Added != 0 || delta.Removed != 0 || delta.Changed != 0 || delta.Reordered != 0) {
		return r, sub, changeplan.ErrEvidence
	}
	return r, sub, nil
}

func (b *productFeedBackend) Resolve(ctx context.Context, in changeplan.Intent) ([]changeplan.Change, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	r, _, e := b.candidate(ctx, in, false)
	if e != nil {
		return nil, e
	}
	prev := "installed"
	if r.create {
		prev = "unconfigured"
	}
	if r.replacement != nil {
		prev = "credential"
	} else if r.delta.SiteRoutingChanged {
		// Include the future routing effect in the signed maintenance change.
		prev += "_siteRoutes"
	}
	return []changeplan.Change{{ObjectID: in.TargetID, Revision: in.ExpectedRevision, Previous: prev, Next: in.CandidateID}}, nil
}
func (b *productFeedBackend) StillCurrent(ctx context.Context, p changeplan.Plan) error {
	rows, e := b.Resolve(ctx, p.Intent)
	if e != nil || len(p.Changes) != 1 || rows[0] != p.Changes[0] {
		return changeplan.ErrConflict
	}
	return nil
}
func (b *productFeedBackend) BlockProtected(context.Context, changeplan.Plan) error {
	return changeplan.ErrDenied
}
func (b *productFeedBackend) CloseOldFlows(context.Context, changeplan.Plan) error {
	return changeplan.ErrDenied
}
func (b *productFeedBackend) VerifyCandidate(ctx context.Context, p changeplan.Plan) (changeplan.Evidence, error) {
	e := b.StillCurrent(ctx, p)
	return changeplan.Evidence{IdentityVerified: e == nil}, e
}
func (b *productFeedBackend) VerifyTrial(ctx context.Context, p changeplan.Plan) (changeplan.Evidence, error) {
	return b.VerifyCandidate(ctx, p)
}
func (b *productFeedBackend) ApplyOwned(ctx context.Context, p changeplan.Plan) error {
	return b.StillCurrent(ctx, p)
}
func (b *productFeedBackend) FinalizeOwned(ctx context.Context, p changeplan.Plan) error {
	return b.StillCurrent(ctx, p)
}
func (b *productFeedBackend) RestoreOwned(ctx context.Context, p changeplan.Plan) error {
	b.drop(p.Intent.CandidateID)
	doc, e := b.store.Load(ctx)
	if e != nil || doc == nil || uint64(doc.Revision) != p.Intent.ExpectedRevision {
		return changeplan.ErrLocal
	}
	return nil
}
func (b *productFeedBackend) AfterDurableCommit(ctx context.Context, p changeplan.Plan) error {
	if b.CommitEffective(ctx, p) {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	r, sub, e := b.candidate(ctx, p.Intent, false)
	if e != nil {
		return e
	}
	if r.replacement != nil {
		s := b.sources[p.Intent.TargetID]
		if e := s.publishCredential(ctx, r.sourceHash, r.replacement); e != nil {
			return e
		}
		if len(b.rotated) > 128 {
			clear(b.rotated)
		}
		b.rotated[p.ID] = sha256.Sum256(r.replacement)
		clear(r.data)
		clear(r.replacement)
		delete(b.entries, p.Intent.CandidateID)
		return nil
	}
	_, e = subscription.ProductPublish(ctx, b.nodes, int64(p.Intent.ExpectedRevision), sub, r.create, r.candidate.ObservedAt)
	if e != nil {
		return changeplan.ErrLocal
	}
	if len(b.complete) > 128 {
		clear(b.complete)
	}
	b.complete[p.ID] = sha256.Sum256(r.data)
	clear(r.data)
	delete(b.entries, p.Intent.CandidateID)
	return nil
}
func (b *productFeedBackend) CommitEffective(ctx context.Context, p changeplan.Plan) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if wanted, ok := b.rotated[p.ID]; ok {
		current, e := b.sources[p.Intent.TargetID].latest()
		return e == nil && sha256.Sum256([]byte(current)) == wanted
	}
	hash, ok := b.complete[p.ID]
	if !ok {
		return false
	}
	doc, e := b.store.Load(ctx)
	if e != nil || doc == nil || uint64(doc.Revision) != p.Intent.ExpectedRevision+1 {
		return false
	}
	sub, create, e := b.sources[p.Intent.TargetID].subscription(doc)
	return e == nil && !create && sha256.Sum256([]byte(sub.Inline)) == hash
}
