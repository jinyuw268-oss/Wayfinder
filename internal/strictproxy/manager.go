package strictproxy

import (
	"context"
	"crypto/sha256"
	"errors"
	"net/netip"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"wayfinder/internal/model"
	"wayfinder/internal/ports"
	"wayfinder/internal/settings"
	"wayfinder/internal/strictchecks"
	"wayfinder/internal/strictpolicy/domainpolicy"
)

// trialBlock ties a read-only block observation to a live, isolated trial.
// A persisted hold by itself cannot recreate this evidence after restart.
type trialBlock struct {
	id       string
	device   model.StrictDevice
	revision int64
	probe    instance
}

type observed struct {
	trialBlock      *trialBlock
	failedHop       *hopFailure
	pairEvents      []model.StrictPairEvent
	pair            *PairController
	session         instance
	config          [sha256.Size]byte
	view            model.StrictDeviceStatus
	lease           time.Time
	fieldGeneration uint64
	revocation      leaseRevocation
	domain          domainRuntimeState
	// A product receipt is not a firewall authorization after restart or a
	// partial activation. Only this exact checked live instance may renew.
	productReceipt string
}

// leaseRevocation remembers the last withdrawn grant so a check bound to it
// can say why it is no longer current. current holds until a newer grant.
type leaseRevocation struct {
	through uint64
	cause   error
	current bool
}

// revokeFieldGrant ends the current grant after its lease was withdrawn.
// Generations are never reused, so every grant up to this one stays ended.
func (v *observed) revokeFieldGrant(cause error) {
	if v.fieldGeneration != 0 {
		v.revocation = leaseRevocation{through: v.fieldGeneration, cause: cause, current: true}
		v.fieldGeneration = 0
	}
}

func (v *observed) hasLiveProductLease(receipt string, now time.Time) bool {
	return v != nil && receipt != "" && v.productReceipt == receipt &&
		v.session != nil && v.session.Alive() && now.Before(v.lease)
}

type snapshot struct {
	view model.StrictDeviceList
	ends map[string]time.Time
}

type cachedIP struct {
	ip      netip.Addr
	expires time.Time
}

type manager struct {
	pairReview         *PairReview
	pairReturn         PairLocalReturnControl
	store              settings.Store
	nodes              ports.NodeSource
	backend            backend
	path               string
	now                func() time.Time
	resolve            resolveHost
	domainSource       domainActivationSource
	domainValidate     domainKernelValidator
	domainWitness      domainWitnessReader
	domainSerial       uint64
	domainReservations map[string]domainpolicy.ActivationKey

	checkReads  chan struct{} // serialize short snapshot pins, never network I/O
	mu          sync.Mutex    // all configuration changes and reconciliation epochs
	entries     map[string]*observed
	fieldMu     sync.Mutex // serializes only cross-device field grant generations
	fieldSerial uint64
	view        atomic.Pointer[snapshot]
	kick        chan struct{}

	dnsMu    sync.Mutex
	resolved map[string]cachedIP
}

func newManager(store settings.Store, nodes ports.NodeSource, b backend, guard string) *manager {
	m := &manager{store: store, nodes: nodes, backend: b, path: guard, now: time.Now,
		entries: map[string]*observed{}, checkReads: make(chan struct{}, 1), kick: make(chan struct{}, 1), resolved: map[string]cachedIP{}}
	m.resolve = m.resolveCached
	return m
}

func (m *manager) resolveCached(ctx context.Context, host string) (netip.Addr, error) {
	now := m.now()
	m.dnsMu.Lock()
	last := m.resolved[host]
	m.dnsMu.Unlock()
	if now.Before(last.expires) {
		return last.ip, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 1800*time.Millisecond)
	defer cancel()
	ip, err := lookupIPv4(ctx, host)
	if err == nil {
		m.dnsMu.Lock()
		if len(m.resolved) > 64 {
			clear(m.resolved)
		}
		m.resolved[host] = cachedIP{ip: ip, expires: now.Add(time.Minute)}
		m.dnsMu.Unlock()
	}
	return ip, err
}

func (m *manager) trigger() {
	select {
	case m.kick <- struct{}{}:
	default:
	}
}

