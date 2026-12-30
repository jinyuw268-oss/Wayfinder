//go:build linux

package strictproxy

import (
	"context"

	dp "wayfinder/internal/strictpolicy/domainpolicy"
)

// A transport adapter may publish a readout only after independently observing
// the applied rules of its own child. lifetime is the adapter's local ownership
// stamp for the process that produced this sample, not a wire or request value.
// This interface never accepts the desired policy, receipt, config or version.
type linuxAppliedDomainSample struct {
	lifetime <-chan struct{}
	observed domainInstallWitness
}

type linuxAppliedDomainReader interface {
	readAppliedDomain(context.Context) (linuxAppliedDomainSample, error)
}

var _ installedDomainInstance = (*linuxInstance)(nil)

func (x *linuxInstance) ReadLocalDomainInstallation(ctx context.Context) (dp.ActivationKey, uint64, string, bool, bool, error) {
	var empty dp.ActivationKey
	if x == nil || !domainContext(ctx) || !x.Alive() || x.appliedDomain == nil {
		return empty, 0, "", false, false, errDomainOwner
	}
	// Never cache a successful sample across a reload. Alive alone is only a
	// negative gate; neither it nor the launch config can supply a receipt.
	sample, err := x.appliedDomain.readAppliedDomain(ctx)
	w := sample.observed
	if err != nil || !domainContext(ctx) || !x.Alive() || sample.lifetime != x.done ||
		!validDomainKey(w.key) || w.key.Device != x.device.ID ||
		w.key.ActiveNode != string(x.device.Exit.Kind)+":"+x.device.Exit.ID ||
		w.generation == 0 || w.version == "" || !w.installed || !w.healthy {
		return empty, 0, "", false, false, errDomainOwner
	}
	return w.key, w.generation, w.version, w.installed, w.healthy, nil
}
