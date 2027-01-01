package remote

import (
	"context"

	"wayfinder/internal/remote/trustprep"
	"wayfinder/internal/settings"
)

// BindProductAuthentication reconciles the private trust database with the
// panel before either product listener is started. Settings callbacks must
// never wait for a disk write. The trust store also checks the live snapshot
// while a notification or its durable freeze is pending.
func BindProductAuthentication(ctx context.Context, abort context.CancelFunc, store settings.Store, trust *trustprep.Store) (func(), error) {
	source, ok := store.(interface{ CurrentAuthGeneration() ([32]byte, uint64) })
	if !ok || abort == nil || trust == nil {
		return nil, trustprep.ErrUnsafe
	}
	wake := make(chan struct{}, 1)
	unsubscribe := store.Subscribe(func(c settings.Change) {
		if c.Has(settings.SectionAuth) {
			select {
			case wake <- struct{}{}:
			default:
			}
		}
	})
	// Load notices an external reset while the remote module was stopped.
	if _, err := store.Load(ctx); err != nil {
		unsubscribe()
		return nil, err
	}
	if err := trust.BindAdministrativeGeneration(source.CurrentAuthGeneration); err != nil {
		unsubscribe()
		return nil, err
	}
	life, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-life.Done():
				return
			case <-wake:
				if trust.RefreshAdministrativeGeneration() != nil {
					abort()
					return
				}
			}
		}
	}()
	return func() {
		unsubscribe()
		cancel()
		<-done
	}, nil
}