func (m *manager) run(ctx context.Context) {
	ticker := time.NewTicker(4 * time.Second)
	defer ticker.Stop()
	defer func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		c, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		var wg sync.WaitGroup
		for _, v := range m.entries {
			wg.Go(func() { v.stop(c) })
		}
		wg.Wait()
	}()
	for {
		m.reconcile(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-m.kick:
		}
	}
}

func (m *manager) list() model.StrictDeviceList {
	s := m.view.Load()
	if s == nil {
		return model.StrictDeviceList{Supported: m.backend.Supported(), Message: "正在核对独立保护服务", Devices: []model.StrictDeviceStatus{}}
	}
	out := s.view
	out.PairReview = m.pairReview != nil
	out.Devices = slices.Clone(s.view.Devices)
	for i := range out.Devices {
		p := &out.Devices[i]
		if p.State == model.StrictReady && !m.now().Before(s.ends[p.Device.ID]) {
			p.State, p.Message, p.ExitIP = model.StrictBlocked, "健康放行已到期，保持阻断", ""
			p.DomainStats = nil
			if p.Failover != nil {
				v := *p.Failover
				v.Before, v.After, v.Retest = v.Active, "", ""
				v.Active = ""
				v.Blocked = true
				v.Reason = "lease-expired"
				v.BlockedMillis = blockedDuration(m.now(), s.ends[p.Device.ID]).Milliseconds()
				p.ExitName = ""
				p.LastCheck = nil
				p.Failover = &v
			}
		}
	}
	return out
}

func emptyStatus(d model.StrictDevice, guard bool) model.StrictDeviceStatus {
	p := model.StrictDeviceStatus{
		Device: d, State: model.StrictBlocked, ResidentGuard: guard, GatewayMAC: gatewayMAC(d.ID),
		Message: "等待指定出口通过检查",
	}
	if d.Paused {
		p.State, p.Message = model.StrictPaused, "已暂停，未解除保护"
	}
	return p
}

func (m *manager) installGuard(ctx context.Context, entries []identity, persist bool) error {
	raw, err := guardRules(entries)
	if err != nil {
		return err
	}
	if persist {
		if err = writeSecret(m.path, raw, 0600); err != nil {
			return errors.New("无法保存持久防火墙规则")
		}
	}
	return m.backend.InstallGuard(ctx, raw)
}

func reconcileIDs(config []model.StrictDevice, saved []identity) ([]identity, error) {
	out := slices.Clone(saved)
	for _, d := range config {
		p := identityOf(d)
		i := slices.IndexFunc(out, func(o identity) bool { return o.ID == d.ID })
		if i < 0 {
			p.Config = "" // a recovered device may be blocked but not automatically opened
			out = append(out, p)
		} else if !out[i].sameDevice(p) {
			return nil, errors.New("设备的身份与持久防火墙不一致；需要先确认解除旧保护")
		}
	}
	if _, err := guardRules(out); err != nil {
		return nil, err
	}
	return out, nil
}

// Preflight only known device IDs and never hold the manager mutex across
// persistent fence work. The following reconciliation reloads settings;
// any new identity that missed preflight is blocked, not presumed absent.
func (m *manager) primeDomainDevices(ctx context.Context) {
	m.mu.Lock()
	owner, ok := m.domainSource.(*domainOwner)
	m.mu.Unlock()
	if !ok || owner == nil || owner.fence == nil || m.store == nil {
		return
	}
	bounded, cancel := context.WithTimeout(ctx, 750*time.Millisecond)
	defer cancel()
	doc, err := m.store.Load(bounded)
	if err != nil || doc == nil {
		return
	}
	for _, d := range doc.StrictDevices {
		if bounded.Err() != nil {
			break
		}
		_ = owner.primeDomainDevice(bounded, d.ID)
	}
}

