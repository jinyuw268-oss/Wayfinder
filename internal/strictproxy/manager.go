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
)

type observed struct {
	session instance
	config  [sha256.Size]byte
	view    model.StrictDeviceStatus
	lease   time.Time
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
	store   settings.Store
	nodes   ports.NodeSource
	backend backend
	path    string
	now     func() time.Time
	resolve resolveHost

	mu      sync.Mutex // all configuration changes and reconciliation epochs
	entries map[string]*observed
	view    atomic.Pointer[snapshot]
	kick    chan struct{}

	dnsMu    sync.Mutex
	resolved map[string]cachedIP
}

func newManager(store settings.Store, nodes ports.NodeSource, b backend, guard string) *manager {
	m := &manager{store: store, nodes: nodes, backend: b, path: guard, now: time.Now,
		entries: map[string]*observed{}, kick: make(chan struct{}, 1), resolved: map[string]cachedIP{}}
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
	out.Devices = slices.Clone(s.view.Devices)
	for i := range out.Devices {
		p := &out.Devices[i]
		if p.State == model.StrictReady && !m.now().Before(s.ends[p.Device.ID]) {
			p.State, p.Message, p.ExitIP = model.StrictBlocked, "健康放行已到期，保持阻断", ""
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

func (m *manager) reconcile(ctx context.Context) {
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
		authorized := slices.Contains(items, identityOf(d))
		wg.Go(func() { m.step(ctx, doc, d, nodes, nodesErr, guard, authorized, v) })
	}
	for id, v := range m.entries {
		if !configured[id] {
			delete(m.entries, id)
			wg.Go(func() { v.stop(ctx) })
		}
	}
	wg.Wait()
	seen := map[string]bool{}
	for _, d := range doc.StrictDevices {
		if !seen[d.ID] {
			seen[d.ID] = true
			v := m.entries[d.ID]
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

func orphanStatus(p identity, guard bool) model.StrictDeviceStatus {
	return model.StrictDeviceStatus{
		Device: model.StrictDevice{ID: p.ID, Paused: true, StrictDeviceInput: model.StrictDeviceInput{
			Name: "只保留阻断的设备", IP: p.IP, MAC: p.MAC, Exit: model.ExitRef{Kind: model.RefReject}, KeyCheck: model.StrictVerifyTLS}},
		State: model.StrictGuardOnly, ResidentGuard: guard, GatewayMAC: gatewayMAC(p.ID),
		Message: "没有可加载的设备设置；不会自动取消阻断。可核对后显式解除保护。",
	}
}

func (v *observed) stop(ctx context.Context) {
	if v.session != nil {
		c, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		v.session.Close(c)
		cancel()
	}
	v.session, v.lease = nil, time.Time{}
	v.config = [sha256.Size]byte{}
}

func (m *manager) step(ctx context.Context, doc *settings.Document, d model.StrictDevice, nodes []ports.NodeDefinition,
	nodesErr error, guard, authorized bool, v *observed) {
	p := emptyStatus(d, guard)
	if v.view.Device.Exit == d.Exit && v.view.Device.KeyCheck == d.KeyCheck && !d.Paused {
		p.ExitIP, p.LastCheck = v.view.ExitIP, v.view.LastCheck
	}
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
	k, err := buildConfig(ctx, doc, d, nodes, m.resolve)
	if err != nil {
		v.stop(ctx)
		p.Message, p.ExitIP = err.Error(), ""
		return
	}
	p.ExitName = k.exitName
	sum := sha256.Sum256(k.json)
	if v.session != nil && (!v.session.Alive() || sum != v.config) {
		v.stop(ctx)
		p.ExitIP, p.LastCheck = "", nil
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
	if err != nil {
		p.Message, p.ExitIP = err.Error(), ""
		if err := v.session.Lease(ctx, false); err != nil {
			v.stop(ctx)
		}
		v.lease = time.Time{}
		return
	}
	if err = v.session.Lease(ctx, true); err != nil {
		p.Message, p.ExitIP = err.Error(), ""
		v.stop(ctx)
		return
	}
	v.lease = at.Add(leaseSeconds * time.Second)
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
		}
	}
	m.view.Store(next)
}

func (m *manager) saveChange(ctx context.Context, d model.StrictDevice) (model.StrictDeviceStatus, error) {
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
	for i := range items {
		if items[i].ID == d.ID {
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
	if v := m.entries[id]; v != nil {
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
