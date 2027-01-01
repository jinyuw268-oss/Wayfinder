package remote

import (
	"context"
	"crypto/sha256"

	"wayfinder/internal/remote/trustprep"
	"wayfinder/internal/settings"
)

// BindProductAuthentication reconciles the private trust database with the
// panel before either product listener is started. Settings callbacks must
// never wait for a disk write. The trust store also checks the live snapshot
// while a notification or its durable freeze is pending.
func BindProductAuthentication(ctx context.Context, abort context.CancelFunc, store settings.Store, trust *trustprep.Store) (func(), error) {
	return bindProductAuthentication(ctx, abort, store, trust, nil)
}

// The bootstrap owner can use an existing OpenWrt administrator even on
// a fresh installation. A change to either local authority still freezes it.
type RouterAdministrator interface {
	Current() ([32]byte, uint64)
	Changes() <-chan struct{}
}

func BindRouterAuthentication(ctx context.Context, abort context.CancelFunc, store settings.Store, trust *trustprep.Store, admin RouterAdministrator) (func(), error) {
	if admin == nil {
		return nil, trustprep.ErrUnsafe
	}
	return bindProductAuthentication(ctx, abort, store, trust, admin)
}

func bindProductAuthentication(ctx context.Context, abort context.CancelFunc, store settings.Store, trust *trustprep.Store, admin RouterAdministrator) (func(), error) {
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
	var changed <-chan struct{}
	read := source.CurrentAuthGeneration
	if admin != nil {
		setup, ok := store.(interface {
			CurrentSetupGeneration() ([32]byte, uint64, bool)
		})
		if !ok {
			unsubscribe()
			return nil, trustprep.ErrUnsafe
		}
		changed = admin.Changes()
		read = func() ([32]byte, uint64) {
			r, rv := admin.Current()
			p, pv, valid := setup.CurrentSetupGeneration()
			if !valid || r == [32]byte{} {
				return [32]byte{}, rv + pv
			}
			var combined [64]byte
			copy(combined[:32], r[:])
			copy(combined[32:], p[:])
			return sha256.Sum256(combined[:]), rv + pv
		}
	}
	if err := trust.BindAdministrativeGeneration(read); err != nil {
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
			case <-changed:
			}
			if trust.RefreshAdministrativeGeneration() != nil {
				abort()
				return
			}
		}
	}()
	return func() {
		unsubscribe()
		cancel()
		<-done
	}, nil
}
