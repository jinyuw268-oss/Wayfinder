package httpserver

import (
	"context"
	"encoding/hex"
	"errors"
	"net/http"
	"time"

	"wayfinder/internal/strictchecks"
)

const strictReviewHeader = "X-Wayfinder-Review"

// The browser holds only a single-use reference, never the runtime binding.
// A ticket is local to one listener, authenticated session and disclosure.
type strictReview struct {
	binding strictchecks.Binding
	target  string
	compare bool
	issued  time.Time
}

func (v strictReview) current(now time.Time) bool {
	return !v.issued.IsZero() && !now.Before(v.issued) && now.Before(v.issued.Add(strictchecks.MaxWindow))
}

func (h *strictChecksPreview) rememberReview(key string, b strictchecks.Binding, compare bool) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	now := h.now()
	if h.reviews == nil {
		h.reviews = make(map[string]strictReview)
	}
	owned := 0
	for id, prior := range h.reviews {
		if !prior.current(now) {
			delete(h.reviews, id)
		} else if prior.binding.Principal == b.Principal {
			owned++
		}
	}
	if _, exists := h.reviews[key]; exists || len(h.reviews) >= 512 || owned >= 32 {
		return strictchecks.ErrBusy
	}
	h.reviews[key] = strictReview{binding: b, target: h.field.FixedTarget, compare: compare, issued: now}
	return nil
}

// strictRunRef remembers the runtime instance behind a session's run, so a
// later refusal can be explained to that session only.
type strictRunRef struct {
	principal, device string
	instance          uint64
	issued            time.Time
}

func (v strictRunRef) current(now time.Time) bool {
	return !v.issued.IsZero() && !now.Before(v.issued) && now.Before(v.issued.Add(strictchecks.MaxWindow))
}

// reviewedInstance names the runtime instance behind a stored review owned by
// this session, or zero.
func (h *strictChecksPreview) reviewedInstance(header http.Header, principal, device string) uint64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	v, ok := h.reviews[header.Get(strictReviewHeader)]
	if !ok || v.binding.Principal != principal || v.binding.Device != device {
		return 0
	}
	return v.binding.Instance
}

func (h *strictChecksPreview) rememberRun(id, principal, device string, instance uint64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	now := h.now()
	for key, prior := range h.runs {
		if !prior.current(now) {
			delete(h.runs, key)
		}
	}
	if h.runs == nil {
		h.runs = make(map[string]strictRunRef)
	}
	if instance != 0 && len(h.runs) < 512 {
		h.runs[id] = strictRunRef{principal, device, instance, now}
	}
}

// explained replaces a refusal with the lease reason the source knows for this
// instance; zero asks about the device now. Other refusals stay indistinct.
func (h *strictChecksPreview) explained(ctx context.Context, device string, instance uint64, err error) error {
	if h.explain == nil || !errors.Is(err, strictchecks.ErrDenied) {
		return err
	}
	if reason := h.explain.ExplainBinding(ctx, device, instance); reason != nil {
		return reason
	}
	return err
}

func (h *strictChecksPreview) explainedRun(ctx context.Context, id, principal, device string, err error) error {
	h.mu.Lock()
	v, ok := h.runs[id]
	owned := ok && v.principal == principal && v.device == device && v.current(h.now())
	h.mu.Unlock()
	if !owned {
		return err
	}
	return h.explained(ctx, device, v.instance, err)
}

// Consume before entering the coordinator. StartScoped calls the returned
// predicate twice, including after it refreshes the local ingress binding.
func (h *strictChecksPreview) reviewedStart(header http.Header, principal, device string) (func(strictchecks.Binding) bool, error) {
	keys := header.Values(strictReviewHeader)
	if len(keys) != 1 || len(keys[0]) != 64 {
		return nil, strictchecks.ErrDenied
	}
	key := keys[0]
	raw, err := hex.DecodeString(key)
	if err != nil || hex.EncodeToString(raw) != key {
		return nil, strictchecks.ErrDenied
	}
	h.mu.Lock()
	v, ok := h.reviews[key]
	if !ok || v.binding.Principal != principal || v.binding.Device != device {
		h.mu.Unlock()
		return nil, strictchecks.ErrDenied
	}
	delete(h.reviews, key)
	h.mu.Unlock()
	if !v.current(h.now()) {
		return nil, strictchecks.ErrDenied
	}
	return func(b strictchecks.Binding) bool {
		if b != v.binding || h.field.FixedTarget != v.target || h.field.Scope == nil || !v.current(h.now()) {
			return false
		}
		compare, allowed := h.field.Scope(b.Device, b.ActiveNode)
		return allowed && compare == v.compare
	}, nil
}
