package strictproxy

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// These results describe this project's nft -f writer, not every Linux kernel.
// The writer can clear a timeout set. Its legacy open is flush + add with a
// relative lifetime. It cannot compare the exact installed cutoff, require it
// still live at commit, and install a bounded absolute replacement atomically.
// A userspace mutex, set dump or nft version check cannot provide that contract.
var errPairKernelCAS = errors.New("pair gate: nft ready-set writer lacks live-cutoff compare-and-renew")
var errPairKernelOwner = errors.New("pair gate: dedicated live namespace owner not verified")

// A production executor may report these capabilities only when the execution
// boundary can enforce all of them, including at commit. They are not feature
// flags, versions or observations of a sampled nft set.
type pairKernelCapabilities uint16

const (
	kernelClosedPreflight pairKernelCapabilities = 1 << iota
	kernelAbsoluteGrant
	kernelLiveCutoffCompare
	kernelAbsoluteExpiry
	kernelEstablishedExpiry
	kernelInstanceFence
	kernelConfirmedRevoke
	kernelExitFence
	kernelOutcomeReceipt

	pairKernelRequired = kernelClosedPreflight | kernelAbsoluteGrant | kernelLiveCutoffCompare |
		kernelAbsoluteExpiry | kernelEstablishedExpiry | kernelInstanceFence |
		kernelConfirmedRevoke | kernelExitFence | kernelOutcomeReceipt
)

type pairKernelOperation uint8

const (
	kernelGrant pairKernelOperation = iota + 1
	kernelRenew
)

// This scope belongs only to a trusted local execution boundary. A concrete
// executor must bind it to its pinned namespace/process objects and generation
// at the same commit as the cutoff update. None of these values is parsed from
// configuration, network reports, or a previous session's result.
type pairKernelScope struct {
	namespaceDev, namespaceInode uint64
	processBirth, generation     uint64
}

func (s pairKernelScope) valid() bool {
	return s.namespaceInode != 0 && s.processBirth != 0 && s.generation != 0
}

type pairKernelRequest struct {
	scope      pairKernelScope
	operation  pairKernelOperation
	old, until time.Time
}

type pairKernelReceipt struct {
	request     pairKernelRequest
	committedAt time.Time
	cutoff      time.Time
}

// A successful receipt means commit against this exact request. A stale or
// rejected result asserts no mutation. Any other failure is an unknown outcome
// (the controller already revokes or stops, rather than retrying as a grant).
// The atomic executor is not present in the default nft writer.
type pairKernelExecutor interface {
	capabilities() pairKernelCapabilities
	apply(context.Context, pairKernelRequest) (pairKernelReceipt, error)
	close(context.Context, pairKernelScope) error
}

func linuxPairKernelCapabilities() pairKernelCapabilities { return kernelConfirmedRevoke }

func missingPairKernelCapability(have pairKernelCapabilities) error {
	if missing := pairKernelRequired &^ have; missing != 0 {
		return fmt.Errorf("%w: %w (missing capability mask %#x)", errPairKernelUnsupported, errPairKernelCAS, uint16(missing))
	}
	return nil
}

func linuxPairKernelCapability() error {
	return missingPairKernelCapability(linuxPairKernelCapabilities())
}

type linuxPairKernelGate struct {
	closeOnly func(context.Context) error
	execute   pairKernelExecutor
	scope     pairKernelScope
}

func newLinuxPairKernelGate(x *linuxInstance) *linuxPairKernelGate {
	g := &linuxPairKernelGate{}
	if x != nil {
		g.closeOnly = x.closePairKernelGate
	}
	// The current nft implementation supplies only pinned, one-way revoke.
	// It has no atomic executor and cannot enter the grant/renew path.
	return g
}

func (g *linuxPairKernelGate) Capability() error {
	if g == nil {
		return errPairKernelOwner
	}
	if g.execute == nil {
		if g.closeOnly == nil {
			return errPairKernelOwner
		}
		return linuxPairKernelCapability()
	}
	if !g.scope.valid() {
		return errPairKernelOwner
	}
	return missingPairKernelCapability(g.execute.capabilities())
}

func (g *linuxPairKernelGate) GrantUntil(ctx context.Context, until time.Time) error {
	return g.update(ctx, kernelGrant, time.Time{}, until)
}

