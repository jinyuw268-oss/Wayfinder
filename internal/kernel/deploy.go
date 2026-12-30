package kernel

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"wayfinder/internal/model"
	"wayfinder/internal/ports"
	"wayfinder/internal/settings"
)

// deployResult 一次部署的结果:ok 表示正常配置已在运行;fallback 表示已改用直连兜底;unchanged 表示新生成的配置
// 与运行中的正常配置相同、没有重启内核(只在下发触发的部署里出现);err 为失败原因。
type deployResult struct {
	ok        bool
	fallback  bool
	unchanged bool
	err       *model.Error
}

// Do 执行启动 / 停止 / 重启 / 部署,同一时刻只做一个操作。前置条件不满足(内核文件不存在、冲突服务在运行、
// 端口被占用)时返回错误、什么都不动;操作本身的失败写在结果的 Error 里。
// 启动成功即打开开机自启,停止即关闭。操作一旦开始就做完,不随请求取消而中断。
func (m *Manager) Do(ctx context.Context, action model.KernelAction) (model.KernelOperation, error) {
	switch action {
	case model.ActionStart, model.ActionStop, model.ActionRestart, model.ActionDeploy:
	default:
		return model.KernelOperation{}, model.Errorf(model.CodeBadRequest, "未知的内核操作：%s", action)
	}
	ctx = m.opContext(ctx)
	m.opMu.Lock()
	defer m.opMu.Unlock()
	if m.closing() {
		return model.KernelOperation{}, model.NewError(model.CodeUnavailable, "面板正在退出")
	}
	m.takeOver()
	began := time.Now()
	op := model.KernelOperation{Action: action, StartedAt: began.UTC()}
	var perr *model.Error
	if action == model.ActionStop {
		if err := m.stopLocked(); err != nil {
			op.Error = err
		} else {
			op.OK = true
		}
		if err := m.setAutostart(ctx, false); err != nil {
			m.log.Warn("kernel autostart not cleared", "err", err.Message)
		}
	} else {
		var res deployResult
		res, perr = m.deployLocked(ctx, action, false)
		op.OK, op.FallbackToDirect, op.Error = res.ok, res.fallback, res.err
	}
	op.DurationMs = int(time.Since(began).Milliseconds())
	m.recordOp(op, perr)
	if perr != nil {
		return model.KernelOperation{}, perr
	}
	return op, nil
}

// recordOp 记下最近一次操作(前置条件不满足的也记,结果为失败)并发布状态。
func (m *Manager) recordOp(op model.KernelOperation, perr *model.Error) {
	if perr != nil {
		op.OK, op.FallbackToDirect, op.Error = false, false, perr
	}
	m.mu.Lock()
	m.lastOp = &op
	m.mu.Unlock()
	m.publishState()
}

// deployLocked 启动、重启与部署的共同流程(调用方持有 opMu)。
//
// 内核没在跑:生成配置、check、确认端口可用后启动。在跑:先生成并 check 新配置、确认旧进程没占着的端口可用
// (任一不满足则旧进程照跑),再停旧进程(确认退出、管理接口端口释放)、起新进程,新 PID 须与旧的不同。
// 启动后失败改起直连兜底。
// start 遇到正常配置已在运行时什么都不做;遇到正在跑直连兜底时按重启处理(尽快回到正常配置)。
// onlyIfChanged(下发触发的部署)时,正常配置在跑、新生成的配置又与它逐字节相同,就不重启,结果的 unchanged 为 true。
// start 成功即打开开机自启;restart / deploy 只在内核原本没在跑(等同 start)时打开。
func (m *Manager) deployLocked(ctx context.Context, action model.KernelAction, onlyIfChanged bool) (deployResult, *model.Error) {
	cur := m.current()
	wasRunning := cur != nil
	if cur != nil && hasExited(cur) {
		// 进程已退出而守护还没处理:当作没在跑,先做收尾。
		_ = m.halt(cur)
		cur = nil
	}
	res, perr := m.deployFrom(ctx, action, cur, onlyIfChanged)
	if perr == nil && res.ok && (action == model.ActionStart || !wasRunning) {
		if err := m.setAutostart(ctx, true); err != nil {
			m.log.Warn("kernel autostart not set", "err", err.Message)
		}
	}
	return res, perr
}

