package changeplan

import (
	"context"
	"errors"
	"time"
)

// RunLabWatchdog is the server-owned timeout and revocation runner. No app
// activity, network reconnect or queued client write is needed to roll back.
// The optional wake sources only accelerate independent checks. A closed
// source does not spin and failure notices never block the safety loop.
func (e *Engine) RunLabWatchdog(
	ctx context.Context, interval time.Duration, wake func() <-chan struct{}, notices chan<- error,
) error {
	if e == nil || interval < 100*time.Millisecond || interval > 3*time.Second {
		return ErrInvalid
	}
	report := func(err error) {
		if err != nil && notices != nil {
			select {
			case notices <- err:
			default:
			}
		}
	}
	if err := e.Recover(ctx); err != nil {
		if errors.Is(err, ErrOff) || errors.Is(err, ErrStore) {
			return err
		}
		report(err)
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	var fired <-chan struct{}
	for ctx.Err() == nil {
		var updated <-chan struct{}
		if wake != nil {
			updated = wake()
			if updated == fired {
				updated = nil
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		case <-updated:
			fired = updated
		}
		if ctx.Err() == nil {
			err := e.Sweep(ctx)
			if errors.Is(err, ErrOff) {
				return err
			}
			report(err)
		}
	}
	return ctx.Err()
}