func (m *manager) reconcile(ctx context.Context) {
	m.primeDomainDevices(ctx)
	m.mu.Lock()
	defer m.mu.Unlock()
	s := &snapshot{view: model.StrictDeviceList{Supported: m.backend.Supported(), Devices: []model.StrictDeviceStatus{}},
		ends: map[string]time.Time{}}
	defer m.view.Store(s)
	doc, docErr := m.store.Load(ctx)
	items, guardErr := readGuard(m.path)
	if !m.backend.Supported() {
		s.view.Message = errUnsupported.Error()
	} else if guardErr != nil {
		s.view.Message = guardErr.Error()
	} else {
		joined := items
		if docErr == nil {
			joined, guardErr = reconcileIDs(doc.StrictDevices, items)
		}
		if guardErr == nil {
			if len(joined) != len(items) {
				guardErr = m.installGuard(ctx, joined, true)
			} else if len(items) > 0 && !m.backend.GuardPresent(ctx, items) {
				guardErr = m.installGuard(ctx, items, false)
			}
			if guardErr == nil {
				items = joined
				s.view.GuardHealthy = len(items) == 0 || m.backend.GuardPresent(ctx, items)
			}
		}
		if guardErr != nil {
			s.view.Message = guardErr.Error()
		} else if !s.view.GuardHealthy {
			s.view.Message = "无法核验 OpenWrt 本地阻断；不放行设备"
		}
	}
	configured := map[string]bool{}
	if docErr != nil {
		s.view.Message = "设置无法读取；仍保留已有的独立防火墙阻断"
		doc = &settings.Document{}
	}
	var nodes []ports.NodeDefinition
	var nodesErr error
	if s.view.GuardHealthy && len(doc.StrictDevices) > 0 {
		nodes, nodesErr = m.nodes.Nodes(ctx)
	}
	var wg sync.WaitGroup
	for _, d := range doc.StrictDevices {
		if configured[d.ID] {
			continue
		}
		configured[d.ID] = true
		v := m.entries[d.ID]
		if v == nil {
			v = &observed{}
			m.entries[d.ID] = v
		}
		guard := s.view.GuardHealthy
		authorized := slices.ContainsFunc(items, func(i identity) bool { return i.allows(d, v, m.now()) })
		wg.Go(func() { m.step(ctx, doc, d, nodes, nodesErr, guard, authorized, v) })
	}
	// Retire unconfigured instances while keeping the exact domain fence.
	// Re-adding the same ID must not make an unacknowledged revoke disappear.
	var retiring []string
	for id, v := range m.entries {
		if !configured[id] {
			if m.pairReview != nil {
				m.pairReview.retire(id)
			}
			retiring = append(retiring, id)
			wg.Go(func() { v.stop(ctx) })
		}
	}
	wg.Wait()
	for _, id := range retiring {
		if v := m.entries[id]; !v.domain.required && !v.domain.uncertain && !v.domain.fenceUnknown {
			delete(m.entries, id)
		}
	}
	seen := map[string]bool{}
	for _, d := range doc.StrictDevices {
		if !seen[d.ID] {
			seen[d.ID] = true
			v := m.entries[d.ID]
			// Paused terminals have no egress health sample. Report only the
			// verified time of the independent block, never a successful exit.
			if d.Paused && s.view.GuardHealthy && ctx.Err() == nil && m.pausedGuardObserved(doc, d, items, v) {
				at := m.now().UTC()
				v.view.LastCheck = &at
			}
			if v.trialBlock != nil && s.view.GuardHealthy && ctx.Err() == nil {
				m.observeTrialBlock(doc, d, items, v)
			}
			if v.failedHop != nil {
				v.failedHop.published = s
			}
			s.view.Devices = append(s.view.Devices, v.view)
			s.ends[d.ID] = v.lease
		}
	}
	for _, p := range items {
		if !configured[p.ID] {
			s.view.Devices = append(s.view.Devices, orphanStatus(p, s.view.GuardHealthy))
		}
	}
}

// A maintenance trial cannot replace a managed or uncertain domain policy
// with a bare kernel, even when the terminal itself is currently paused.
// Caller holds m.mu. The owner check reads only its already primed state.
func (m *manager) unmanagedPath(d model.StrictDevice, revision int64) bool {
	if v := m.entries[d.ID]; v != nil && (v.domain.required || v.domain.uncertain || v.domain.fenceUnknown || v.domain.receipt.Installed) {
		return false
	}
	if m.domainSource == nil {
		return true
	}
	o, ok := m.domainSource.(*domainOwner)
	if !ok || o == nil || revision < 1 {
		return false
	}
	node := string(d.Exit.Kind) + ":" + d.Exit.ID
	_, required, _ := o.DomainSelectedKey(d.ID, node, uint64(revision))
	return !required && o.domainLegacyCurrent(d.ID, node, uint64(revision))
}

