package runtime

import (
	"context"
	json "encoding/json/v2"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"wayfinder/internal/remote/cfsetup"
	"wayfinder/internal/remote/changeplan"
	"wayfinder/internal/remote/directnet"
	"wayfinder/internal/remote/localsetup"
	"wayfinder/internal/remote/setupowner"
)

type phoneFlow struct{ *cfsetup.Flow }

func (f phoneFlow) Progress() setupowner.Progress {
	v := f.Status()
	return setupowner.Progress{Stage: v.Stage, Code: v.Code, URL: v.URL, Zones: v.Zones, Email: v.Email}
}

func (p *phoneOwner) provision(ctx context.Context, device string, current func() bool) (setupowner.Flow, error) {
	if !p.authorizing.CompareAndSwap(false, true) {
		return nil, setupowner.ErrBusy
	}
	if ctx.Err() != nil || !localsetup.Digest(device) || !current() || p.installing.Load() || !p.vacant() ||
		!directnet.VerifiedOwnerService() || !phonePortsFree() {
		p.authorizing.Store(false)
		return nil, changeplan.ErrOff
	}
	flow, err := cfsetup.Start(ctx, cfsetup.Config{UID: p.accounts.Helper, GID: p.accounts.HelperGroup,
		Install: func(request context.Context, c cfsetup.Connection) error {
			return p.install(request, device, current, c)
		}})
	if err != nil {
		p.authorizing.Store(false)
		return nil, changeplan.ErrUnavailable
	}
	go func() { <-flow.Done(); p.authorizing.Store(false) }()
	return phoneFlow{flow}, nil
}

func encodePhoneConfig(c *productSessionConfig) ([]byte, error) {
	raw, err := json.Marshal(c)
	if err != nil {
		return nil, changeplan.ErrInvalid
	}
	if _, err = parseProductSessionConfig(raw); err != nil {
		return nil, err
	}
	return raw, nil
}

func phonePortsFree() bool {
	for _, addr := range []string{"127.0.0.1:24876", "127.0.0.1:24878"} {
		ln, err := net.Listen("tcp4", addr)
		if err != nil {
			return false
		}
		if ln.Close() != nil {
			return false
		}
	}
	return true
}

func (p *phoneOwner) install(ctx context.Context, device string, current func() bool, c cfsetup.Connection) (result error) {
	if !p.installing.CompareAndSwap(false, true) {
		return changeplan.ErrOff
	}
	defer p.installing.Store(false)
	valid := func() bool { return ctx.Err() == nil && p.ctx.Err() == nil && current() }
	if !valid() || !p.vacant() || !phonePortsFree() || len(c.Token) == 0 || len(c.Token) > 8192 {
		return changeplan.ErrOff
	}
	config, err := p.configuration(ctx, device, c)
	if err != nil {
		return err
	}
	defer clear(config)
	fresh, e := os.Lstat(phoneNew)
	if e != nil || !unusedPhoneAuthority() {
		return changeplan.ErrStore
	}
	var undo phoneRollback
	// This marker does not contain a credential or any cloud identifier.
	// Boot never treats a partially committed set of files as an owner.
	pending, err := publishPhoneFile(phonePending, []byte("pending\n"), 0, 0600)
	if err != nil {
		return changeplan.ErrStore
	}
	committed := false
	defer func() {
		if !committed {
			if e := undo.run(); e != nil {
				result = changeplan.ErrStore
				return
			}
			if pending() != nil {
				result = changeplan.ErrStore
			}
		}
	}()
	if undo.add(directnet.InstallConnector(ctx)) != nil || !valid() {
		return changeplan.ErrUnavailable
	}
	if undo.add(createPhoneTokenDir()) != nil ||
		undo.add(publishPhoneFile(phoneTokenDir+"/token", c.Token, int(p.accounts.Connector), 0400)) != nil ||
		undo.add(publishPhoneFile(directnet.OwnerFile, config, 0, 0600)) != nil {
		return changeplan.ErrStore
	}
	if !valid() || !phonePortsFree() || !unusedPhoneAuthority() {
		return changeplan.ErrOff
	}
	// The service survives the setup TLS connection. Only the pending
	// transaction depends on the connection's context.
	shutdown, err := startSessionOwner(p.ctx, p.env, directnet.OwnerFile, p)
	if err != nil {
		return changeplan.ErrUnavailable
	}
	undo = append(undo, shutdown)
	owner := p.owner.Load()
	if owner == nil || !valid() || !directnet.VerifiedOwnerService() {
		return changeplan.ErrOff
	}
	undo = append(undo, func() error { return runPhoneService(context.Background(), "stop") })
	if runPhoneService(ctx, "start") != nil || !p.waitPhoneReady(ctx, owner, valid) ||
		p.owner.Load() != owner || !valid() {
		return changeplan.ErrUnavailable
	}
	if !unusedPhoneAuthority() || removePhonePath(phoneNew, fresh)() != nil || pending() != nil {
		return changeplan.ErrStore
	}
	p.shutdown = shutdown
	committed = true
	return nil
}

