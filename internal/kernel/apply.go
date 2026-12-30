package kernel

import (
	"context"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"wayfinder/internal/model"
	"wayfinder/internal/ports"
)

var _ ports.Applier = (*Applier)(nil)

// Applier 把当前设置下发到运行中的内核(ports.Applier)。
//
// 一轮下发收集首个请求起 applyWindow(300ms)内的全部请求,有一个 full 即整轮按 full;同一时刻只跑一轮,
// 下发进行中到达的请求并入下一轮;每个调用方拿到覆盖自己那次请求的那一轮的结果。
// 每轮结束发布 model.EventApplyDone。
type Applier struct {
	m *Manager

	mu     sync.Mutex
	next   *applyRound // 收集中的一轮
	active bool        // 下发协程在跑
}

// applyRound 一轮下发。
type applyRound struct {
	full    bool
	reasons []string
	first   time.Time
	done    chan struct{}
	res     model.ApplyResult
}

// Apply 登记一次下发并等这一轮的结果。ctx 结束时提前返回 timeout,下发本身照常完成。
func (a *Applier) Apply(ctx context.Context, req ports.ApplyRequest) (model.ApplyResult, error) {
	switch req.Scope {
	case ports.ApplyOutbounds, ports.ApplyFull:
	default:
		return model.ApplyResult{}, model.Errorf(model.CodeBadRequest, "未知的下发范围：%s", req.Scope)
	}
	a.mu.Lock()
	r := a.next
	if r == nil {
		r = &applyRound{first: time.Now(), done: make(chan struct{})}
		a.next = r
	}
	if req.Scope == ports.ApplyFull {
		r.full = true
	}
	if req.Reason != "" && !slices.Contains(r.reasons, req.Reason) {
		r.reasons = append(r.reasons, req.Reason)
	}
	if !a.active {
		a.active = true
		go a.loop()
	}
	a.mu.Unlock()
	if ctx == nil {
		ctx = context.Background()
	}
	select {
	case <-r.done:
		return r.res, nil
	case <-ctx.Done():
		return model.ApplyResult{}, model.NewError(model.CodeTimeout, "等待下发结果超时（下发仍会完成）")
	}
}

func (a *Applier) loop() {
	for {
		a.mu.Lock()
		r := a.next
		if r == nil {
			a.active = false
			a.mu.Unlock()
			return
		}
		a.mu.Unlock()
		if wait := time.Until(r.first.Add(a.m.t.applyWindow)); wait > 0 {
			time.Sleep(wait)
		}
		a.mu.Lock()
		a.next = nil // 从这一刻起到达的请求进下一轮
		a.mu.Unlock()
		r.res = a.m.runApply(r.full, strings.Join(r.reasons, "; "))
		close(r.done)
		a.m.publish(model.EventApplyDone, r.res)
	}
}

// runApply 执行一轮下发。full 为 false 时只有出站相关输入变了。
func (m *Manager) runApply(full bool, reason string) model.ApplyResult {
	began := time.Now()
	m.opMu.Lock()
	defer m.opMu.Unlock()
	if m.closing() {
		return model.ApplyResult{Mode: model.ApplyNone, Error: model.NewError(model.CodeUnavailable, "面板正在退出")}
	}
	res := m.applyLocked(m.bg, full, reason)
	res.DurationMs = int(time.Since(began).Milliseconds())
	return res
}

// applyLocked 调用方持有 opMu。
func (m *Manager) applyLocked(ctx context.Context, full bool, reason string) model.ApplyResult {
	cur := m.current()
	if cur == nil {
		m.markDirty()
		return model.ApplyResult{Mode: model.ApplyNone, OK: true}
	}
	if cur.fallback {
		full = true // 正在跑直连兜底:尽快回到正常配置
	}
	if !full {
		if res, done := m.hotReplace(ctx, cur); done {
			return res
		}
	}
	return m.redeploy(ctx, reason)
}

