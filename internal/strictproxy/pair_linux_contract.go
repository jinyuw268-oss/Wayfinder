package strictproxy

import (
	"context"
	"net/netip"
	"wayfinder/internal/model"
)

// PairProbeBinding identifies a dedicated, still-live pair kernel and one exact
// approved local probe inbound. It is not evidence and cannot grant a lease.
type PairProbeBinding struct {
	Device    model.StrictDevice
	Key       PairProbeKey
	Targets   PairProbeTargets
	Namespace string
	KernelPID int
	Inbound   netip.AddrPort
}

// The approved mixed inbounds are distinct from the single-exit fixed sockets.
func pairMixedInbound(leg int, direction string) netip.AddrPort {
	port := uint16(0)
	switch direction {
	case "preflight":
		if leg == 0 || leg == 1 {
			port = 15085 + uint16(leg)
		}
	case "recovery":
		if leg == 0 {
			port = 15085
		}
	case "business":
		if leg == 0 || leg == 1 {
			port = 15087
		}
	}
	if port == 0 {
		return netip.AddrPort{}
	}
	return netip.AddrPortFrom(netip.AddrFrom4([4]byte{127, 0, 0, 1}), port)
}

func pairBindingLeg(d model.StrictDevice, k PairProbeKey, t PairProbeTargets) int {
	if k.Device != d.ID || k.Config != d.Failover.Config || k.Target != t.ID || t.ID != d.Failover.Target || !validLabel(k.Round) {
		return -1
	}
	for i, p := range [2]PairPath{d.Failover.Primary, d.Failover.Standby} {
		if k.Node == p.Node && k.Instance == p.Instance {
			return i
		}
	}
	return -1
}

func (b PairProbeBinding) validMixedBinding() bool {
	leg := pairBindingLeg(b.Device, b.Key, b.Targets)
	return b.KernelPID > 0 && b.Namespace == "wfpp-"+b.Device.ID && leg >= 0 &&
		b.Inbound.IsValid() && b.Inbound == pairMixedInbound(leg, b.Key.Direction)
}

// Only trusted local wiring may install this authority. PinPair must return a
// dedicated transport and independent witness for this binding, never a
// CheckRuntime result, terminal report or namespace-default socket.
type PairLinuxAuthority interface {
	ApprovedTargets(context.Context, model.StrictDevice) (PairProbeTargets, error)
	PinPair(context.Context, PairProbeBinding) (PairLocalProbePin, error)
}

type PairLocalReturnControl interface {
	ReturnPrimary(context.Context, string, uint64) (model.StrictDeviceStatus, error)
}
type pairLocalReturnControl struct {
	manager *manager
	auth    PairLocalReturnAuthorizer
}

func NewLocalPairReturnControl(m *manager, auth PairLocalReturnAuthorizer) (PairLocalReturnControl, error) {
	if m == nil || auth == nil {
		return nil, errPair
	}
	return &pairLocalReturnControl{m, auth}, nil
}
func (c *pairLocalReturnControl) ReturnPrimary(ctx context.Context, id string, gen uint64) (model.StrictDeviceStatus, error) {
	return c.manager.returnPairPrimary(ctx, id, gen, c.auth)
}

type compiledPairGraphs struct{ graphs [2]PairTopology }
type compiledPairGraphsKey struct{}
