package routerauth

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"net"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"

	"wayfinder/internal/remote/localsetup"
)

type generation struct {
	mark     [32]byte
	sequence uint64
	done     chan struct{}
}

type Monitor struct {
	read       func() ([]byte, error)
	key        [32]byte
	cert       tls.Certificate
	current    atomic.Pointer[generation]
	mu         sync.Mutex
	prepare    sync.Mutex
	registered *generation
	record     *localsetup.Registration
	changed    chan struct{}
}

func New(key [32]byte, cert tls.Certificate) (*Monitor, error) {
	if key == [32]byte{} || len(cert.Certificate) != 1 || cert.PrivateKey == nil {
		return nil, unavailable
	}
	return newMonitor(key, cert, systemCredential), nil
}
func newMonitor(key [32]byte, cert tls.Certificate, read func() ([]byte, error)) *Monitor {
	m := &Monitor{read: read, key: key, cert: cert, changed: make(chan struct{}, 1)}
	m.refresh(nil)
	return m
}

// An account marker in the authority database cannot serve as a verifier.
// Account loss invalidates tickets before enqueuing the durable freeze.
func (m *Monitor) refresh(take *[]byte) *generation {
	m.mu.Lock()
	defer m.mu.Unlock()
	secret, err := m.read()
	var mark [32]byte
	if err == nil && len(secret) > 0 {
		mac := hmac.New(sha256.New, m.key[:])
		mac.Write([]byte("wayfinder/openwrt/admin-generation/v1\x00"))
		mac.Write(m.cert.Certificate[0])
		mac.Write(secret)
		mac.Sum(mark[:0])
	}
	if take != nil && mark != [32]byte{} {
		*take = secret
	} else {
		clear(secret)
	}
	old := m.current.Load()
	if old != nil && old.mark == mark {
		return old
	}
	next := &generation{mark: mark, done: make(chan struct{}), sequence: 1}
	if old != nil {
		next.sequence = old.sequence + 1
	}
	m.current.Store(next)
	if old != nil {
		close(old.done)
		select {
		case m.changed <- struct{}{}:
		default:
		}
	}
	return next
}

func (m *Monitor) Current() ([32]byte, uint64) {
	g := m.current.Load()
	return g.mark, g.sequence
}
func (m *Monitor) Changes() <-chan struct{} { return m.changed }
func (m *Monitor) Watch(ctx context.Context) {
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			fresh := m.refresh(nil)
			if m.prepare.TryLock() {
				if m.registered != fresh {
					m.record = nil
					m.registered = nil
				}
				m.prepare.Unlock()
			}
		}
	}
}

type Verified struct {
	Wire       *localsetup.Channel
	owner      *Monitor
	generation *generation
}

func (v *Verified) Done() <-chan struct{} { return v.generation.done }
func (v *Verified) Current() bool {
	return v != nil && v.generation == v.owner.current.Load() && v.generation == v.owner.refresh(nil) &&
		time.Now().Before(v.Wire.End)
}

func (m *Monitor) registration() (*generation, *localsetup.Registration, error) {
	// A single registration per live account. Never allow LAN concurrency
	// to amplify the memory-hard work performed on the router.
	m.prepare.Lock()
	defer m.prepare.Unlock()
	var secret []byte
	g := m.refresh(&secret)
	defer clear(secret)
	if len(secret) == 0 {
		return nil, nil, unavailable
	}
	if m.registered != g || m.record == nil {
		rec, e := localsetup.Register(m.cert.Certificate[0], secret)
		clear(secret)
		// Return the registration workspace before loading the one-shot
		// authorization helper on small OpenWrt devices.
		debug.FreeOSMemory()
		if e != nil || g != m.refresh(nil) {
			return nil, nil, unavailable
		}
		m.record, m.registered = rec, g
	}
	return g, m.record, nil
}

// Only a successful channel-bound proof creates a Verified capability.
// The caller owns the transport and must close it when Done becomes ready.
func (m *Monitor) Accept(conn net.Conn) (*Verified, error) {
	g, reg, e := m.registration()
	if e != nil {
		return nil, unavailable
	}
	wire, e := reg.Accept(conn, m.cert)
	if e != nil {
		return nil, e
	}
	v := &Verified{wire, m, g}
	if !v.Current() {
		return nil, unavailable
	}
	return v, nil
}