func (m *Manager) deployFrom(ctx context.Context, action model.KernelAction, cur *runningKernel, onlyIfChanged bool) (deployResult, *model.Error) {
	if action == model.ActionStart && cur != nil && !cur.fallback {
		return deployResult{ok: true}, nil
	}
	if err := m.checkKernelFile(); err != nil {
		return deployResult{}, err
	}
	if err := m.refuseConflicts(ctx); err != nil {
		return deployResult{}, err
	}
	m.invalidateProductRoutes(cur)
	doc, err := m.loadDocForDeploy(ctx)
	if err != nil {
		return deployResult{}, err
	}
	proof := m.captureProductRoutes(ctx, doc.Revision)
	caps := m.capsFor(ctx)
	cfg, files, gerr := m.builder.GenerateWithFiles(ctx, doc, caps, ports.GenerateOptions{})
	if gerr != nil {
		return deployResult{err: toProcError(gerr, "生成内核配置失败")}, nil
	}
	// 配置引用的本地文件先写好:check 与新进程都要读;配置没变时运行中的内核按文件变化重新加载,不必重启。
	if err := m.writeLocalFiles(files); err != nil {
		return deployResult{err: err}, nil
	}
	// 重启只会换上同一份配置:例如保存设置后马上启动内核,启动已用上新设置,排在它后面的那一轮下发生成的还是这一份。
	// 这份配置也就是按这次的能力生成的:记下,崩溃后自动拉起时不再当作「能力与生成时不符」。
	if onlyIfChanged && cur != nil && !cur.fallback {
		m.mu.Lock()
		same := bytes.Equal(cfg, cur.config)
		if same {
			cur.genCaps = caps
		}
		m.mu.Unlock()
		if same {
			m.publishProductRoutes(ctx, cur, proof)
			return deployResult{ok: true, unchanged: true}, nil
		}
	}
	view, verr := readConfigView(cfg)
	if verr != nil {
		return deployResult{err: model.Errorf(model.CodeInternal, "生成的内核配置无法使用：%s", verr)}, nil
	}
	if err := m.writeAndCheck(ctx, fileNext, cfg); err != nil {
		return deployResult{err: err}, nil
	}
	// 旧进程没占着的端口先确认可用:被别的程序占用就什么都不动(旧进程照跑),免得停了旧进程才发现起不来。
	if err := m.checkPortsFree(portsNotHeldBy(view, cur)); err != nil {
		return deployResult{}, err
	}
	// 旧进程不会再读 config.json,先换文件再停旧进程:换不了就什么都没动。
	if err := os.Rename(m.path(fileNext), m.path(fileRunning)); err != nil {
		return deployResult{err: model.Errorf(model.CodeInternal, "无法替换 %s：%s", fileRunning, clipReason(err.Error(), 200))}, nil
	}
	oldPID := 0
	if cur != nil {
		oldPID = cur.pid
		m.setState(model.KernelStopping)
		if err := m.halt(cur); err != nil {
			m.log.Warn("old kernel did not stop cleanly", "pid", cur.pid, "err", err.Message)
		}
	}
	return m.launchWithFallback(ctx, doc, launchSpec{config: cfg, view: view, genCaps: caps, oldPID: oldPID, routeProof: proof}), nil
}

// refuseConflicts 有冲突服务在运行时拒绝启动;只是开机自启而未运行的不拒绝。
func (m *Manager) refuseConflicts(ctx context.Context) *model.Error {
	list, err := m.conflicts.Detect(ctx, m.excludedPIDs())
	if err != nil {
		m.log.Warn("conflict detection failed", "err", err)
		return nil
	}
	var running []model.ConflictService
	var names []string
	for _, s := range list {
		if s.Running {
			running = append(running, s)
			names = append(names, s.Name)
		}
	}
	if len(running) == 0 {
		return nil
	}
	return model.Errorf(model.CodeConflictingService, "检测到其他代理工具在运行，请先停用：%s", strings.Join(names, "、")).
		WithDetail(model.ConflictDetail{Services: running})
}

// launchSpec 一次启动。
type launchSpec struct {
	config   []byte
	view     configView
	fallback bool
	genCaps  []model.KernelCapability
	// oldPID 重启前的进程;新进程的 PID 须与它不同。
	oldPID     int
	routeProof productRouteProof
}

