package strictproxy

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"net/netip"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"wayfinder/internal/model"
	"wayfinder/internal/ports"
)

// Private calls can be implemented only by locally provisioned service owners.
// The wire does not carry credentials, node outbound JSON or administrative sessions.
type privatePeer interface {
	Call(context.Context, string, any, any) error
}
type ProtectionDrills interface {
	Call(context.Context, string, any, any) error
}

type PairReview struct {
	peer         privatePeer
	device, node string
	expected     netip.Addr
	targets      PairProbeTargets
	mu           sync.Mutex
	approval     *PairAuthorityApproval
	busy         atomic.Bool
}

// ApprovedCheckScope limits UI eligibility to the exact two approved paths.
// The runtime additionally requires the currently selected business instance.
func (r *PairReview) ApprovedCheckScope(device, node string) bool {
	a, e := r.CurrentPairApproval(context.Background(), device)
	return e == nil && (node == "pair:"+a.device.Failover.Primary.Node || node == "pair:"+a.device.Failover.Standby.Node)
}

func (r *PairReview) retire(id string) {
	if r == nil || r.device != id {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.approval.Retire()
	r.approval = nil
}
func (r *PairReview) CurrentPairApproval(ctx context.Context, id string) (*PairAuthorityApproval, error) {
	if r == nil || ctx == nil || ctx.Err() != nil || id != r.device {
		return nil, errPair
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	a := r.approval
	if a == nil || a.life.Load() || !time.Now().Before(a.expires) {
		a.Retire()
		r.approval = nil
		return nil, errPair
	}
	return a, nil
}

type pairDecision struct {
	Action        model.StrictDeviceAction
	Before, After model.StrictDevice
	Targets       PairProbeTargets
	Issued        time.Time
}
type signedDecision struct {
	Digest    [32]byte
	Confirmed bool
	At, Until time.Time
}
type pairReturnPermit struct {
	owner   *PairReview
	current *PairAuthorityApproval
	want    PairReturnAuthorization
	until   time.Time
	spent   atomic.Bool
}
type returnPermitKey struct{}

func (r *PairReview) VerifyLocalReturn(ctx context.Context, w PairReturnAuthorization) error {
	permit, _ := ctx.Value(returnPermitKey{}).(*pairReturnPermit)
	a, e := r.CurrentPairApproval(ctx, w.Device)
	if e != nil || permit == nil || permit.owner != r || a != permit.current || w != permit.want || !time.Now().Before(permit.until) || !permit.spent.CompareAndSwap(false, true) {
		return errPair
	}
	return nil
}

// Do not hold a manager, store or lease lock while a person reads a proposal.
// The peer must obtain a new local confirmation, bound to both device versions.
func (r *PairReview) confirm(ctx context.Context, op model.StrictDeviceAction, before, after model.StrictDevice) (time.Time, error) {
	q := pairDecision{op, before, after, r.targets, time.Now().UTC()}
	body, e := json.Marshal(q)
	if e != nil {
		return time.Time{}, errPair
	}
	digest := sha256.Sum256(body)
	var reply signedDecision
	verb := "review"
	if op == model.StrictPairReturn {
		verb = "return"
	}
	if r.peer.Call(ctx, verb, struct {
		Decision pairDecision
		Digest   [32]byte
	}{q, digest}, &reply) != nil || !reply.Confirmed || reply.Digest != digest {
		return time.Time{}, errPair
	}
	now := time.Now()
	if ctx.Err() != nil || reply.At.Before(q.Issued) || reply.At.After(now) || now.Sub(q.Issued) > time.Minute || !now.Before(reply.Until) || reply.Until.After(reply.At.Add(24*time.Hour)) {
		return time.Time{}, errPair
	}
	if op != model.StrictPairReview && reply.Until.After(reply.At.Add(time.Minute)) {
		return time.Time{}, errPair
	}
	return reply.Until, nil
}
func freshPairID() uint64 {
	var buf [8]byte
	rand.Read(buf[:])
	// IDs cross the Web boundary, so they must be exactly representable by JavaScript.
	return 1 + binary.BigEndian.Uint64(buf[:])%((1<<53)-1)
}
func (r *PairReview) proposal(d model.StrictDevice, p model.StrictPairProposal, nodes []ports.NodeDefinition) (model.StrictDevice, error) {
	if !d.UpstreamConfirmed || d.Paused || p.Failures < 2 || p.Recoveries < 3 || p.StableSeconds < 60 || (r.expected.IsValid() && p.Expected != r.expected.String()) || r.node != "node:"+p.Primary {
		return d, errPair
	}
	plan := PairSpec{Version: 1, Config: freshPairID(), Target: r.targets.ID, Expected: p.Expected, AutoReturn: p.AutoReturn, Failures: p.Failures, Recoveries: p.Recoveries, StableSeconds: p.StableSeconds}
	if plan.Config == d.Failover.Config {
		return d, errPair
	}
	for i, path := range []*PairPath{&plan.Primary, &plan.Standby} {
		name := [2]string{p.Primary, p.Standby}[i]
		port := [2]uint16{p.PrimaryPort, p.StandbyPort}[i]
		for _, n := range nodes {
			if n.Node.ID != name {
				continue
			}
			if path.Node != "" || n.Port != int(port) || n.Endpoint {
				return d, errPair
			}
			seal := sha256.Sum256(n.Outbound)
			*path = PairPath{Node: name, Instance: freshPairID(), Seal: hex.EncodeToString(seal[:]), Protocol: [2]string{"vless-reality", "hysteria2"}[i], Server: n.Server, Port: port}
		}
	}
	d.Exit = model.ExitRef{Kind: model.RefNode, ID: p.Primary}
	d.Failover = plan
	if !validPairApproval(d, r.targets) || !approvedInventory(plan, nodes) {
		return d, errPair
	}
	for _, leg := range []PairPath{plan.Primary, plan.Standby} {
		if _, e := CompilePairTopology(d, nodes, leg.Node, r.targets); e != nil {
			return d, errPair
		}
	}
	return d, nil
}

func (m *manager) reviewPairAction(ctx context.Context, id string, req model.StrictActionRequest) (model.StrictDeviceStatus, error) {
	var zero model.StrictDeviceStatus
	deny := model.NewError(model.CodeConflict, "主备操作未获本机确认，或设备、节点版本和保护状态已有变化")
	r := m.pairReview
	if r == nil || id != r.device || req.Confirm != "" || (req.Action == model.StrictPairReview) != (req.Pair != nil) || !r.busy.CompareAndSwap(false, true) {
		return zero, deny
	}
	defer r.busy.Store(false)
	doc, e := m.store.Load(ctx)
	if e != nil {
		return zero, deny
	}
	i := findDevice(doc.StrictDevices, id)
	if i < 0 {
		return zero, notFound()
	}
	before := doc.StrictDevices[i]
	next := before
	if before.Failover.Config != req.Generation || (req.Action != model.StrictPairReview && req.Generation == 0) || conflict(before, doc.StrictDevices) {
		return zero, deny
	}
	norm, e := normalize(before.StrictDeviceInput)
	if e != nil || norm != before.StrictDeviceInput {
		return zero, deny
	}
	var grant *PairAuthorityApproval
	switch req.Action {
	case model.StrictPairReview:
		nodes, err := m.nodes.Nodes(ctx)
		if err != nil {
			return zero, deny
		}
		next, e = r.proposal(before, *req.Pair, nodes)
		if e != nil {
			return zero, bad("pair", "核对两条线路、同一服务器、协议、端口、预期出口和阈值")
		}
	case model.StrictPairWithdraw:
		next.Paused = true
	case model.StrictPairLeave:
		// Exiting the pair is not implicit permission to start the ordinary exit.
		next.Paused = true
		next.Failover = PairSpec{}
	case model.StrictPairReturn:
		grant, e = r.CurrentPairApproval(ctx, id)
		if e != nil || grant.device != before || m.pairReturn == nil {
			return zero, deny
		}
	default:
		return zero, deny
	}
	until, e := r.confirm(ctx, req.Action, before, next)
	if e != nil {
		return zero, deny
	}
	if req.Action == model.StrictPairReturn {
		permit := &pairReturnPermit{owner: r, current: grant, want: PairReturnAuthorization{Device: id, Generation: req.Generation, Seal: identityOf(before).Config}, until: until}
		out, e := m.pairReturn.ReturnPrimary(context.WithValue(ctx, returnPermitKey{}, permit), id, req.Generation)
		if e != nil {
			return zero, deny
		}
		return out, nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	fresh, e := m.store.Load(ctx)
	if e != nil || fresh.Revision != doc.Revision || i >= len(fresh.StrictDevices) || fresh.StrictDevices[i] != before || !time.Now().Before(until) {
		return zero, deny
	}
	items, e := readGuard(m.path)
	if e != nil || !slices.ContainsFunc(items, func(v identity) bool { return v == identityOf(before) }) || !m.backend.GuardPresent(ctx, items) {
		return zero, deny
	}
	if v := m.entries[id]; v != nil && (v.domain.required || v.domain.uncertain || v.productReceipt != "") {
		return zero, deny
	}
	if req.Action == model.StrictPairReview {
		nodes, err := m.nodes.Nodes(ctx)
		if err != nil || !approvedInventory(next.Failover, nodes) {
			return zero, deny
		}
		grant, e = NewPairAuthorityApproval(next, r.targets, until)
		if e != nil {
			return zero, deny
		}
	}
	out, e := m.saveCheckedChange(ctx, next, &before)
	if e != nil || !time.Now().Before(until) || ctx.Err() != nil {
		grant.Retire()
		return zero, deny
	}
	if grant != nil {
		r.mu.Lock()
		r.approval = grant
		r.mu.Unlock()
	}
	return out, nil
}
