package strictproxy

import (
	"context"
	"crypto/sha256"
	"errors"
	"strings"
	"time"

	"wayfinder/internal/model"
	"wayfinder/internal/ports"
	"wayfinder/internal/settings"
	"wayfinder/internal/strictchecks"
	dp "wayfinder/internal/strictpolicy/domainpolicy"
)

var errDomainRuntimeKey = errors.New("domain activation requires a fresh local instance reservation")

type domainRuntimeState struct {
	required, uncertain, fenceUnknown bool
	key                               dp.ActivationKey
	receipt                           dp.ActivationReceipt
	last                              instance // exact retired predecessor retained for a reviewed off transition
	started                           uint64   // one start at most per reserved key for this device
}

// reserveDomainActivation belongs to the local owner integration, never HTTP,
// stored configuration, or a status reader. The default manager has no caller
// or registered activation source.
func (m *manager) reserveDomainActivation(d model.StrictDevice, revision uint64) (dp.ActivationKey, error) {
	return m.reserveDomainActivationExpected(d, revision, nil)
}

// expected compares the exact prior reservation before allocating a fresh
// serial. No previously pending review can take over another binding.
func (m *manager) reserveDomainActivationExpected(d model.StrictDevice, revision uint64, expected *dp.ActivationKey) (dp.ActivationKey, error) {
	if m == nil {
		return dp.ActivationKey{}, errDomainRuntimeKey
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.reserveDomainActivationLocked(d, revision, expected)
}

func (m *manager) reserveDomainActivationLocked(d model.StrictDevice, revision uint64, expected *dp.ActivationKey) (dp.ActivationKey, error) {
	if !idPattern.MatchString(d.ID) || revision == 0 || (d.Exit.Kind != model.RefNode && d.Exit.Kind != model.RefChain) || d.Exit.ID == "" || len(d.Exit.ID) > 150 {
		return dp.ActivationKey{}, errDomainRuntimeKey
	}
	if expected != nil && m.domainReservations[d.ID] != *expected || m.domainSource == nil || m.domainSerial == ^uint64(0) || len(m.domainReservations) >= 16 && m.domainReservations[d.ID].Instance == 0 {
		return dp.ActivationKey{}, errDomainRuntimeKey
	}
	if m.domainReservations == nil {
		m.domainReservations = make(map[string]dp.ActivationKey)
	}
	m.domainSerial++
	k := dp.ActivationKey{Device: d.ID, ActiveNode: string(d.Exit.Kind) + ":" + d.Exit.ID, Config: revision, Instance: m.domainSerial}
	m.domainReservations[d.ID] = k
	return k, nil
}

func (v *observed) retireManagedDomain(ctx context.Context) error {
	old := v.session
	v.session = nil
	v.lease = time.Time{}
	v.fieldGeneration = 0
	v.domain.receipt = dp.ActivationReceipt{}
	if old == nil {
		return nil
	}
	v.domain.last = old
	if err := retireDomainInstance(ctx, old); err != nil {
		v.domain.uncertain = true
		return err
	}
	return nil
}

func domainReceiptMatches(s dp.ActivationSnapshot, r dp.ActivationReceipt) bool {
	return s.Plan != nil && r.Installed && s.Generation != 0 && r.Key == s.Key &&
		r.Generation == s.Generation && r.Version != "" && r.Version == s.Plan.Version()
}

// stepDomainAdmission leaves the unregistered legacy path byte-for-byte on
// the original builder and backend sequence. The injected owner and validator
// are trusted local, bounded providers; never load user data or perform
// network I/O from those callbacks. Existing backend actions remain here.
func (m *manager) stepDomainAdmission(ctx context.Context, doc *settings.Document, d model.StrictDevice, nodes []ports.NodeDefinition, v *observed, p *model.StrictDeviceStatus) bool {
	owner := m.domainSource
	if owner == nil && domainAdmission(v.domain.required || v.domain.uncertain || v.domain.fenceUnknown, false, false, false, false, false) == domainLegacy {
		return false
	}
	deny := func(msg string) bool {
		if !v.retireManagedDomainPair(ctx) {
			msg = "旧主备撤销未获确认；保持阻断"
		}
		_ = v.retireManagedDomain(ctx)
		p.Message, p.ExitIP, p.LastCheck = msg, "", nil
		return true
	}
	block := func(msg string) bool {
		v.domain.required = true
		return deny(msg)
	}
	if v.domain.uncertain {
		return block("域名规则旧实例停机或撤销未获确认；保持阻断")
	}
	if owner == nil && v.domain.fenceUnknown && !v.domain.required {
		return deny("域名规则持久状态不可核实；保持阻断")
	}
	selector, ok := owner.(domainActivationSelection)
	if !ok || doc == nil || doc.Revision <= 0 {
		return block("域名规则缺少受信设备绑定；保持阻断")
	}
	node := string(d.Exit.Kind) + ":" + d.Exit.ID
	key, required, exact := selector.DomainSelectedKey(d.ID, node, uint64(doc.Revision))
	if !exact {
		if pinned, ok := owner.(interface{ domainUnboundFence(string) domainFenceState }); ok {
			switch pinned.domainUnboundFence(d.ID) {
			case domainFenceAbsent:
				v.domain.fenceUnknown = false
			case domainFenceRequired:
				v.domain.fenceUnknown = false
				return block("域名规则持久标记须由本地所有者另行确认；保持阻断")
			default:
				v.domain.fenceUnknown = true
				return deny("域名规则持久状态不可核实；保持阻断")
			}
		}
		if domainAdmission(v.domain.required || v.domain.fenceUnknown, false, required, false, false, false) == domainBlocked {
			return block("域名规则当前版本或设备绑定不可核实；保持阻断")
		}
		return false
	}
	if key.Device != d.ID || key.ActiveNode != node || key.Config != uint64(doc.Revision) || key.Instance == 0 ||
		(m.domainReservations[d.ID] != key && !(v.domain.key == key && v.domain.started == key.Instance)) {
		return block("域名规则没有此设备的受信实例预留；保持阻断")
	}
	v.domain.fenceUnknown = false
	s, err := owner.DomainSnapshot(ctx, key)
	if s.Key != key {
		return block("域名规则返回越界绑定；保持阻断")
	}
	pair := d.Failover != (model.StrictPairPlan{}) || v.pair != nil
	maintenance := v.productReceipt != ""
	if (s.Required || required || v.domain.required) && (pair || maintenance) {
		return block("域名规则当前不兼容主备或维护；保持阻断")
	}
	confirmedDisable := false
	if err != nil || !s.Known {
		// A missing source/revocation is never an off switch. Only R’s explicit
		// reviewed-stop handshake can turn a fenced pending disable into known off.
		if !v.domain.required || !s.Required || s.Generation == 0 {
			return block("域名规则缺少当前受信确认；保持阻断")
		}
		if v.session != nil && v.retireManagedDomain(ctx) != nil {
			return block("域名规则停机不可核实；保持阻断")
		}
		stop, ok := owner.(domainActivationStopSource)
		if !ok || !heldDomainInstance(v.domain.last) || stop.ConfirmDomainStop(ctx, key, s.Generation, v.domain.last) != nil {
			return block("域名规则撤销或停用未获独立确认；保持阻断")
		}
		s, err = owner.DomainSnapshot(ctx, key)
		if err != nil || !s.Known || s.Required || s.Plan != nil || s.Key != key {
			return block("域名规则停用后的权威状态不可核实；保持阻断")
		}
		confirmedDisable = true
	}
	switch domainAdmission(v.domain.required, s.Known && err == nil, s.Required, confirmedDisable, pair, maintenance) {
	case domainBlocked:
		return block("域名规则缺少确切当前核对；保持阻断")
	case domainLegacy:
		if s.Plan != nil || v.session != nil && v.domain.receipt.Installed {
			return block("域名规则不能跳过已审停用流程；保持阻断")
		}
		v.domain.required = false
		return false
	}
	v.domain.required = true
	if s.Plan == nil || strings.TrimSpace(s.Plan.Version()) == "" || s.Generation == 0 {
		return block("域名规则缺少同代次可执行计划；保持阻断")
	}
	k, err := buildConfigWithDomainPlan(ctx, doc, d, nodes, m.resolve, s.Plan, m.domainValidate)
	if err != nil {
		block("域名规则内核配置尚未通过核对；保持阻断")
		m.recordFailedHop(ctx, doc, v, p, err)
		return true
	}
	p.ExitName = k.exitName
	sum := sha256.Sum256(k.json)
	active := heldDomainInstance(v.session) && sameDomainInstance(v.session, v.domain.last) &&
		v.session.Alive() && v.config == sum && domainReceiptMatches(s, v.domain.receipt) &&
		owner.DomainReceiptCurrent(ctx, v.domain.receipt)
	if !active {
		if v.session != nil && v.retireManagedDomain(ctx) != nil {
			return block("域名规则旧实例停止不明确；保持阻断")
		}
		if key.Instance <= v.domain.started || ctx == nil || ctx.Err() != nil {
			return block("域名规则已用实例不能重复启动；需受信重新确认")
		}
		v.domain.started = key.Instance
		v.domain.key = key
		k.domainInstall = &domainLaunchExpectation{key: key, generation: s.Generation, version: s.Plan.Version()}
		session, e := m.backend.Start(ctx, d, k)
		if heldDomainInstance(session) {
			v.session = session
		}
		if e != nil || !heldDomainInstance(session) {
			return block("域名规则实例未能安全启动；保持阻断")
		}
		v.config = sum
	}
	session := v.session
	_, err = session.Check(ctx, false)
	at := m.now().UTC()
	p.LastCheck, p.Online = &at, session.Online(ctx)
	if err != nil || !session.Alive() || ctx.Err() != nil {
		v.revokeFieldGrant(strictchecks.ErrLeaseRevoked)
		return block("域名规则实例健康未核实；保持阻断")
	}
	if !active {
		receipt, e := owner.ConfirmDomainInstall(ctx, s, session)
		if e != nil || !domainReceiptMatches(s, receipt) || !owner.DomainReceiptCurrent(ctx, receipt) {
			return block("域名规则安装缺少受信回执；保持阻断")
		}
		v.domain.receipt = receipt
		v.domain.last = session
	}
	if !sameDomainInstance(v.session, session) || !owner.DomainReceiptCurrent(ctx, v.domain.receipt) || ctx.Err() != nil ||
		!currentAppliedDomainRead(ctx, session, s) {
		return block("域名规则放行前绑定失效；保持阻断")
	}
	continuous, err := refreshSingleLease(ctx, v, at.Add(leaseSeconds*time.Second))
	if err != nil {
		v.revokeFieldGrant(strictchecks.ErrLeaseUnconfirmed)
		return block("域名规则租约未获确认；保持阻断")
	}
	if ctx.Err() != nil || !owner.DomainReceiptCurrent(ctx, v.domain.receipt) || !currentAppliedDomainRead(ctx, session, s) {
		return block("域名规则放行时回执失效；已停止实例")
	}
	v.lease = at.Add(leaseSeconds * time.Second)
	if !continuous || v.fieldGeneration == 0 {
		m.recordFieldGrant(v)
	}
	if source, ok := session.(interface {
		snapshotHits(*dp.LocalPlan) *model.StrictDomainStats
	}); ok {
		p.DomainStats = source.snapshotHits(s.Plan)
	}
	p.State, p.Message = model.StrictReady, "本地防护与域名规则安装已核对；现场尚未验证"
	return true
}

// retireManagedDomainPair withdraws the observed pair binding first. Existing
// revoke/teardown owns the one-way shutdown; failure is never taken as a
// confirmed withdrawal and leaves the domain transition blocked.
func (v *observed) retireManagedDomainPair(ctx context.Context) bool {
	pair := v.pair
	if pair == nil {
		return true
	}
	v.pair = nil
	v.lease = time.Time{}
	v.fieldGeneration = 0
	pair.mu.Lock()
	defer pair.mu.Unlock()
	if !pair.revoke(ctx, "domain-policy-incompatible") {
		v.domain.uncertain = true
		return false
	}
	pair.teardown(ctx, "domain-policy-incompatible")
	if ctx.Err() != nil {
		v.domain.uncertain = true
		return false
	}
	return true
}

// Existing owner-specific adapters remain authoritative for old in-memory
// backends. The installedDomainInstance path must additionally re-read the
// currently held instance; cached registration alone cannot survive reload.
func currentAppliedDomainRead(ctx context.Context, session instance, s dp.ActivationSnapshot) bool {
	if _, ok := session.(installedDomainInstance); !ok {
		return true
	}
	w, e := readLocalDomainInstall(ctx, session)
	return e == nil && s.Plan != nil && w.key == s.Key && w.generation == s.Generation && w.version == s.Plan.Version()
}