func (m *manager) pausedGuardObserved(doc *settings.Document, d model.StrictDevice, items []identity, v *observed) bool {
	if v == nil || v.view.Device != d || v.view.State != model.StrictPaused || !v.view.ResidentGuard ||
		v.session != nil || v.pair != nil || !v.lease.IsZero() || v.productReceipt != "" ||
		!idPattern.MatchString(d.ID) || conflict(d, doc.StrictDevices) || !m.unmanagedPath(d, doc.Revision) {
		return false
	}
	if normalized, err := normalize(d.StrictDeviceInput); err != nil || normalized != d.StrictDeviceInput {
		return false
	}
	want := identityOf(d)
	return slices.ContainsFunc(items, func(item identity) bool {
		return item == want || item.sameDevice(want) && item.MaintenanceHold != "" && item.validSeal()
	})
}

// Called with m.mu held only after GuardPresent checked this exact list.
// LastCheck dates the independent block, never a successful egress check.
func (m *manager) observeTrialBlock(doc *settings.Document, d model.StrictDevice, items []identity, v *observed) bool {
	h := v.trialBlock
	if h == nil || h.device != d || h.revision != doc.Revision || h.probe == nil || !h.probe.Alive() ||
		d.Paused || d.Failover != (model.StrictPairPlan{}) || !d.UpstreamConfirmed ||
		v.session != nil || v.pair != nil || !v.lease.IsZero() || v.productReceipt != "" ||
		!idPattern.MatchString(d.ID) || conflict(d, doc.StrictDevices) || !m.unmanagedPath(d, doc.Revision) {
		return false
	}
	if normalized, err := normalize(d.StrictDeviceInput); err != nil || normalized != d.StrictDeviceInput {
		return false
	}
	want := identityOf(d)
	if !slices.ContainsFunc(items, func(item identity) bool {
		return item.sameDevice(want) && item.MaintenanceHold == h.id && h.id != "" && item.validSeal()
	}) {
		return false
	}
	at := m.now().UTC()
	v.view = emptyStatus(d, true)
	v.view.LastCheck = &at
	v.view.Message = "正在核对候选出口。终端保持阻断。"
	return true
}

func orphanStatus(p identity, guard bool) model.StrictDeviceStatus {
	return model.StrictDeviceStatus{
		Device: model.StrictDevice{ID: p.ID, Paused: true, StrictDeviceInput: model.StrictDeviceInput{
			Name: "只保留阻断的设备", IP: p.IP, MAC: p.MAC, Exit: model.ExitRef{Kind: model.RefReject}, KeyCheck: model.StrictVerifyTLS}},
		State: model.StrictGuardOnly, ResidentGuard: guard, GatewayMAC: gatewayMAC(p.ID),
		Message: "没有可加载的设备设置；不会自动取消阻断。可核对后显式解除保护。",
	}
}

func (v *observed) stop(ctx context.Context) {
	v.failedHop = nil
	if v.pair != nil && v.domain.required {
		_ = v.retireManagedDomainPair(ctx)
	} else if v.pair != nil {
		v.pair.Close(ctx)
		v.pair = nil
	}
	if v.session != nil && v.domain.required {
		_ = v.retireManagedDomain(ctx)
	} else if v.session != nil {
		c, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		v.session.Close(c)
		cancel()
	}
	v.session, v.lease = nil, time.Time{}
	v.productReceipt = ""
	v.config = [sha256.Size]byte{}
}

