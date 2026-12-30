//go:build linux

package strictproxy

import (
	"context"
	"time"

	"wayfinder/internal/model"
	"wayfinder/internal/ports"
	"wayfinder/internal/remote/changeplan"
)

// An atomic profile belongs to exactly one device and exit. Matching only
// the new exit would silently select the ordinary firewall on a path change.
func (b *ProductMaintenanceBackend) permitsProbe(d model.StrictDevice) bool {
	source, _ := ports.Lookup[LocalRoundAuthority](b.hub)
	root, _ := source.(*linuxRoundAuthority)
	profile := root.deviceProfile(d.ID)
	return profile == nil || !profile.p.UseAtomicLease || profile.p.Node == string(d.Exit.Kind)+":"+d.Exit.ID
}

// A closing session may use a fresh background context for its last sweep.
// Preserve its cancellation deadline but never lose the local fixed profile.
func (b *ProductMaintenanceBackend) startProbe(ctx context.Context, d model.StrictDevice, cfg kernelConfig) (instance, error) {
	if !b.permitsProbe(d) {
		return nil, changeplan.ErrDenied
	}
	if b.hub != nil {
		ctx = ports.WithHub(ctx, b.hub)
	}
	return b.m.backend.Start(ctx, d, cfg)
}

// A newly bound kernel gate starts closed. Revoke is terminal, so it is
// unsuitable for testing that a private, never-granted trial remains closed.
// Only the manager under its own lock can grant or retire this descriptor.
func productProbeClosed(ctx context.Context, test instance) bool {
	if test == nil || ctx.Err() != nil || !test.Alive() {
		return false
	}
	x, linux := test.(*linuxInstance)
	if !linux || (x.atomicPlane == nil && !x.atomicRetired && (x.fixed == nil || !x.fixed.p.UseAtomicLease)) {
		return test.Lease(ctx, false) == nil
	}
	p := x.atomicPlane
	if p == nil || p.x != x || p.d != x.device || p.b == nil || p.b != x.driver || p.device == nil || p.gate().Capability() != nil ||
		x.atomicRetired || !x.atomicUntil.IsZero() || x.ns != "wfsp-"+x.device.ID ||
		x.fixed == nil || !x.fixed.p.UseAtomicLease || x.fixed.forDevice(x.device.ID, string(x.device.Exit.Kind)+":"+x.device.Exit.ID) != x.fixed {
		return false
	}
	ns, _, valid := p.identity()
	return valid && ns == x.ns && ctx.Err() == nil
}

// The persistent seal must already have been installed and verified. Grant
// through the same path as reconciliation and retain its exact cutoff for CAS.
// On any failure the caller disposes the entire trial and restores the hold.
func (b *ProductMaintenanceBackend) activateProbe(ctx context.Context, t productTrial, receipt string) *observed {
	if !productOperationID.MatchString(receipt) || t.device.Paused || t.probe == nil || !t.probe.Alive() || ctx.Err() != nil || !b.permitsProbe(t.device) {
		return nil
	}
	if x, ok := t.probe.(*linuxInstance); ok {
		if x.device != t.device || (b.hub != nil && activeFixedAuthority(ports.WithHub(ctx, b.hub), t.device) != x.fixed) {
			return nil
		}
	}
	v := &observed{session: t.probe, config: t.next, view: emptyStatus(t.device, true), productReceipt: receipt}
	until := b.m.now().UTC().Add(leaseSeconds * time.Second)
	continuous, err := refreshSingleLease(ctx, v, until)
	if err != nil || continuous || ctx.Err() != nil || !t.probe.Alive() || !b.m.now().Before(until) {
		return nil
	}
	v.lease = until
	b.m.recordFieldGrant(v)
	return v
}
