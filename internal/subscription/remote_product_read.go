package subscription

import (
	"context"

	"wayfinder/internal/model"
)

// ProductSubscription is a cached subscription view for the remote projection.
// UsageKnown is true only when the latest successful fetch reported both upload
// and download. Without it the traffic counters are zero or left over from an
// earlier response and must not be presented as the current usage.
type ProductSubscription struct {
	model.SubscriptionView
	UsageKnown bool
}

// ProductReadStatus uses the current cache; it never refreshes a source or
// accepts a URL. The caller must expose neither URLs nor names.
func ProductReadStatus(ctx context.Context) ([]ProductSubscription, error) {
	s, e := current()
	if e != nil {
		return nil, e
	}
	return s.productStatus(ctx)
}

// Views and their usage marks are taken under one lock, so a concurrent
// refresh cannot pair old counters with a new mark.
func (svc *Service) productStatus(ctx context.Context) ([]ProductSubscription, error) {
	doc, err := svc.store.Load(ctx)
	if err != nil {
		return nil, err
	}
	loc, now := loadLocation(doc.Panel.TimeZone), svc.clock.Now()
	svc.mu.Lock()
	defer svc.mu.Unlock()
	out := make([]ProductSubscription, 0, len(doc.Subscriptions))
	for _, sub := range doc.Subscriptions {
		view := ProductSubscription{SubscriptionView: svc.viewLocked(sub, loc, now)}
		if st := svc.states[sub.ID]; st != nil {
			view.UsageKnown = st.usage == usageReported
		}
		out = append(out, view)
	}
	return out, nil
}
