package runtime

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"net"
	"os"
	"regexp"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/time/rate"

	"wayfinder/internal/ports"
	"wayfinder/internal/remote/cfsetup"
	"wayfinder/internal/remote/changeplan"
	"wayfinder/internal/remote/directnet"
	"wayfinder/internal/remote/productipc"
	"wayfinder/internal/remote/routerauth"
	"wayfinder/internal/remote/setupowner"
	"wayfinder/internal/remote/trustprep"
	"wayfinder/internal/settings"
)

const (
	phoneHome     = "/etc/wayfinder-remote-product"
	phoneState    = phoneHome + "/state"
	phoneIdentity = phoneState + "/router-identity"
	phoneKey      = phoneHome + "/phone.key"
	phoneTokenDir = "/etc/wayfinder-owner-tunnel"
	phonePending  = phoneHome + "/setup.pending"
	phoneNew      = phoneHome + "/phone.new"
)

type phoneGeneration interface {
	CurrentSetupGeneration() ([32]byte, uint64, bool)
}

type phoneOwner struct {
	ctx         context.Context
	env         *ports.Env
	store       settings.Store
	panel       phoneGeneration
	pin         string
	keyDigest   [32]byte
	accounts    directnet.PhoneAccounts
	monitor     *routerauth.Monitor
	owner       atomic.Pointer[productOwnerAdmin]
	authorizing atomic.Bool
	installing  atomic.Bool
	// Set only by startup or the one provisioning goroutine. Shutdown
	// waits for all setup requests (including their rollback) first.
	shutdown func() error
}

// procd deliberately suppresses the session environment after a crash
// during setup, on an invalid LAN, or when the owner has been disabled.
// In that case reap only the sealed, idle tmpfs workspace. Do not start
// any listener, process, network request, or change persistent state.
func cleanupDormantPhoneSetup() {
	if os.Geteuid() != 0 {
		return
	}
	if _, err := os.Lstat(phoneHome + "/phone.uid"); err != nil {
		return
	}
	if accounts, err := directnet.SetupAccounts(); err == nil {
		_ = cfsetup.CleanupInterrupted(accounts.Helper, accounts.HelperGroup)
	}
}

func startPhoneOwner(ctx context.Context, env *ports.Env, path string) (func() error, error) {
	iface := os.Getenv("WAYFINDER_PHONE_LAN")
	if ctx == nil || ctx.Err() != nil || os.Geteuid() != 0 || path != directnet.OwnerFile || env == nil || env.Hub == nil || iface == "lo" || !regexp.MustCompile("^[a-zA-Z0-9_.-]{1,15}$").MatchString(iface) {
		return nil, changeplan.ErrOff
	}
	accounts, err := directnet.SetupAccounts()
	if err != nil {
		return nil, changeplan.ErrOff
	}
	cleanErr := cfsetup.CleanupInterrupted(accounts.Helper, accounts.HelperGroup)
	if _, err := os.Lstat(phonePending); !os.IsNotExist(err) {
		return nil, changeplan.ErrStore
	}
	store, err := ports.Lookup[settings.Store](env.Hub)
	panel, ok := store.(phoneGeneration)
	if err != nil || !ok {
		return nil, changeplan.ErrStore
	}
	// Read through the same strict file checks used by the remote endpoint.
	keys, pin, err := checkedProductIdentity(phoneIdentity)
	if err != nil {
		return nil, changeplan.ErrStore
	}
	secret, err := readRemoteOwnerFile(phoneKey)
	defer clear(secret)
	if err != nil || len(secret) != 32 {
		return nil, changeplan.ErrStore
	}
	monitor, err := routerauth.New([32]byte(secret), keys)
	if err != nil {
		return nil, changeplan.ErrStore
	}
	life, cancel := context.WithCancel(ctx)
	p := &phoneOwner{ctx: life, env: env, store: store, panel: panel, pin: pin, keyDigest: sha256.Sum256(secret), accounts: accounts, monitor: monitor}
	clear(secret)
	var wg sync.WaitGroup
	var once sync.Once
	var stopped error
	closeAll := func() error {
		once.Do(func() {
			cancel()
			wg.Wait()
			if p.shutdown != nil {
				stopped = p.shutdown()
			}
		})
		return stopped
	}
	wg.Go(func() { monitor.Watch(life) })
	if _, err = os.Lstat(path); err == nil {
		if _, e := os.Lstat(phoneNew); !os.IsNotExist(e) {
			err = changeplan.ErrStore
		} else {
			p.shutdown, err = startSessionOwner(life, env, path, p)
		}
	} else if os.IsNotExist(err) && cleanErr == nil && p.vacant() {
		err = nil
	}
	if err != nil {
		_ = closeAll()
		return nil, changeplan.ErrStore
	}
	listener, err := productPrivateListener(productipc.Setup, int(accounts.Ingress))
	if err != nil {
		_ = closeAll()
		return nil, changeplan.ErrUnavailable
	}
	wg.Go(func() { defer cancel(); p.serve(listener) })
	wg.Go(func() { defer cancel(); _ = accounts.Relay(life, iface) })
	go func() { <-life.Done(); _ = closeAll() }()
	return closeAll, nil
}

