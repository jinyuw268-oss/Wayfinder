package remote

import (
	"context"
	"crypto/tls"
	"errors"
	"time"

	"wayfinder/internal/remote/changeplan"
	"wayfinder/internal/remote/trustprep"
)

const FeedStageSubprotocol = "wayfinder-feed-stage-v1.1"
const feedStageCapability = "subscription.stageRefresh"

type feedStageRequest struct {
	RequestID string `json:"requestId"`
	TargetID  string `json:"targetId"`
}

type feedPasswordStager interface {
	StageFeedPassword(context.Context, string, []byte, func(context.Context, string) bool) (changeplan.FeedRefreshCandidate, error)
}

type ProductFeedImpact struct {
	ID    string `json:"id"`
	Kind  string `json:"kind"`
	Alias string `json:"alias"`
}

type ProductFeedDifference struct {
	DynamicGroups int                 `json:"dynamicGroups,omitzero"`
	Removed       int                 `json:"removed"`
	Changed       int                 `json:"identityChanged"`
	Reordered     int                 `json:"reordered"`
	Referenced    int                 `json:"referenced"`
	RemovedActive bool                `json:"removedActive"`
	Site          bool                `json:"siteRoutingChanged"`
	Application   string              `json:"application"`
	Impact        []ProductFeedImpact `json:"impact,omitempty"`
}

// ProductFeedFailure returns only a fixed, non-sensitive reason. Authorization
// failures do not reveal whether a source exists.
func ProductFeedFailure(err error) string {
	switch {
	case errors.Is(err, changeplan.ErrUnavailable):
		return "unavailable"
	case errors.Is(err, changeplan.ErrEvidence):
		return "invalidCandidate"
	case errors.Is(err, changeplan.ErrConflict):
		return "conflict"
	case errors.Is(err, changeplan.ErrStore):
		return "storage"
	}
	return ""
}

type feedStageReply struct {
	Reason    string                           `json:"reason,omitempty"`
	RequestID string                           `json:"requestId"`
	Status    string                           `json:"status"`
	Candidate *changeplan.FeedRefreshCandidate `json:"candidate,omitempty"`
}

type productFeedDetail struct {
	Reference string          `json:"reference"`
	Revision  uint64          `json:"revision"`
	Targets   []string        `json:"targets"`
	Previous  *time.Time      `json:"lastSuccess,omitempty"`
	At        time.Time       `json:"observedAt"`
	ExpiresAt time.Time       `json:"expiresAt,omitzero"`
	Added     int             `json:"added"`
	Affected  *feedImpactList `json:"affected,omitzero"`
	ProductFeedDifference
}

type productFeedReply struct {
	ID        string            `json:"requestId"`
	Status    string            `json:"status"`
	Candidate productFeedDetail `json:"candidate"`
}

func productFeedResult(reply feedStageReply, diff ProductFeedDifference) productFeedReply {
	c := reply.Candidate
	d := productFeedDetail{Reference: c.Reference, Revision: c.Revision, Targets: c.Targets,
		At: c.ObservedAt, Added: c.Added, ProductFeedDifference: diff}
	if !c.LastSuccess.IsZero() {
		d.Previous = &c.LastSuccess
	}
	return productFeedReply{reply.RequestID, reply.Status, d}
}

