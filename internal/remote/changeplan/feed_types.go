package changeplan

import (
	"context"
	"time"
)

// FeedRefreshCandidate is an opaque, non-active inventory. Committing it
// requires the same independent protection and exact maintenance approval as a
// different protected route. No raw provider metadata is returned.
type FeedRefreshCandidate struct {
	Reference   string    `json:"reference"`
	Revision    uint64    `json:"revision"`
	Targets     []string  `json:"targets"`
	LastSuccess time.Time `json:"lastSuccess"`
	ObservedAt  time.Time `json:"observedAt"`
	Added       int       `json:"added"`
}

type FeedStageBackend interface {
	FeedStagingAvailable() bool
	StageApprovedFeed(context.Context, string, func(context.Context, string) bool) (FeedRefreshCandidate, error)
}