// launchWithFallback 起正常配置;启动后失败(提前退出、就绪超时、标签对不上)就停掉它,改起直连兜底。
func (m *Manager) launchWithFallback(ctx context.Context, doc *settings.Document, s launchSpec) deployResult {
	err := m.launch(ctx, s)
	if err == nil {
		m.mu.Lock()
		m.fbErr = nil
		m.mu.Unlock()
		return deployResult{ok: true}
	}
	m.log.Warn("kernel failed to start; falling back to direct", "err", err.Message)
	ferr := m.launchFallback(ctx, doc, s.oldPID, err)
	if ferr == nil {
		return deployResult{fallback: true, err: err}
	}
	both := model.Errorf(err.Code, "正常配置未能启动：%s；直连兜底也未能启动：%s", err.Message, ferr.Message)
	m.fail(both)
	return deployResult{err: both}
}

// launchFallback 生成并起直连兜底配置:不接管流量,DNS 入站照常应答,管理接口照常可用。
// why 为改用兜底的原因,兜底运行期间在 Status.Error 里给出。
func (m *Manager) launchFallback(ctx context.Context, doc *settings.Document, oldPID int, why *model.Error) *model.Error {
	cfg, err := m.builder.Fallback(ctx, doc)
	if err != nil {
		return toProcError(err, "生成直连兜底配置失败")
	}
	view, verr := readConfigView(cfg)
	if verr != nil {
		return model.Errorf(model.CodeInternal, "直连兜底配置无法使用：%s", verr)
	}
	if err := m.writeAndCheck(ctx, fileFallback, cfg); err != nil {
		return err
	}
	if err := writeFileAtomic(m.path(fileRunning), cfg); err != nil {
		return model.Errorf(model.CodeInternal, "无法写入 %s：%s", fileRunning, clipReason(err.Error(), 200))
	}
	m.mu.Lock()
	m.fbErr = why
	m.mu.Unlock()
	if err := m.launch(ctx, launchSpec{config: cfg, view: view, fallback: true, oldPID: oldPID}); err != nil {
		return err
	}
	return nil
}

// fail 进入 failed 并发布。
func (m *Manager) fail(err *model.Error) {
	m.mu.Lock()
	m.state = model.KernelFailed
	m.failErr = err
	m.fbErr = nil
	m.mu.Unlock()
	m.publishState()
}

// launch 起一个进程并等它就绪(调用方已把配置写成 config.json)。失败时进程已停掉。
func (m *Manager) launch(ctx context.Context, s launchSpec) *model.Error {
	if err := m.checkPortsFree(s.view.Ports); err != nil {
		return err
	}
	m.clash.SetCapabilities(nil)
	rk := &runningKernel{config: s.config, view: s.view, fallback: s.fallback, genCaps: s.genCaps, out: newRingBuffer(kernelOutputLimit)}
	p, err := m.launcher.Start(runSpec{
		Bin:    m.paths.KernelBin,
		Dir:    m.paths.KernelDir,
		Config: m.path(fileRunning),
		Output: io.MultiWriter(rk.out, m.kernelLog),
	})
	if err != nil {
		return model.Errorf(model.CodeUnavailable, "无法启动内核：%s", clipReason(err.Error(), procReasonLimit))
	}
	rk.p, rk.pid, rk.startedAt = p, p.PID(), time.Now()
	m.mu.Lock()
	m.proc = rk
	m.state = model.KernelStarting
	m.failErr = nil
	m.mu.Unlock()
	m.publishState()
	version, rerr := m.waitReady(ctx, rk, s.oldPID)
	if rerr != nil {
		_ = m.halt(rk)
		return rerr
	}
	caps := m.afterReady(ctx, rk)
	route := s.routeProof.ready(ctx)
	m.mu.Lock()
	if !s.fallback && route != nil {
		rk.productRouteProof, rk.productRoutes = s.routeProof, route
	}
	rk.version, rk.caps = version, caps
	m.caps = caps
	m.state = model.KernelRunning
	m.mu.Unlock()
	m.publishState()
	m.supervise(rk)
	if !s.fallback {
		m.pruneCacheFiles(cacheFileOf(s.config))
	}
	return nil
}