func (m *isolatedMaintenance) stageFeed(ctx context.Context, wire *tls.Conn, ready Ready, p trustprep.Permit, live func() bool) {
	if m == nil || !m.feedEnabled || m.feed == nil || !live() {
		return
	}
	ready.Capabilities = []string{feedStageCapability}
	rotator, canReplace := m.feed.(feedPasswordStager)
	if m.product != nil && canReplace {
		ready.Capabilities = append(ready.Capabilities, stageExpiryCapability)
	}
	impacts, canDescribe := m.feed.(feedImpactReader)
	if m.product != nil && canDescribe {
		ready.Capabilities = append(ready.Capabilities, feedImpactsCapability)
	}
	if writeFrame(wire, ready) != nil {
		return
	}
	var req feedStageRequest
	var secret []byte
	var expiry stageExpiry
	var describe feedImpactsOptIn
	if m.product != nil {
		var product struct {
			RequestID string           `json:"requestId"`
			TargetID  string           `json:"targetId"`
			Only      []byte           `json:"replaceOnly,omitempty"`
			Expiry    stageExpiry      `json:"expiry,omitzero"`
			Impacts   feedImpactsOptIn `json:"impacts,omitzero"`
		}
		e := readFrame(wire, &product)
		defer clear(product.Only)
		if e != nil || len(product.Only) > 1024 || product.Only != nil && len(product.Only) == 0 ||
			bool(product.Expiry) && (!canReplace || len(product.Only) == 0) ||
			bool(product.Impacts) && (!canDescribe || product.Only != nil) {
			return
		}
		req = feedStageRequest{product.RequestID, product.TargetID}
		secret = product.Only
		expiry = product.Expiry
		describe = product.Impacts
	} else if readFrame(wire, &req) != nil {
		return
	}
	if !ident.MatchString(req.RequestID) || !ident.MatchString(req.TargetID) || !live() {
		return
	}
	reply := feedStageReply{RequestID: req.RequestID, Status: "denied"}
	if m.product != nil {
		actor, ok := m.register(p)
		if !ok {
			return
		}
		ctx = withProductActor(ctx, actor)
	}
	check := func(c context.Context, target string, requested bool) bool {
		if c.Err() != nil || !live() {
			return false
		}
		replace := secret == nil || m.product.permits(p.DeviceID(), "subscription.replaceSecret", target) &&
			m.local.AllowsLabMaintenance(p, "subscription.replaceSecret", target)
		approved := replace && (m.product == nil || m.product.permits(p.DeviceID(), changeplan.RefreshApprovedFeed, target))
		if approved && m.product != nil {
			if requested {
				if !m.local.Allows(p, trustprep.ReadSnapshot, target) {
					return false // The explicit read check recorded this refusal.
				}
			} else if !m.local.CanReadSnapshot(p, target) {
				return false
			}
		}
		if approved && m.local.AllowsLabMaintenance(p, string(changeplan.RefreshApprovedFeed), target) {
			return true
		}
		if requested && m.product != nil && c.Err() == nil && live() {
			m.local.RecordWriteDenial(p)
		}
		return false
	}
	// Backend rechecks are not additional client requests.
	permit := func(c context.Context, target string) bool {
		return check(c, target, false)
	}
	if check(ctx, req.TargetID, true) {
		var candidate changeplan.FeedRefreshCandidate
		var err error
		if secret == nil {
			candidate, err = m.feed.StageApprovedFeed(ctx, req.TargetID, permit)
		} else {
			if !canReplace {
				return
			}
			candidate, err = rotator.StageFeedPassword(ctx, req.TargetID, secret, permit)
		}
		switch {
		case err == nil && live():
			reply.Status, reply.Candidate = "staged", &candidate
		case errors.Is(err, changeplan.ErrUnavailable), errors.Is(err, changeplan.ErrEvidence),
			errors.Is(err, changeplan.ErrStore), errors.Is(err, changeplan.ErrConflict):
			reply.Status = "keptPrevious"
			if m.product != nil {
				reply.Reason = ProductFeedFailure(err)
			}
		}
	}
	if live() {
		if m.product != nil && reply.Candidate != nil {
			c := reply.Candidate
			stats, ok := m.feed.(interface {
				ProductFeedDiff(context.Context, string) (ProductFeedDifference, bool)
			})
			if !ok {
				return
			}
			diff, ok := stats.ProductFeedDiff(ctx, c.Reference)
			if !ok || !permit(ctx, req.TargetID) {
				return
			}
			for _, target := range c.Targets {
				if !permit(ctx, target) {
					return
				}
			}
			result := productFeedResult(reply, diff)
			if describe {
				rows, ok := impacts.ProductFeedImpacts(ctx, c.Reference)
				if !ok {
					return
				}
				visible, ok := visibleFeedImpacts(req.TargetID, diff, rows, func(id string) bool {
					return ctx.Err() == nil && live() && m.local.CanReadSnapshot(p, id)
				})
				if !ok || !permit(ctx, req.TargetID) {
					return
				}
				result.Candidate.Affected = visible
			}
			if secret != nil {
				until := c.ObservedAt.Add(changeplan.PreviewLifetime)
				if !stageDeadlineCurrent(until, time.Now()) {
					return
				}
				if expiry {
					result.Candidate.ExpiresAt = until.UTC()
				}
			}
			_ = writeFrame(wire, result)
			_ = wire.CloseWrite()
			return
		}
		_ = writeFrame(wire, reply)
		_ = wire.CloseWrite()
	}
}
