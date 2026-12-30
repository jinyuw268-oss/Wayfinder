package changeplan

import (
	"context"
	"slices"
	"time"
)

const maxRejections = 128

// Rejection never contains the target ID, original request, login fields,
// original change material, idempotency key or signature. It is not exposed
// on the remote session (including to an otherwise authorized viewer).
type Rejection struct {
	UTC       time.Time
	Operation string
	Reason    string
	DeviceRef string
}

func (e *Engine) noteRejection(actor Actor, op, reason string, at time.Time) {
	if !e.enabled || !validClock(at) {
		return
	}
	ref := ""
	if digestPattern.MatchString(actor.DeviceID) {
		ref = actor.DeviceID[:12]
	}
	if len(e.denials) == maxRejections {
		e.denials = append(e.denials[:0], e.denials[1:]...)
	}
	e.denials = append(e.denials, Rejection{at.UTC(), op, reason, ref})
}

func (e *Engine) ReadRejectionsLocally(ctx context.Context, fresh func(context.Context) error) ([]Rejection, error) {
	if fresh == nil || ctx.Err() != nil || fresh(ctx) != nil || ctx.Err() != nil {
		return nil, ErrDenied
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.enabled {
		return nil, ErrOff
	}
	return slices.Clone(e.denials), nil
}
