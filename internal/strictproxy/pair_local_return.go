package strictproxy

import (
	"context"
	"slices"
	"wayfinder/internal/model"
)

// Accepted only from a separately provisioned trusted local control surface.
// It must authenticate a fresh owner confirmation for this exact device
// and persistent seal; neither the normal settings API nor report actions
// are a valid caller. No stock HTTP or command handler is wired to it.
type PairReturnAuthorization struct {
	Device     string
	Generation uint64
	Seal       string
}
type PairLocalReturnAuthorizer interface {
	VerifyLocalReturn(context.Context, PairReturnAuthorization) error
}

func (m *manager) returnPairPrimary(ctx context.Context, id string, generation uint64, auth PairLocalReturnAuthorizer) (model.StrictDeviceStatus, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if ctx.Err() != nil || auth == nil || generation == 0 {
		return model.StrictDeviceStatus{}, errPair
	}
	doc, e := m.store.Load(ctx)
	if e != nil {
		return model.StrictDeviceStatus{}, errPair
	}
	i := findDevice(doc.StrictDevices, id)
	if i < 0 {
		return model.StrictDeviceStatus{}, errPair
	}
	d := doc.StrictDevices[i]
	v := m.entries[id]
	normalized, nerr := normalize(d.StrictDeviceInput)
	if nerr != nil || normalized != d.StrictDeviceInput || !idPattern.MatchString(id) || conflict(d, doc.StrictDevices) || d.Failover.Config != generation || d.Paused || !d.UpstreamConfirmed || v == nil || v.pair == nil || v.pair.cfg != d.Failover {
		return model.StrictDeviceStatus{}, errPair
	}
	if _, ok := m.backend.(PairOwnerBackend); !ok {
		return model.StrictDeviceStatus{}, errPair
	}
	items, e := readGuard(m.path)
	if e != nil || !slices.ContainsFunc(items, func(i identity) bool { return i.allows(d, v, m.now()) }) || !m.backend.GuardPresent(ctx, items) {
		return model.StrictDeviceStatus{}, errPair
	}
	// This verifies the local privilege before attempting any measurement.
	want := PairReturnAuthorization{Device: id, Generation: generation, Seal: identityOf(d).Config}
	if auth.VerifyLocalReturn(ctx, want) != nil || ctx.Err() != nil {
		return model.StrictDeviceStatus{}, errPair
	}
	nodes, e := m.nodes.Nodes(ctx)
	if e != nil || !approvedInventory(d.Failover, nodes) {
		v.stop(ctx)
		m.invalidate(id)
		return model.StrictDeviceStatus{}, errPair
	}
	fresh, e := m.store.Load(ctx)
	if e != nil {
		return model.StrictDeviceStatus{}, errPair
	}
	i = findDevice(fresh.StrictDevices, id)
	if i < 0 || fresh.StrictDevices[i] != d || fresh.Revision != doc.Revision {
		return model.StrictDeviceStatus{}, errPair
	}
	m.invalidate(id)
	defer m.trigger()
	p := emptyStatus(d, true)
	paintPairStatus(v, &p, v.pair.ReturnPrimary(ctx, true), m.now())
	if p.State == model.StrictReady {
		m.recordFieldGrant(v)
	} else {
		v.fieldGeneration = 0
	}
	v.view = p
	if p.State != model.StrictReady || p.Failover.Active != d.Failover.Primary.Node {
		return p, errPair
	}
	return p, nil
}
