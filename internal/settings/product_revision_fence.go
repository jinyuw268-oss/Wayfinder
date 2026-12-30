package settings

import (
	"context"
	"errors"
	"time"
)

// ErrProductRevisionUnavailable means no exact persistent settings
// generation could be held. Do not fall back to the last in-memory document.
var ErrProductRevisionUnavailable = errors.New("verified local settings revision is unavailable")

const ProductRevisionFenceLimit = 400 * time.Millisecond

// WithPinnedProductRevision serializes a short trusted callback with the
// production Store's ordinary settings writers and cross-process advisory
// file lock. It supplies only a separate document copy, not an update or a
// new flavor of authority. Callback must be bounded, must not reenter this
// Store and must not execute any side effect without a separate approval.
// Writers deliberately ignoring the advisory lock are not fenced here.
func WithPinnedProductRevision(ctx context.Context, store Store, rev int64, inspect func(context.Context, *Document) error) error {
	s, ok := store.(*fileStore)
	if !ok || s == nil || ctx == nil || ctx.Err() != nil || rev < 1 || inspect == nil {
		return ErrProductRevisionUnavailable
	}
	end, hasDeadline := ctx.Deadline()
	if !hasDeadline || time.Until(end) <= 0 || time.Until(end) > ProductRevisionFenceLimit {
		return ErrProductRevisionUnavailable
	}
	defer s.deliver()
	if e := s.lockOp(ctx); e != nil {
		return ErrProductRevisionUnavailable
	}
	defer s.unlockOp()
	unlock, e := lockFile(ctx, s.lockPath)
	if e != nil {
		return ErrProductRevisionUnavailable
	}
	defer unlock()
	s.reloadLocked()
	view := s.snap.Load()
	if ctx.Err() != nil || view == nil || view.doc == nil || view.doc.Revision != rev || view.diskErr != nil || view.stamp == nil {
		return ErrProductRevisionUnavailable
	}
	if e = inspect(ctx, deepCopy(view.doc)); e != nil {
		return e
	}
	fi, changed := statFile(s.path)
	if ctx.Err() != nil || changed != nil || !sameDisk(view.stamp, fi, changed) {
		return ErrProductRevisionUnavailable
	}
	return nil
}