func (p *phoneOwner) waitPhoneReady(ctx context.Context, owner *productOwnerAdmin, current func() bool) bool {
	if owner == nil || owner.connector == nil || owner.preflight == nil || owner.preflight.checkKeys == nil {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	for ctx.Err() == nil && current() {
		if state, _ := owner.connector.Sample(ctx); state == "observed" && p.localIngressReady(ctx) && owner.preflight.checkKeys(ctx) {
			return ctx.Err() == nil && current()
		}
		select {
		case <-ctx.Done():
			return false
		case <-tick.C:
		}
	}
	return false
}

func runPhoneService(parent context.Context, action string) error {
	if action != "start" && action != "stop" || !directnet.VerifiedOwnerService() {
		return changeplan.ErrDenied
	}
	timeout := 20 * time.Second
	if action == "stop" {
		timeout = 5 * time.Second
	}
	ctx, cancel := context.WithTimeout(parent, timeout)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer cancel()
	cmd := exec.CommandContext(ctx, directnet.OwnerService, action)
	cmd.Dir = "/"
	cmd.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "HOME=/nonexistent", "LANG=C"}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: unix.SIGKILL}
	cmd.Cancel = func() error { return unix.Kill(-cmd.Process.Pid, unix.SIGKILL) }
	cmd.WaitDelay = time.Second
	if cmd.Run() != nil {
		return changeplan.ErrUnavailable
	}
	return nil
}

type phoneRollback []func() error

func (r *phoneRollback) add(undo func() error, err error) error {
	if err != nil || undo == nil {
		return changeplan.ErrStore
	}
	*r = append(*r, undo)
	return nil
}
func (r phoneRollback) run() error {
	var out error
	for i := len(r) - 1; i >= 0; i-- {
		out = errors.Join(out, r[i]())
	}
	return out
}

func syncPhoneDir(path string) error {
	d, e := os.Open(path)
	if e != nil {
		return e
	}
	defer d.Close()
	return d.Sync()
}

func removePhonePath(path string, created os.FileInfo) func() error {
	return func() error {
		found, e := os.Lstat(path)
		if e != nil || created == nil || !os.SameFile(created, found) || found.Mode() != created.Mode() ||
			!created.IsDir() && (created.Size() != found.Size() || !created.ModTime().Equal(found.ModTime())) {
			return changeplan.ErrStore
		}
		if e = os.Remove(path); e != nil {
			return changeplan.ErrStore
		}
		return syncPhoneDir(filepath.Dir(path))
	}
}

func createPhoneTokenDir() (func() error, error) {
	if err := os.Mkdir(phoneTokenDir, 0711); err != nil {
		return nil, changeplan.ErrStore
	}
	if os.Chmod(phoneTokenDir, 0711) != nil {
		_ = os.Remove(phoneTokenDir)
		return nil, changeplan.ErrStore
	}
	st, err := os.Lstat(phoneTokenDir)
	if err != nil || !st.IsDir() || syncPhoneDir(filepath.Dir(phoneTokenDir)) != nil {
		_ = os.Remove(phoneTokenDir)
		return nil, changeplan.ErrStore
	}
	return removePhonePath(phoneTokenDir, st), nil
}

// The trusted parent was checked at installation. No rename, rollback or
// cancellation may replace a pre-existing path, including a dangling link.
func publishPhoneFile(path string, data []byte, uid int, mode os.FileMode) (func() error, error) {
	if len(data) == 0 || uid < 0 || mode != 0600 && mode != 0400 {
		return nil, changeplan.ErrInvalid
	}
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".onboard-")
	if err != nil {
		return nil, changeplan.ErrStore
	}
	closed, published := false, false
	defer func() {
		if !closed {
			_ = f.Close()
		}
		if !published {
			_ = os.Remove(f.Name())
		}
	}()
	if n, e := f.Write(data); e != nil || n != len(data) || f.Chmod(mode) != nil || f.Chown(uid, -1) != nil || f.Sync() != nil {
		return nil, changeplan.ErrStore
	}
	st, e := f.Stat()
	closed = true
	if f.Close() != nil || e != nil || unix.Renameat2(unix.AT_FDCWD, f.Name(), unix.AT_FDCWD, path, unix.RENAME_NOREPLACE) != nil {
		return nil, changeplan.ErrStore
	}
	published = true
	remove := removePhonePath(path, st)
	if syncPhoneDir(dir) != nil {
		_ = remove()
		return nil, changeplan.ErrStore
	}
	return remove, nil
}