func (m *manager) step(ctx context.Context, doc *settings.Document, d model.StrictDevice, nodes []ports.NodeDefinition,
	nodesErr error, guard, authorized bool, v *observed) {
	p := emptyStatus(d, guard)
	if m.pairReview != nil {
		if a, e := m.pairReview.CurrentPairApproval(ctx, d.ID); e == nil && (a.device != d || !authorized || !guard || nodesErr != nil) {
			m.pairReview.retire(d.ID)
		}
	}
	v.failedHop = nil
	defer func() { v.view = p }()
	cfg, err := normalize(d.StrictDeviceInput)
	switch {
	case !guard:
		v.stop(ctx)
		p.Message = "独立防火墙未核验；不会启动或放行"
		return
	case !authorized:
		v.stop(ctx)
		p.Message = "设置与上次确认不一致；保持阻断。请核对设备设置后保存"
		return
	case err != nil || cfg != d.StrictDeviceInput || !idPattern.MatchString(d.ID) || conflict(d, doc.StrictDevices):
		v.stop(ctx)
		p.Message = "设备的持久化配置无效；保持阻断"
		return
	case d.Paused:
		v.stop(ctx)
		return
	case !d.UpstreamConfirmed:
		v.stop(ctx)
		p.Message = "请先完成爱快侧的 DHCP、DNS 和防直连保护并手动确认"
		return
	case nodesErr != nil:
		v.stop(ctx)
		p.Message = "当前节点清单不可读取；保持阻断"
		return
	}
	// A manual observation belongs to the same healthy, live instance.
	// A stopped instance must not seed the next one's reported exit.
	if d.Failover == (model.StrictPairPlan{}) && v.view.Device == d && v.view.State == model.StrictReady &&
		v.session != nil && m.now().Before(v.lease) {
		p.ExitIP, p.LastCheck = v.view.ExitIP, v.view.LastCheck
	}
	if m.stepDomainAdmission(ctx, doc, d, nodes, v, &p) {
		return
	}
	legacyCurrent := func() bool {
		owner, ok := m.domainSource.(*domainOwner)
		if !ok {
			return true // preserve the original, owner-free backend
		}
		if owner.domainLegacyCurrent(d.ID, string(d.Exit.Kind)+":"+d.Exit.ID, uint64(doc.Revision)) {
			return true
		}
		v.domain.required = true
		_ = v.retireManagedDomainPair(ctx)
		_ = v.retireManagedDomain(ctx)
		p.ExitIP, p.LastCheck, p.Online = "", nil, false
		p.Message = "当前设备域名规则状态已变化；停止普通通路"
		return false
	}
	if d.Failover != (model.StrictPairPlan{}) {
		if legacyCurrent() {
			m.stepPair(ctx, d, nodes, v, &p)
		}
		return
	}
	if v.pair != nil {
		v.stop(ctx)
	}
	k, err := buildConfig(ctx, doc, d, nodes, m.resolve)
	if err != nil {
		maintenance := v.productReceipt != ""
		v.stop(ctx)
		p.Message, p.ExitIP, p.LastCheck = err.Error(), "", nil
		if !maintenance {
			m.recordFailedHop(ctx, doc, v, &p, err)
		}
		return
	}
	p.ExitName = k.exitName
	sum := sha256.Sum256(k.json)
	if v.productReceipt != "" && (sum != v.config || !v.hasLiveProductLease(v.productReceipt, m.now())) {
		v.stop(ctx)
		p.ExitIP, p.LastCheck = "", nil
		p.Message = "verified maintenance lease lost; trusted local review required"
		return
	}
	if v.session != nil && (!v.session.Alive() || sum != v.config) {
		v.stop(ctx)
		p.ExitIP, p.LastCheck = "", nil
	}
	if !legacyCurrent() {
		return
	}
	if v.session == nil {
		v.session, err = m.backend.Start(ctx, d, k)
		if err != nil {
			p.Message = err.Error()
			return
		}
		v.config = sum
	}
	_, err = v.session.Check(ctx, false)
	at := m.now().UTC()
	p.LastCheck, p.Online = &at, v.session.Online(ctx)
	if v.productReceipt != "" && (err != nil || !v.hasLiveProductLease(v.productReceipt, m.now())) {
		if err != nil {
			v.revokeFieldGrant(strictchecks.ErrLeaseRevoked)
		} else {
			v.revokeFieldGrant(strictchecks.ErrLeaseUnconfirmed)
		}
		v.stop(ctx)
		p.ExitIP = ""
		p.Message = "maintenance lease could not be reverified; trusted local review required"
		return
	}
	if err != nil {
		p.Message, p.ExitIP = err.Error(), ""
		v.revokeFieldGrant(strictchecks.ErrLeaseRevoked)
		if err := v.session.Lease(ctx, false); err != nil {
			v.stop(ctx)
		}
		v.lease = time.Time{}
		return
	}
	if !legacyCurrent() {
		return
	}
	continuous, err := refreshSingleLease(ctx, v, at.Add(leaseSeconds*time.Second))
	if err != nil {
		p.Message, p.ExitIP = err.Error(), ""
		v.revokeFieldGrant(strictchecks.ErrLeaseUnconfirmed)
		v.stop(ctx)
		return
	}
	if !legacyCurrent() {
		return
	}
	v.lease = at.Add(leaseSeconds * time.Second)
	if !continuous || v.fieldGeneration == 0 {
		m.recordFieldGrant(v)
	}
	p.State, p.Message = model.StrictReady, "本地防火墙与指定出口已通过检查；爱快侧为手动确认"
}