// Only a newly provisioned, unoccupied installation is eligible. Files in an
// unknown, partially restored or interrupted state are never "repaired" by
// creating a second tunnel.
func (p *phoneOwner) vacant() bool {
	if p.owner.Load() != nil {
		return false
	}
	for _, path := range []string{directnet.OwnerFile, phonePending, phoneTokenDir, phoneHome + "/upgrade.pending"} {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			return false
		}
	}
	return unusedPhoneAuthority()
}

func unusedPhoneAuthority() bool {
	marker, err := readRemoteOwnerFile(phoneNew)
	return err == nil && string(marker) == "unconfigured\n" && trustprep.UnusedAuthority(phoneState+"/trust") && changeplan.UnusedJournal(phoneState+"/operations") && changeplan.UnusedJournal(phoneState+"/strict-journal")
}

func (p *phoneOwner) intact() bool {
	accounts, err := directnet.SetupAccounts()
	if err != nil || accounts != p.accounts {
		return false
	}
	key, e := readRemoteOwnerFile(phoneKey)
	sum := sha256.Sum256(key)
	clear(key)
	if e != nil || subtle.ConstantTimeCompare(sum[:], p.keyDigest[:]) != 1 {
		return false
	}
	_, err = productSessionIdentity(phoneIdentity, p.pin)
	return err == nil
}

func (p *phoneOwner) serve(ln net.Listener) {
	stop := context.AfterFunc(p.ctx, func() { _ = ln.Close() })
	defer stop()
	defer ln.Close()
	life, cancel := context.WithCancel(p.ctx)
	slots := make(chan struct{}, 4)
	budget := rate.NewLimiter(rate.Every(5*time.Second), 5)
	var clients sync.WaitGroup
	defer clients.Wait()
	defer cancel()
	for {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		if !productipc.Peer(conn, int(p.accounts.Ingress)) || !budget.Allow() {
			_ = conn.Close()
			continue
		}
		select {
		case slots <- struct{}{}:
			clients.Go(func() { defer func() { <-slots }(); p.session(life, conn) })
		default:
			_ = conn.Close()
		}
	}
}

func (p *phoneOwner) session(ctx context.Context, conn net.Conn) {
	defer conn.Close()
	life, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(life, func() { _ = conn.Close() })
	defer stop()
	if _, err := p.store.Load(life); err != nil {
		return
	}
	mark, version, ok := p.panel.CurrentSetupGeneration()
	if !ok {
		return
	}
	verified, e := p.monitor.Accept(conn)
	if e != nil {
		return
	}
	samePanel := func() bool {
		now, v, ok := p.panel.CurrentSetupGeneration()
		return ok && version == v && mark == now
	}
	current := func() bool {
		return life.Err() == nil && samePanel() && verified.Current() && p.intact()
	}
	if !current() {
		return
	}
	// Cancel even during a long authorization or a blocked network read.
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer cancel()
		timer := time.NewTicker(time.Second)
		defer timer.Stop()
		for {
			select {
			case <-verified.Done():
				return
			case <-life.Done():
				return
			case <-timer.C:
				if _, err := p.store.Load(life); err != nil || !samePanel() {
					return
				}
			}
		}
	}()
	controller := setupowner.Controller{Profile: p.profile, Start: p.provision}
	controller.Serve(life, verified.Wire, current)
	cancel()
	<-done
}