func (g *linuxPairKernelGate) RenewUntil(ctx context.Context, old, until time.Time) error {
	return g.update(ctx, kernelRenew, old, until)
}

func (g *linuxPairKernelGate) update(ctx context.Context, op pairKernelOperation, old, until time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := g.Capability(); err != nil {
		return err
	}
	if until.IsZero() || (op == kernelRenew && !pairKernelRenewShape(old, until)) {
		return errPairKernelStale
	}
	request := pairKernelRequest{scope: g.scope, operation: op, old: old.UTC(), until: until.UTC()}
	receipt, err := g.execute.apply(ctx, request)
	if ctx.Err() != nil {
		return errors.Join(errPairKernelUncertain, ctx.Err(), err)
	}
	if err != nil {
		if errors.Is(err, errPairKernelStale) || errors.Is(err, errPairKernelRejected) || errors.Is(err, errPairKernelUncertain) {
			return err
		}
		return errors.Join(errPairKernelUncertain, err)
	}
	n := receipt.committedAt
	if receipt.request != request || n.IsZero() || !n.Before(until) ||
		until.Sub(n) > pairTTL || !receipt.cutoff.Equal(until) ||
		(op == kernelRenew && !n.Before(old)) {
		return errPairKernelUncertain
	}
	return nil
}

func (g *linuxPairKernelGate) Revoke(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if g == nil {
		return errPairKernelOwner
	}
	var err error
	if g.execute != nil {
		if !g.scope.valid() {
			return errPairKernelOwner
		}
		if g.execute.capabilities()&kernelConfirmedRevoke == 0 {
			return errPairKernelUnsupported
		}
		err = g.execute.close(ctx, g.scope)
	} else {
		if g.closeOnly == nil {
			return errPairKernelOwner
		}
		err = g.closeOnly(ctx)
	}
	if err != nil {
		return errors.Join(errPairKernelUncertain, err, ctx.Err())
	}
	if err := ctx.Err(); err != nil {
		return errors.Join(errPairKernelUncertain, err)
	}
	return nil
}

// Revocation is a one-way operation. Pin the already-running owner's actual
// namespace through command completion: a recycled netns name must never
// redirect the write to its successor. Any uncertainty is returned so the
// controller can tear down that instance instead of assuming it was revoked.
func (x *linuxInstance) closePairKernelGate(ctx context.Context) error {
	if x == nil || x.driver == nil || x.proc == nil || x.proc.Process == nil || !x.Alive() ||
		!filepath.IsAbs(x.driver.nft) || x.ns == "" || x.ns == "." || x.ns == ".." || filepath.Base(x.ns) != x.ns {
		return errPairKernelOwner
	}
	script, err := leaseRules(x.device.IP, false)
	if err != nil {
		return err
	}
	fd, err := os.Open("/proc/" + strconv.Itoa(x.proc.Process.Pid) + "/ns/net")
	if err != nil {
		return errPairKernelOwner
	}
	defer fd.Close()
	p, err := fd.Stat()
	if err != nil {
		return errPairKernelOwner
	}
	named, err := os.Stat(filepath.Join("/run/netns", x.ns))
	if err != nil || !os.SameFile(p, named) {
		return errPairKernelOwner
	}
	host, err := os.Stat("/proc/self/ns/net")
	if err != nil || os.SameFile(host, p) || !x.Alive() {
		return errPairKernelOwner
	}
	// Only trusted, fixed system locations; never resolve a helper from cwd.
	var helper string
	for _, path := range []string{"/usr/bin/nsenter", "/bin/nsenter", "/usr/sbin/nsenter", "/sbin/nsenter"} {
		s, e := os.Stat(path)
		if e == nil && s.Mode().IsRegular() && s.Mode().Perm()&0111 != 0 {
			helper = path
			break
		}
	}
	if helper == "" {
		return fmt.Errorf("%w: nsenter unavailable", errPairKernelOwner)
	}
	cc, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cc, helper, "--net=/proc/self/fd/3", "--", x.driver.nft, "-f", "-")
	cmd.ExtraFiles = []*os.File{fd}
	cmd.Stdin = strings.NewReader(script)
	if err = cmd.Run(); err != nil {
		return errors.New("pair gate: namespace revoke not confirmed")
	}
	return cc.Err()
}
