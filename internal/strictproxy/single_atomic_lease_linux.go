//go:build linux

package strictproxy

import (
	"context"
	"os"
	"path/filepath"
	"time"
)

// Reuse only the kernel transaction and process identity plumbing. This
// plane has no PairController, alternate route, or preflight authority.
func (x *linuxInstance) bindAtomicLease(ctx context.Context) error {
	if x == nil || x.fixed == nil || !x.fixed.p.UseAtomicLease || x.ns != "wfsp-"+x.device.ID || x.atomicPlane != nil || x.atomicRetired || !x.Alive() {
		return errPairKernelOwner
	}
	ns, e := os.Open(filepath.Join("/run/netns", x.ns))
	if e != nil {
		return errPairKernelOwner
	}
	n := &nativePairPlane{b: x.driver, d: x.device, x: x, nsFile: ns}
	x.atomicPlane = n
	if e := n.bindDevice(ctx); e != nil {
		return e
	}
	return nil
}
func (x *linuxInstance) releaseAtomicLease() {
	p := x.atomicPlane
	if p == nil {
		return
	}
	x.atomicRetired = true
	x.atomicUntil = time.Time{}
	_ = p.releaseDevice()
	_ = p.nsFile.Close()
	x.atomicPlane = nil
}
func (x *linuxInstance) revokeAtomicLease(ctx context.Context) error {
	if x.atomicPlane == nil || x.atomicPlane.device == nil {
		return errPairKernelOwner
	}
	x.atomicRetired = true
	x.atomicUntil = time.Time{}
	return x.atomicPlane.gate().Revoke(ctx)
}
func (x *linuxInstance) refreshSingle(ctx context.Context, old, until time.Time) (bool, error) {
	if x.atomicPlane == nil {
		if x.atomicRetired || x.fixed != nil && x.fixed.p.UseAtomicLease {
			return false, errPairKernelOwner
		}
		return false, x.Lease(ctx, true)
	}
	p := x.atomicPlane
	if x.atomicRetired || p.device == nil || x.fixed == nil || !x.fixed.p.UseAtomicLease || x.fixed.p.Device != x.device.ID || x.fixed.p.Node != string(x.device.Exit.Kind)+":"+x.device.Exit.ID || !x.atomicUntil.Equal(old) || !time.Now().Before(until) {
		return false, errPairKernelOwner
	}
	ns, pid, live := p.identity()
	if !live || ns != x.ns || p.d != x.device || ctx.Err() != nil {
		return false, errPairKernelOwner
	}
	gate := p.gate()
	var err error
	if old.IsZero() {
		err = gate.GrantUntil(ctx, until)
	} else {
		if !time.Now().Before(old) || !until.After(old) {
			return false, errPairKernelStale
		}
		err = gate.RenewUntil(ctx, old, until)
	}
	after, child, still := p.identity()
	now := time.Now()
	if err != nil || ctx.Err() != nil || !still || after != ns || child != pid || !now.Before(until) || !old.IsZero() && !now.Before(old) {
		closeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer cancel()
		_ = x.revokeAtomicLease(closeCtx)
		return false, errPairKernelUncertain
	}
	x.atomicUntil = until
	return !old.IsZero(), nil
}