// hotReplace 只有出站相关输入变了:按当前能力生成新配置,能热替换就热替换。done 为 false 表示改走重新部署
// (内核没有 hot_replace_outbounds 能力、出站以外也有变化、规划失败或替换失败)。
func (m *Manager) hotReplace(ctx context.Context, cur *runningKernel) (res model.ApplyResult, done bool) {
	m.mu.Lock()
	caps := slices.Clone(cur.caps)
	running := cur.config
	m.mu.Unlock()
	if !slices.Contains(caps, model.CapHotReplaceOutbounds) {
		return model.ApplyResult{}, false
	}
	m.invalidateProductRoutes(cur)
	failed := func(err *model.Error) (model.ApplyResult, bool) {
		return model.ApplyResult{Mode: model.ApplyHotReplace, Error: err}, true
	}
	doc, err := m.loadDocForDeploy(ctx)
	if err != nil {
		return failed(err)
	}
	proof := m.captureProductRoutes(ctx, doc.Revision)
	next, files, gerr := m.builder.GenerateWithFiles(ctx, doc, caps, ports.GenerateOptions{})
	if gerr != nil {
		return failed(toProcError(gerr, "生成内核配置失败"))
	}
	// 节点的直连名单等写在配置引用的本地文件里:先写好,内核按文件变化重新加载;配置本身只剩出站有变化,才能热替换。
	if err := m.writeLocalFiles(files); err != nil {
		return failed(err)
	}
	req, full, why, perr := m.planner(running, next)
	switch {
	case perr != nil:
		m.log.Warn("outbound plan failed; redeploying", "err", perr)
		return model.ApplyResult{}, false
	case full:
		m.log.Info("outbound changes cannot be hot-replaced; redeploying", "reason", why)
		return model.ApplyResult{}, false
	case len(req.Endpoints) == 0 && len(req.Outbounds) == 0 && len(req.Remove) == 0:
		if slices.Equal(running, next) {
			m.publishProductRoutes(ctx, cur, proof)
		}
		return model.ApplyResult{Mode: model.ApplyNone, OK: true}, true
	}
	view, verr := readConfigView(next)
	if verr != nil {
		return failed(model.Errorf(model.CodeInternal, "生成的内核配置无法使用：%s", verr))
	}
	// check 不通过时重新部署也会卡在同一处:旧进程照跑,直接报告原因。
	if err := m.writeAndCheck(ctx, fileNext, next); err != nil {
		return failed(err)
	}
	out, rerr := m.clash.ReplaceOutbounds(ctx, req)
	if rerr != nil {
		m.log.Warn("hot replace failed; redeploying", "err", reasonOf(rerr))
		return model.ApplyResult{}, false
	}
	if err := os.Rename(m.path(fileNext), m.path(fileRunning)); err != nil {
		m.log.Warn("config.json not updated after hot replace", "err", err)
	}
	m.mu.Lock()
	cur.config, cur.view, cur.genCaps = next, view, caps
	m.mu.Unlock()
	m.publishProductRoutes(ctx, cur, proof)
	return model.ApplyResult{Mode: model.ApplyHotReplace, OK: true, Created: out.Created, Replaced: out.Replaced, Removed: out.Removed}, true
}

// redeploy 按当前设置重新部署(同 Do(deploy)),结果记为最近一次操作。新生成的配置与运行中的正常配置逐字节相同时
// 不重启内核:结果为 none,不记操作。调用方持有 opMu。
func (m *Manager) redeploy(ctx context.Context, reason string) model.ApplyResult {
	m.log.Info("redeploying kernel", "reason", reason)
	m.takeOver()
	began := time.Now()
	res, perr := m.deployLocked(ctx, model.ActionDeploy, true)
	if perr == nil && res.unchanged {
		m.log.Info("kernel config unchanged; kernel not restarted", "reason", reason)
		return model.ApplyResult{Mode: model.ApplyNone, OK: true}
	}
	op := model.KernelOperation{
		Action: model.ActionDeploy, OK: res.ok, StartedAt: began.UTC(),
		DurationMs: int(time.Since(began).Milliseconds()), FallbackToDirect: res.fallback, Error: res.err,
	}
	m.recordOp(op, perr)
	if perr != nil {
		return model.ApplyResult{Mode: model.ApplyRedeploy, Error: perr}
	}
	return model.ApplyResult{Mode: model.ApplyRedeploy, OK: res.ok, Error: res.err}
}
