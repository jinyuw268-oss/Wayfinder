package kernel

import (
	"context"
	"strconv"
	"time"

	"wayfinder/internal/model"
	"wayfinder/internal/ports"
)

// 守护:进程不是因为面板停止而退出即视为崩溃,按退避序列(1s、2s、5s、10s、30s,之后一直 30s)自动拉起;
// 序列的位置是本轮已自动拉起的次数。
//   - 正常配置启动后 stableAfter(2 分钟)内崩溃满 3 次 → 改起直连兜底(保住网络),原因写进 Error;
//   - 直连兜底连续崩溃满 3 次 → 不再重试,进入 failed;
//   - 进程运行满 stableAfter 后才崩溃:这一轮从头计数;手动 start / restart / deploy / stop 也清零。
//
// 等待退避期间收到任何手动操作立即作废(stop 不会被随后的自动拉起推翻)。自动拉起沿用崩溃前的配置;
// 等待期间收到过下发请求时,拉起成功后补一次部署。

// crashLimit 正常配置与直连兜底各自允许的崩溃次数。
const crashLimit = 3

// crashState 本轮崩溃计数。
type crashState struct {
	launches int // 本轮已自动拉起的次数
	normal   int // 正常配置启动后不久崩溃的次数
	fallback int // 直连兜底连续崩溃的次数
}

// relaunch 下一次自动拉起做什么。
type relaunch struct {
	fallback   bool                     // 起直连兜底(由当前设置重新生成)
	config     []byte                   // 否则沿用崩溃前的正常配置
	genCaps    []model.KernelCapability // 正常配置生成时依据的能力
	why        *model.Error             // 起直连兜底的原因
	routeProof productRouteProof
}

// supervise 盯住一个已就绪的进程。
func (m *Manager) supervise(rk *runningKernel) {
	go func() {
		<-rk.p.Done()
		m.onExit(rk)
	}()
}

// onExit 进程退出后的处理。与其他操作串行:进行中的操作若已接手(停掉或换掉了这个进程),这里什么都不做。
func (m *Manager) onExit(rk *runningKernel) {
	m.opMu.Lock()
	defer m.opMu.Unlock()
	m.mu.Lock()
	if rk.stopping || m.proc != rk {
		m.mu.Unlock()
		return
	}
	m.proc = nil
	m.mu.Unlock()
	reason := "内核意外退出（" + exitText(rk.p.ExitErr()) + "）：" + rk.out.tail(3)
	m.log.Warn("kernel exited unexpectedly", "pid", rk.pid, "reason", reason)
	m.crashed(relaunch{fallback: rk.fallback, config: rk.config, genCaps: rk.genCaps, routeProof: rk.productRouteProof}, reason, time.Since(rk.startedAt))
}

// crashed 记一次崩溃(自动拉起失败也算一次启动后立即崩溃),决定下一步并安排退避。调用方持有 opMu。
func (m *Manager) crashed(next relaunch, reason string, uptime time.Duration) {
	m.mu.Lock()
	if uptime >= m.t.stableAfter {
		m.crash = crashState{}
	}
	verb := "重启"
	if next.fallback {
		if next.why == nil {
			next.why = m.fbErr
		}
		m.crash.fallback++
		if m.crash.fallback >= crashLimit {
			m.state = model.KernelFailed
			m.failErr = model.Errorf(model.CodeUnavailable, "直连兜底配置连续崩溃 %d 次，已停止自动重启；最后一次：%s", crashLimit, reason)
			m.fbErr = nil
			m.mu.Unlock()
			m.log.Error("fallback kernel keeps crashing; giving up")
			m.publishState()
			return
		}
	} else {
		if uptime < m.t.stableAfter {
			m.crash.normal++
		}
		if m.crash.normal >= crashLimit {
			reason = "正常配置启动后 " + durationText(m.t.stableAfter) + "内崩溃满 " + strconv.Itoa(crashLimit) + " 次，改用直连兜底；最后一次：" + reason
			next = relaunch{fallback: true, why: model.NewError(model.CodeUnavailable, reason)}
			verb = "改起直连兜底"
		}
	}
	if next.fallback && next.why == nil {
		next.why = model.NewError(model.CodeUnavailable, reason)
	}
	delay := m.t.backoff[min(m.crash.launches, len(m.t.backoff)-1)]
	m.crash.launches++
	m.state = model.KernelFailed
	m.failErr = model.Errorf(model.CodeUnavailable, "%s；%s后自动%s", reason, durationText(delay), verb)
	m.fbErr = nil
	if m.backoffCancel != nil {
		m.backoffCancel()
	}
	ctx, cancel := context.WithCancel(m.bg)
	m.backoffCancel = cancel
	epoch := m.epoch
	m.mu.Unlock()
	m.publishState()
	go m.relaunchAfter(ctx, cancel, epoch, delay, next)
}

// relaunchAfter 退避后自动拉起。等待期间有手动操作(epoch 变化)、面板退出,或已有别的进程在跑,就作废。
func (m *Manager) relaunchAfter(ctx context.Context, cancel context.CancelFunc, epoch uint64, delay time.Duration, next relaunch) {
	defer cancel()
	if sleepOrDone(ctx, delay) != nil {
		return
	}
	m.opMu.Lock()
	defer m.opMu.Unlock()
	m.mu.Lock()
	if m.epoch != epoch || ctx.Err() != nil || m.proc != nil {
		m.mu.Unlock()
		return
	}
	m.backoffCancel = nil
	m.mu.Unlock()
	octx := m.bg
	var err *model.Error
	if next.fallback {
		doc, lerr := m.loadDocForDeploy(octx)
		if lerr != nil {
			err = lerr
		} else {
			err = m.launchFallback(octx, doc, 0, next.why)
		}
	} else {
		err = m.relaunchNormal(octx, next)
	}
	if err != nil {
		if m.closing() {
			return
		}
		m.log.Warn("automatic kernel relaunch failed", "err", err.Message)
		m.crashed(next, err.Message, 0)
		return
	}
	m.mu.Lock()
	dirty := m.dirty
	m.dirty = false
	m.mu.Unlock()
	if dirty {
		go func() {
			_, _ = m.applier.Apply(m.bg, ports.ApplyRequest{Scope: ports.ApplyFull, Reason: "settings changed while the kernel was restarting"})
		}()
	}
}

// relaunchNormal 用崩溃前的正常配置再起一次。
func (m *Manager) relaunchNormal(ctx context.Context, next relaunch) *model.Error {
	view, verr := readConfigView(next.config)
	if verr != nil {
		return model.Errorf(model.CodeInternal, "内核配置无法使用：%s", verr)
	}
	if err := m.checkKernelFile(); err != nil {
		return err
	}
	if err := writeFileAtomic(m.path(fileRunning), next.config); err != nil {
		return model.Errorf(model.CodeInternal, "无法写入 %s：%s", fileRunning, clipReason(err.Error(), 200))
	}
	return m.launch(ctx, launchSpec{config: next.config, view: view, genCaps: next.genCaps, routeProof: next.routeProof})
}

// markDirty 等待自动重启期间收到下发请求:记下,重启成功后补一次部署。
func (m *Manager) markDirty() {
	m.mu.Lock()
	if m.backoffCancel != nil {
		m.dirty = true
	}
	m.mu.Unlock()
}