// waitReady 等管理接口 /version 能答,且 /proxies 里有配置中的每个出站 / endpoint 标签;返回 /version 里的版本号
// (见 apiVersion,认不出时为空)。
func (m *Manager) waitReady(ctx context.Context, rk *runningKernel, oldPID int) (string, *model.Error) {
	if oldPID != 0 && rk.pid == oldPID {
		return "", model.Errorf(model.CodeInternal, "新进程的 PID（%d）与旧进程相同，无法确认已重启", rk.pid)
	}
	deadline := time.NewTimer(m.t.readyTimeout)
	defer deadline.Stop()
	tick := time.NewTicker(m.t.readyPoll)
	defer tick.Stop()
	last := "管理接口未应答"
	for {
		select {
		case <-rk.p.Done():
			return "", model.Errorf(model.CodeUnavailable, "内核启动后退出（%s）：%s", exitText(rk.p.ExitErr()), rk.out.tail(3))
		case <-deadline.C:
			return "", model.Errorf(model.CodeTimeout, "内核在 %s 内未就绪：%s", durationText(m.t.readyTimeout), last)
		case <-ctx.Done():
			return "", model.NewError(model.CodeTimeout, "等待内核就绪时被取消")
		case <-tick.C:
		}
		cctx, cancel := context.WithTimeout(ctx, m.t.callTimeout)
		v, err := m.clash.Version(cctx)
		if err != nil {
			cancel()
			last = "管理接口未应答：" + reasonOf(err)
			continue
		}
		proxies, err := m.clash.Proxies(cctx)
		cancel()
		if err != nil {
			last = "读取出站列表失败：" + reasonOf(err)
			continue
		}
		// 管理接口能答时出站已全部建好:缺了就不会再出现,不必等到超时。
		var missing []string
		for _, tag := range rk.view.Tags {
			if _, ok := proxies[tag]; !ok {
				missing = append(missing, tag)
			}
		}
		if len(missing) > 0 {
			if len(missing) > 5 {
				missing = append(missing[:5], fmt.Sprintf("等 %d 个", len(missing)))
			}
			return "", model.Errorf(model.CodeUnavailable, "内核没有加载这些出站：%s", strings.Join(missing, "、"))
		}
		ver, _ := apiVersion(v)
		return ver, nil
	}
}

// stopLocked 停内核并确认退出(调用方持有 opMu);没在跑时只把状态归为 stopped。
func (m *Manager) stopLocked() *model.Error {
	rk := m.current()
	var err *model.Error
	if rk != nil {
		m.setState(model.KernelStopping)
		err = m.halt(rk)
	}
	m.mu.Lock()
	m.state = model.KernelStopped
	m.failErr, m.fbErr = nil, nil
	m.mu.Unlock()
	m.publishState()
	return err
}

// halt 停掉一个进程:SIGTERM,限时内没退出就 SIGKILL;等到进程真的退出、管理接口端口不再被占用才返回。
// 返回前 m.proc 若仍指向它就清空。
func (m *Manager) halt(rk *runningKernel) *model.Error {
	m.mu.Lock()
	rk.stopping = true
	m.mu.Unlock()
	var err *model.Error
	if !m.endProcess(rk.p) {
		err = model.Errorf(model.CodeInternal, "内核进程 %d 未能结束", rk.pid)
	} else {
		err = m.waitPortReleased(rk.view)
	}
	m.mu.Lock()
	if m.proc == rk {
		m.proc = nil
	}
	m.mu.Unlock()
	return err
}

// endProcess 先请进程优雅退出,超时强制结束;进程确实退出了返回 true。
func (m *Manager) endProcess(p kernelProcess) bool {
	_ = p.Terminate()
	t := time.NewTimer(m.t.stopTimeout)
	select {
	case <-p.Done():
		t.Stop()
		return true
	case <-t.C:
	}
	m.log.Warn("kernel did not exit after SIGTERM; killing", "pid", p.PID())
	_ = p.Kill()
	t = time.NewTimer(m.t.killWait)
	defer t.Stop()
	select {
	case <-p.Done():
		return true
	case <-t.C:
		return false
	}
}

// waitPortReleased 等管理接口端口重新可用。
func (m *Manager) waitPortReleased(view configView) *model.Error {
	mgmt := view.mgmtPort()
	deadline := time.Now().Add(m.t.portRelease)
	for {
		if m.probePort(mgmt.Network, mgmt.Addr) == nil {
			return nil
		}
		if time.Now().After(deadline) {
			return model.Errorf(model.CodeConflict, "内核已退出，但管理接口端口 %s 仍被占用", mgmt.Addr)
		}
		time.Sleep(m.t.portPoll)
	}
}

// exitText 进程退出原因的简短说明。
func exitText(err error) string {
	if err == nil {
		return "退出码 0"
	}
	return clipReason(err.Error(), 100)
}
