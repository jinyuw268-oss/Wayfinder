//go:build linux

package strictproxy

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"wayfinder/internal/ports"
)

// This opt-in directory must already have been provisioned locally, privately,
// by the process owner. Never create/chmod it, never follow a symlink in its
// place. Keeping prior fence checks independent of the review-provider presence
// prevents an absent provider from becoming an affirmative disable after restart.
const localDomainFenceDir = "strict-domain-owner"

func mountPlatformDomain(ctx context.Context, env *ports.Env, m *manager) error {
	if env == nil || m == nil || !domainContext(ctx) {
		return errDomainOwner
	}
	if !m.backend.Supported() {
		return nil
	}
	if !filepath.IsAbs(env.Paths.DataDir) || filepath.Clean(env.Paths.DataDir) != env.Paths.DataDir {
		return errDomainOwner
	}
	parent, err := os.OpenRoot(env.Paths.DataDir)
	if err != nil {
		return err
	}
	defer parent.Close()
	fi, err := parent.Lstat(localDomainFenceDir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !fi.IsDir() || fi.Mode().Perm() != 0700 || !ok || st.Uid != uint32(os.Geteuid()) {
		return errDomainOwner
	}
	root, err := parent.OpenRoot(localDomainFenceDir)
	if err != nil {
		return err
	}
	same, err := root.Stat(".")
	if err != nil || !os.SameFile(fi, same) {
		root.Close()
		return errDomainOwner
	}
	o := newLocalDomainOwner(m.now, readLocalDomainInstall, domainFileFence{root})
	m.domainSource = o
	m.domainValidate = validateLocalDomainRules
	mountCtx, cancel := context.WithCancel(ctx)
	if err = bindLocalDomainReview(mountCtx, env, m, o); err != nil {
		cancel()
		root.Close()
		return err
	}
	if err = bindLocalDomainObservation(mountCtx, env.Hub, m.now); err != nil {
		cancel()
		root.Close()
		return err
	}
	m.domainWitness = independentDomainWitness(env.Hub, m.now)
	context.AfterFunc(ctx, func() { cancel(); _ = root.Close() })
	return nil
}
