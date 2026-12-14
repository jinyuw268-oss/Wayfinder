package kernel

import (
	"context"
	"slices"
	"time"

	"wayfinder/internal/model"
	"wayfinder/internal/settings"
)

// Status 内核运行状态;只取短锁,不被进行中的操作阻塞。
func (m *Manager) Status(ctx context.Context) (model.KernelStatus, error) {
	doc, err := m.loadDoc(ctx)
	if err != nil {
		return model.KernelStatus{}, err
	}
	return m.snapshot(doc), nil
}

// SetAutostart 开关开机自启,返回最新状态。
func (m *Manager) SetAutostart(ctx context.Context, enabled bool) (model.KernelStatus, error) {
	if err := m.setAutostart(ctx, enabled); err != nil {
		return model.KernelStatus{}, err
	}
	doc, err := m.loadDoc(ctx)
	if err != nil {
		return model.KernelStatus{}, err
	}
	st := m.snapshot(doc)
	m.publish(model.EventKernelState, st)
	return st, nil
}

// snapshot 组装状态;doc 为 nil 时开机自启与透明代理的设置项按零值。
//
//   - Version:运行中取管理接口 /version 里的版本号,否则或认不出时取 version 子命令读到的值;
//   - Capabilities:运行中取就绪后探测到的能力集,否则取内核文件缓存的能力集;
//   - Error:failed 时的原因;正在跑直连兜底时为改用兜底的原因;
//   - TransparentProxy:Configured 取设置;跑着正常配置时 Effective 与 PassMark 取它的 tun 入站(见 configView,
//     降级后透明代理模块生成的是纯 tun,崩溃后自动拉起沿用同一份配置),Degraded / DegradedReason 取最近一次透明代理降级
//     事件(透明代理模块的降级状态,内核重启后保留);方式为 auto_redirect 且能力里没有 force_source 时 ForceSourceMissing
//     为 true。没在跑或在跑直连兜底时 Effective 为 off,不报放行位、降级与缺能力。
func (m *Manager) snapshot(doc *settings.Document) model.KernelStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	st := model.KernelStatus{State: m.state, Capabilities: slices.Clone(m.caps)}
	if m.kver != nil {
		st.Version = m.kver.Version
		b := m.kver.Build
		b.Tags = slices.Clone(b.Tags)
		st.Build = &b
	}
	rk := m.proc
	if rk != nil {
		st.PID = rk.pid
		started := rk.startedAt.UTC()
		st.StartedAt = &started
		if m.state == model.KernelRunning {
			st.UptimeSec = int64(time.Since(rk.startedAt) / time.Second)
		}
		if rk.version != "" {
			st.Version = rk.version
		}
		if rk.caps != nil {
			st.Capabilities = slices.Clone(rk.caps)
		}
	}
	if st.Capabilities == nil {
		st.Capabilities = []model.KernelCapability{}
	}
	if m.lastOp != nil {
		op := *m.lastOp
		st.LastOperation = &op
	}
	switch {
	case m.state == model.KernelFailed:
		st.Error = m.failErr
	case rk != nil && rk.fallback:
		st.Error = m.fbErr
	}
	var configured model.TProxyMode
	if doc != nil {
		st.Autostart = doc.Kernel.Autostart
		configured = doc.TProxy.Mode
	}
	st.TransparentProxy = model.TransparentProxyStatus{Configured: configured, Effective: model.TProxyOff}
	if rk != nil && !rk.fallback && m.state == model.KernelRunning {
		st.TransparentProxy.Effective = rk.view.TProxy
		st.TransparentProxy.PassMark = rk.view.PassMark
		if m.tproxy != nil {
			st.TransparentProxy.Degraded = m.tproxy.Degraded
			st.TransparentProxy.DegradedReason = m.tproxy.DegradedReason
		}
		// 没在跑时不报:能力还没在这次进程上核对。方式不是 auto_redirect 时用不上这项能力。
		if configured == model.TProxyAutoRedirect && !slices.Contains(st.Capabilities, model.CapForceSource) {
			st.TransparentProxy.ForceSourceMissing = true
		}
	}
	return st
}

// publish 发布一条事件。
func (m *Manager) publish(t model.EventType, data any) {
	m.bus.Publish(model.Event{Type: t, At: time.Now().UTC(), Data: data})
}

// publishState 发布 model.EventKernelState(data 为当前 KernelStatus)。调用方不得持有 mu。
func (m *Manager) publishState() {
	doc, _ := m.loadDoc(m.base)
	m.publish(model.EventKernelState, m.snapshot(doc))
}

// watchEvents 经事件总线订阅透明代理降级事件(透明代理模块发布),供 Status 使用;面板退出时结束。
func (m *Manager) watchEvents() {
	ch, cancel := m.bus.Subscribe(32)
	go func() {
		defer cancel()
		for {
			select {
			case <-m.bg.Done():
				return
			case ev, ok := <-ch:
				if !ok {
					return
				}
				if ev.Type == model.EventTransparentDegraded {
					m.noteDegraded(ev.Data)
				}
			}
		}
	}()
}

// noteDegraded 记下最近一次透明代理降级事件。降级是透明代理模块的状态,不随内核进程:没有进程时也记,新进程启动时不清。
func (m *Manager) noteDegraded(data any) {
	var ts model.TransparentProxyStatus
	switch v := data.(type) {
	case model.TransparentProxyStatus:
		ts = v
	case *model.TransparentProxyStatus:
		if v == nil {
			return
		}
		ts = *v
	default:
		return
	}
	m.mu.Lock()
	m.tproxy = &ts
	m.mu.Unlock()
	m.publishState()
}