func (m *manager) require() error {
	if !m.backend.Supported() {
		return model.NewError(model.CodeNotSupported, errUnsupported.Error())
	}
	return nil
}

func (m *manager) create(ctx context.Context, input model.StrictDeviceInput) (model.StrictDeviceStatus, error) {
	if err := m.require(); err != nil {
		return model.StrictDeviceStatus{}, err
	}
	d, err := normalize(input)
	if err != nil {
		return model.StrictDeviceStatus{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	doc, err := m.store.Load(ctx)
	if err != nil {
		return model.StrictDeviceStatus{}, err
	}
	if len(doc.StrictDevices) >= maxDevices {
		return model.StrictDeviceStatus{}, bad("device", "最多支持 8 台设备")
	}
	entry := model.StrictDevice{StrictDeviceInput: d, ID: newID()}
	if conflict(entry, doc.StrictDevices) {
		return model.StrictDeviceStatus{}, bad("device", "设备地址、MAC 或独立网关与已配置设备冲突")
	}
	if _, _, err := selectHops(doc, d.Exit); err != nil {
		return model.StrictDeviceStatus{}, bad("exit", err.Error())
	}
	items, err := readGuard(m.path)
	if err != nil {
		return model.StrictDeviceStatus{}, softError(err)
	}
	all, err := reconcileIDs(append(slices.Clone(doc.StrictDevices), entry), items)
	if err != nil {
		return model.StrictDeviceStatus{}, bad("device", err.Error())
	}
	for i := range all {
		if all[i].ID == entry.ID {
			all[i] = identityOf(entry)
		}
	}
	if err := m.installGuard(ctx, all, true); err != nil {
		m.trigger()
		return model.StrictDeviceStatus{}, softError(err)
	}
	if !m.backend.GuardPresent(ctx, all) {
		m.trigger()
		return model.StrictDeviceStatus{}, softError(errors.New("未核验到新设备的本地阻断"))
	}
	if _, err := m.store.Update(ctx, func(doc *settings.Document) error {
		doc.StrictDevices = append(doc.StrictDevices, entry)
		return nil
	}); err != nil {
		m.trigger()
		return model.StrictDeviceStatus{}, softError(errors.New("设置写入失败；设备仍受独立防火墙阻断，可显式解除"))
	}
	m.trigger()
	return emptyStatus(entry, true), nil
}

func findDevice(ds []model.StrictDevice, id string) int {
	return slices.IndexFunc(ds, func(d model.StrictDevice) bool { return d.ID == id })
}

func softError(err error) error { return model.NewError(model.CodeUnavailable, err.Error()) }
func notFound() error           { return model.NewError(model.CodeNotFound, "严格设备不存在") }

func (m *manager) update(ctx context.Context, id string, patch model.StrictDeviceChange) (model.StrictDeviceStatus, error) {
	if err := m.require(); err != nil {
		return model.StrictDeviceStatus{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	doc, err := m.store.Load(ctx)
	if err != nil {
		return model.StrictDeviceStatus{}, err
	}
	i := findDevice(doc.StrictDevices, id)
	if i < 0 {
		return model.StrictDeviceStatus{}, notFound()
	}
	d := doc.StrictDevices[i]
	if d.Failover != (PairSpec{}) && patch.Exit != d.Exit {
		return model.StrictDeviceStatus{}, bad("exit", "请先经本机确认退出主备，再修改普通出口")
	}
	d.Name, d.Exit, d.KeyCheck, d.UpstreamConfirmed = patch.Name, patch.Exit, patch.KeyCheck, patch.UpstreamConfirmed
	d.StrictDeviceInput, err = normalize(d.StrictDeviceInput)
	if err != nil {
		return model.StrictDeviceStatus{}, err
	}
	if _, _, err := selectHops(doc, d.Exit); err != nil {
		return model.StrictDeviceStatus{}, bad("exit", err.Error())
	}
	return m.saveChange(ctx, d)
}

func (m *manager) invalidate(id string) {
	current := m.view.Load()
	if current == nil {
		return
	}
	next := &snapshot{view: current.view, ends: current.ends}
	next.view.Devices = slices.Clone(next.view.Devices)
	for i := range next.view.Devices {
		row := &next.view.Devices[i]
		if row.Device.ID == id {
			row.State, row.Message, row.ExitIP = model.StrictBlocked, "操作期间暂不放行", ""
			row.DomainStats = nil
			row.LastCheck = nil
			if row.Device.Failover != (model.StrictPairPlan{}) {
				row.ExitName = ""
				row.Failover = &model.StrictPairStatus{Blocked: true, Reason: "operation-in-progress"}
			}
		}
	}
	m.view.Store(next)
}

func (m *manager) saveChange(ctx context.Context, d model.StrictDevice) (model.StrictDeviceStatus, error) {
	return m.saveCheckedChange(ctx, d, nil)
}

func (m *manager) saveCheckedChange(ctx context.Context, d model.StrictDevice, expected *model.StrictDevice) (model.StrictDeviceStatus, error) {
	if m.pairReview != nil {
		m.pairReview.retire(d.ID)
	}
	if v := m.entries[d.ID]; v != nil {
		v.stop(ctx)
	}
	m.invalidate(d.ID)
	doc, err := m.store.Load(ctx)
	if err != nil {
		return model.StrictDeviceStatus{}, err
	}
	items, err := readGuard(m.path)
	if err != nil {
		return model.StrictDeviceStatus{}, softError(err)
	}
	items, err = reconcileIDs(doc.StrictDevices, items)
	if err != nil {
		return model.StrictDeviceStatus{}, softError(err)
	}
	if expected != nil {
		i := findDevice(doc.StrictDevices, d.ID)
		if i < 0 || doc.StrictDevices[i] != *expected {
			return model.StrictDeviceStatus{}, errPair
		}
	}
	for i := range items {
		if items[i].ID == d.ID {
			if items[i].MaintenanceHold != "" {
				return model.StrictDeviceStatus{}, model.NewError(model.CodeConflict, "active remote maintenance hold requires trusted local review")
			}
			items[i] = identityOf(d)
		}
	}
	if err := m.installGuard(ctx, items, true); err != nil || !m.backend.GuardPresent(ctx, items) {
		m.trigger()
		return model.StrictDeviceStatus{}, softError(errors.New("无法核验设备的新配置与独立防火墙；保持阻断"))
	}
	if _, err := m.store.Update(ctx, func(doc *settings.Document) error {
		i := findDevice(doc.StrictDevices, d.ID)
		if i < 0 {
			return notFound()
		}
		if expected != nil && doc.StrictDevices[i] != *expected {
			return errPair
		}
		doc.StrictDevices[i] = d
		return nil
	}); err != nil {
		m.trigger()
		return model.StrictDeviceStatus{}, err
	}
	m.trigger()
	return emptyStatus(d, true), nil
}

func (m *manager) action(ctx context.Context, id string, req model.StrictActionRequest) (model.StrictDeviceStatus, error) {
	if err := m.require(); err != nil {
		return model.StrictDeviceStatus{}, err
	}
	switch req.Action {
	case model.StrictPairReview, model.StrictPairWithdraw, model.StrictPairLeave, model.StrictPairReturn:
		return m.reviewPairAction(ctx, id, req)
	}
	if req.Pair != nil || req.Generation != 0 {
		return model.StrictDeviceStatus{}, bad("action", "普通操作不接受主备配置")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	doc, err := m.store.Load(ctx)
	if err != nil {
		return model.StrictDeviceStatus{}, err
	}
	if req.Action == model.StrictRelease {
		return m.release(ctx, id, req.Confirm, doc)
	}
	i := findDevice(doc.StrictDevices, id)
	if i < 0 {
		return model.StrictDeviceStatus{}, notFound()
	}
	d := doc.StrictDevices[i]
	switch req.Action {
	case model.StrictPause, model.StrictResume:
		d.Paused = req.Action == model.StrictPause
		return m.saveChange(ctx, d)
	case model.StrictCheck:
		v := m.entries[id]
		if v == nil || v.session == nil || !v.session.Alive() || !m.now().Before(v.lease) {
			return model.StrictDeviceStatus{}, softError(errors.New("指定出口尚未通过检查，设备仍被阻断"))
		}
		ip, err := v.session.Check(ctx, true)
		if err != nil {
			return model.StrictDeviceStatus{}, softError(err)
		}
		v.view.ExitIP = ip
		m.trigger()
		return v.view, nil
	default:
		return model.StrictDeviceStatus{}, bad("action", "未知操作")
	}
}

func (m *manager) release(ctx context.Context, id, confirmation string, doc *settings.Document) (model.StrictDeviceStatus, error) {
	items, err := readGuard(m.path)
	if err != nil {
		return model.StrictDeviceStatus{}, softError(err)
	}
	j := slices.IndexFunc(items, func(p identity) bool { return p.ID == id })
	if j >= 0 && items[j].MaintenanceHold != "" {
		return model.StrictDeviceStatus{}, model.NewError(model.CodeConflict, "active remote maintenance hold requires trusted local review")
	}
	i := findDevice(doc.StrictDevices, id)
	if j < 0 && i < 0 {
		return model.StrictDeviceStatus{}, notFound()
	}
	var d model.StrictDevice
	if i >= 0 {
		d = doc.StrictDevices[i]
	} else {
		d = orphanStatus(items[j], false).Device
	}
	if confirmation != d.MAC || j >= 0 && !items[j].sameDevice(identityOf(d)) {
		return model.StrictDeviceStatus{}, bad("confirm", "请逐字输入设备当前登记的 MAC 地址来解除保护")
	}
	if m.pairReview != nil {
		m.pairReview.retire(id)
	}
	if v := m.entries[id]; v != nil {
		if v.domain.required || v.domain.uncertain {
			v.stop(ctx)
			m.invalidate(id)
			m.trigger()
			return model.StrictDeviceStatus{}, softError(errors.New("域名规则保护尚未安全停用；保持本地阻断"))
		}
		v.stop(ctx)
	}
	m.invalidate(id)
	if i >= 0 {
		if _, err := m.store.Update(ctx, func(doc *settings.Document) error {
			doc.StrictDevices = slices.DeleteFunc(doc.StrictDevices, func(d model.StrictDevice) bool { return d.ID == id })
			return nil
		}); err != nil {
			m.trigger()
			return model.StrictDeviceStatus{}, err
		}
	}
	oldItems := items
	if j >= 0 {
		items = slices.Delete(slices.Clone(items), j, j+1)
	}
	// Remove the live rule first; it is an explicitly authorized release. If
	// persistence fails, restore the conservative old state and keep an
	// orphan guard row available to retry. A crash before this save re-blocks.
	if err := m.installGuard(ctx, items, false); err != nil || !m.backend.GuardPresent(ctx, items) {
		_ = m.installGuard(context.WithoutCancel(ctx), oldItems, false)
		m.trigger()
		return model.StrictDeviceStatus{}, softError(errors.New("无法确认解除本地阻断；请检查爱快和本地防火墙"))
	}
	raw, err := guardRules(items)
	if err == nil {
		err = writeSecret(m.path, raw, 0600)
	}
	if err != nil {
		_ = m.installGuard(context.WithoutCancel(ctx), oldItems, false)
		m.trigger()
		return model.StrictDeviceStatus{}, softError(errors.New("无法保存解除操作；已尝试恢复原阻断，请核查并重试"))
	}
	delete(m.entries, id)
	m.trigger()
	result := emptyStatus(d, false)
	result.Message = "已解除独立防火墙保护；爱快设置未经改动"
	return result, nil
}

func (m *manager) connectionList(ctx context.Context, id string) ([]model.StrictDeviceConnection, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	v := m.entries[id]
	if v == nil {
		return nil, notFound()
	}
	if v.session == nil || !v.session.Alive() {
		return []model.StrictDeviceConnection{}, nil
	}
	records, err := v.session.Connections(ctx)
	if err != nil {
		return nil, softError(err)
	}
	return records, nil
}
