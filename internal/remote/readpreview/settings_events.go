package readpreview

import (
	"context"
	"sync/atomic"

	"wayfinder/internal/settings"
)

// SettingsChanges emits only approval-scoped invalidation signals. It never
// passes settings documents, change details, or original local event payloads.
func (s *SettingsSource) SettingsChanges(ctx context.Context, topic Action, target string) (<-chan struct{}, func() bool, func(), error) {
	if s == nil || ctx.Err() != nil || !opaque.MatchString(target) {
		return nil, nil, nil, ErrDenied
	}
	ok := false
	for _, ref := range s.refs {
		if ref.Action == topic && (target == s.catalog || target == ref.RemoteID) {
			ok = true
			break
		}
	}
	if !ok {
		return nil, nil, nil, ErrUnsupported
	}
	relevant := func(ch settings.Change) bool {
		switch topic {
		case Overview, Health:
			return ch.Has(settings.SectionKernel) || ch.Has(settings.SectionTProxy)
		case ListRoutes:
			return ch.Has(settings.SectionGroups) || ch.Has(settings.SectionChains)
		case ListTerminals:
			return ch.Has(settings.SectionStrictDevices)
		case Subscriptions:
			return ch.Has(settings.SectionSubscriptions)
		default:
			return false
		}
	}
	notify := make(chan struct{}, 1)
	var coalesced atomic.Bool
	stop := s.docs.Subscribe(func(change settings.Change) {
		if ctx.Err() != nil || !relevant(change) {
			return
		}
		select {
		case notify <- struct{}{}:
		default:
			coalesced.Store(true)
		}
	})
	return notify, func() bool { return coalesced.Swap(false) }, stop, nil
}
