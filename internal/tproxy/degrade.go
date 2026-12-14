package tproxy

import (
	"context"
	stdjson "encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"wayfinder/internal/model"
	"wayfinder/internal/settings"
)

// tproxyState 透明代理的进程内运行态:auto_redirect 是否已降级为纯 tun 及原因,以及最近一次生成的配置里
// 写入的放行位。降级只记在进程内:面板重启后重新尝试 auto_redirect(路由器上的 nftables 环境可能已经修好,
// 记到设置里会让 auto_redirect 再也不被尝试)。
type tproxyState struct {
	mu       sync.Mutex
	degraded bool
	reason   string
	passMark string
	// forceSourceMissing 最近一次生成时,生效方式是 auto_redirect 且内核没报 force_source。
	forceSourceMissing bool
	// epoch 每次 reset 加一;进行中的退避发现它变了就放弃,不再降级。
	epoch uint64
}

// sharedState 进程内唯一的一份运行态:配置分段、接口、Status 与守护模块都读写它。
var sharedState = &tproxyState{}

func (s *tproxyState) snapshot() (degraded bool, reason, passMark string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.degraded, s.reason, s.passMark
}

func (s *tproxyState) currentEpoch() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.epoch
}

// degrade 在 epoch 未变且尚未降级时置为降级,返回是否生效。
func (s *tproxyState) degrade(epoch uint64, reason string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.degraded || s.epoch != epoch {
		return false
	}
	s.degraded, s.reason = true, reason
	return true
}

// reset 清除降级并作废进行中的退避,返回调用前是否处于降级。
func (s *tproxyState) reset() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	was := s.degraded
	s.degraded, s.reason = false, ""
	s.epoch++
	return was
}

func (s *tproxyState) setPassMark(pm string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.passMark = pm
}

func (s *tproxyState) setForceSourceMissing(missing bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.forceSourceMissing = missing
}

func (s *tproxyState) forceSourceMissingNow() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.forceSourceMissing
}

// autoRedirectFailureMarkers 认定「auto_redirect 规则提交失败」的错误原文片段,取自上游 sing-tun v0.9.3 的
// autoRedirect.Start(redirect_linux.go)。这几段文字只出现在 auto_redirect 的装配路径上,纯 tun 不会产生;
// 内核把它们接在 "auto-redirect: " 之后报出,如
// "post-start inbound/tun[tun-in]: auto-redirect: setup nftables: flush nftables: …"。
var autoRedirectFailureMarkers = []string{
	"missing nftables support", // 连不上 nftables(内核缺 nf_tables,或权限不足)
	"setup nftables",           // 建表、建集合、写 fw4 兼容规则或整体提交(flush)失败
	"setup redirect routes",    // nft 规则已提交,但标记模式的策略路由装不上(内核随即撤掉 nft 规则)
}

func isAutoRedirectFailure(text string) bool {
	low := strings.ToLower(text)
	for _, m := range autoRedirectFailureMarkers {
		if strings.Contains(low, m) {
			return true
		}
	}
	return false
}

// failureReason 若 e 的消息或补充里有 auto_redirect 规则提交失败的原文,返回那段文字(只去掉首尾空白)。
// 原样保留、不截短:内核管理模块的启动失败文字是一句说明加内核输出的最后几行,真正的失败原因
// (如 "auto-redirect: setup nftables: …")在最后;文字长了由界面折行。
func failureReason(e *model.Error) (string, bool) {
	if e == nil {
		return "", false
	}
	texts := []string{e.Message}
	switch d := e.Detail.(type) {
	case nil:
	case string:
		texts = append(texts, d)
	default:
		if b, err := stdjson.Marshal(d); err == nil {
			texts = append(texts, string(b))
		}
	}
	for _, t := range texts {
		if isAutoRedirectFailure(t) {
			return strings.TrimSpace(t), true
		}
	}
	return "", false
}

func asModelError(err error) *model.Error {
	var e *model.Error
	if errors.As(err, &e) {
		return e
	}
	return model.NewError(model.CodeInternal, err.Error())
}

// redeployFunc 按当前设置重新部署内核;返回 nil 表示没有失败(新配置已在运行,或内核不在运行、无需部署)。
type redeployFunc func(ctx context.Context, reason string) error

// supervisor 订阅事件总线:识别 auto_redirect 规则提交失败(内核 failed,或改起了直连兜底),按退避重新部署,
// 仍失败才降级为纯 tun;内核被重新启动成功或透明代理设置变化后清除降级;内核每起一个正常配置的新进程都发布一次
// 当前状态。事件在一个 goroutine 里顺序处理,同一次失败的多条事件只触发一次。
type supervisor struct {
	state *tproxyState
	// redeploy 重试与降级用:内核运行中全量下发;内核启动即失败(failed)时重新启动它。
	redeploy redeployFunc
	// apply 恢复用:只向运行中的内核全量下发,不启动内核。
	apply   redeployFunc
	publish func(model.Event)
	load    func(ctx context.Context) (*settings.Document, error)
	sleep   func(ctx context.Context, d time.Duration) error
	now     func() time.Time
	backoff []time.Duration

	// settledAt 上一次失败处理结束的时刻:早于它发布的失败事件已经处理过(包括本模块重试引起的),
	// 早于它开始的内核启动 / 重启(包括本模块自己发起的)也不算「内核被重新启动」。
	settledAt time.Time
	// announcedPID / announcedStart 最近一次为之发布过当前状态的内核进程(见 freshProcess)。
	announcedPID   int
	announcedStart time.Time
}

// defaultBackoff 重试间隔:共 3 次,仍失败才降级。
var defaultBackoff = []time.Duration{5 * time.Second, 15 * time.Second, 45 * time.Second}

func (s *supervisor) run(ctx context.Context, events <-chan model.Event) {
	for {
		select {
		case <-ctx.Done():
			return
		case e, ok := <-events:
			if !ok {
				return
			}
			s.handle(ctx, e)
		}
	}
}

func (s *supervisor) handle(ctx context.Context, e model.Event) {
	switch e.Type {
	case model.EventKernelState:
		st, ok := eventData[model.KernelStatus](e.Data)
		if !ok {
			return
		}
		switch st.State {
		case model.KernelFailed:
			if reason, ok := failureReason(st.Error); ok {
				s.onFailure(ctx, e.At, reason)
			}
		case model.KernelRunning:
			if reason, ok := fallbackFailure(st); ok {
				s.onFailure(ctx, e.At, reason)
				return
			}
			fresh := s.freshProcess(st)
			if s.restartedSinceSettled(st.LastOperation) && s.recover(ctx, "kernel restarted") {
				return // recover 已发布当前状态
			}
			if fresh {
				s.announce(ctx)
			}
		}
	case model.EventApplyDone:
		if r, ok := eventData[model.ApplyResult](e.Data); ok {
			if reason, ok := failureReason(r.Error); ok {
				s.onFailure(ctx, e.At, reason)
			}
		}
	case model.EventSettingsChanged:
		// 接口保存时已同步清除;这里兜住其他写入透明代理设置的途径(如恢复备份)。
		if c, ok := eventData[model.SettingsChange](e.Data); ok && slices.Contains(c.Sections, string(settings.SectionTProxy)) {
			s.recover(ctx, "transparent proxy settings changed")
		}
	}
}

// fallbackFailure 内核正跑着直连兜底、改用兜底的原因是 auto_redirect 规则提交失败时,返回那段原文。内核管理模块的启动、
// 重启、开机自启与下发遇到启动后失败时不进 failed,而是改起直连兜底:state 为 running,Error 为改用兜底的原因
// (兜底运行时才有),LastOperation 的 FallbackToDirect 为真、Error 为正常配置的失败原文。Error 为空即正常配置在跑,
// 留着的 LastOperation 不算。
func fallbackFailure(st model.KernelStatus) (string, bool) {
	if st.State != model.KernelRunning || st.Error == nil {
		return "", false
	}
	if reason, ok := failureReason(st.Error); ok {
		return reason, true
	}
	if op := st.LastOperation; op != nil && op.FallbackToDirect {
		return failureReason(op.Error)
	}
	return "", false
}

// freshProcess 报告 st 是否为还没发布过当前状态的、以正常配置运行的内核进程(PID 或启动时刻与上次发布时不同),
// 是就记下它。内核管理模块每起一个新进程就清空已收到的透明代理状态,收到本模块的事件才重新显示;同一进程的状态再次到达
// (包括内核管理模块收到事件后重发的)不算,免得两边来回发布。直连兜底的进程(Error 不为空)不算:透明代理没有生效。
func (s *supervisor) freshProcess(st model.KernelStatus) bool {
	if st.State != model.KernelRunning || st.Error != nil || st.PID == 0 {
		return false
	}
	var started time.Time
	if st.StartedAt != nil {
		started = *st.StartedAt
	}
	if st.PID == s.announcedPID && started.Equal(s.announcedStart) {
		return false
	}
	s.announcedPID, s.announcedStart = st.PID, started
	return true
}

// restartedSinceSettled 报告 op 是否为上一次失败处理结束之后开始、并且成功的内核启动或重启。
func (s *supervisor) restartedSinceSettled(op *model.KernelOperation) bool {
	if op == nil || !op.OK || op.FallbackToDirect {
		return false
	}
	if op.Action != model.ActionStart && op.Action != model.ActionRestart {
		return false
	}
	return op.StartedAt.After(s.settledAt)
}

// onFailure 处理一次 auto_redirect 规则提交失败:设置为 auto_redirect 且尚未降级时按退避重新部署,
// 每次仍是这类失败才继续;重试用完仍失败就降级为纯 tun、重新部署并发布降级事件。
// at 为零值(模块启动时查到的内核状态)时不与已处理过的事件比较。
func (s *supervisor) onFailure(ctx context.Context, at time.Time, reason string) {
	if !at.IsZero() && !at.After(s.settledAt) {
		return
	}
	defer func() { s.settledAt = s.now() }()
	epoch := s.state.currentEpoch()
	if degraded, _, _ := s.state.snapshot(); degraded || !s.wantsAutoRedirect(ctx) {
		return
	}
	for i, delay := range s.backoff {
		if s.sleep(ctx, delay) != nil {
			return
		}
		if s.state.currentEpoch() != epoch || !s.wantsAutoRedirect(ctx) {
			return // 期间用户保存了透明代理设置,由那次保存重新部署
		}
		err := s.redeploy(ctx, fmt.Sprintf("retry auto_redirect after nftables failure (%d/%d)", i+1, len(s.backoff)))
		if err == nil {
			slog.Info("auto_redirect retry passed without an nftables failure", "attempt", i+1)
			return
		}
		r, ok := failureReason(asModelError(err))
		if !ok {
			slog.Warn("auto_redirect retry stopped: the kernel failed for another reason", "attempt", i+1, "err", err)
			return
		}
		reason = r
	}
	if !s.state.degrade(epoch, reason) {
		return
	}
	slog.Warn("auto_redirect still fails after retries, transparent proxy degraded to pure tun", "reason", reason)
	if err := s.redeploy(ctx, "degrade transparent proxy to pure tun"); err != nil {
		slog.Error("redeploy with pure tun failed", "err", err)
	}
	s.announce(ctx)
}

// recover 清除降级(重新尝试 auto_redirect):发布恢复事件并向运行中的内核重新下发,返回 true。
// 不在降级时什么都不做,返回 false。
func (s *supervisor) recover(ctx context.Context, why string) bool {
	if !s.state.reset() {
		return false
	}
	slog.Info("trying auto_redirect again", "why", why)
	s.announce(ctx)
	if err := s.apply(ctx, "retry auto_redirect: "+why); err != nil {
		slog.Warn("redeploy with auto_redirect failed", "why", why, "err", err)
	}
	return true
}

func (s *supervisor) wantsAutoRedirect(ctx context.Context) bool {
	doc, err := s.load(ctx)
	if err != nil {
		slog.Warn("transparent proxy supervisor cannot read settings", "err", err)
		return false
	}
	return doc.TProxy.Mode == model.TProxyAutoRedirect
}

// announce 按当前设置与运行态发布一条 tproxy.degraded 事件(降级与恢复同类,以 Degraded 区分)。
func (s *supervisor) announce(ctx context.Context) {
	doc, err := s.load(ctx)
	if err != nil {
		slog.Warn("transparent proxy status not published: settings unavailable", "err", err)
		return
	}
	s.publish(transparentEvent(statusOf(doc, s.state)))
}

func transparentEvent(st model.TransparentProxyStatus) model.Event {
	return model.Event{Type: model.EventTransparentDegraded, Data: st}
}

// eventData 取事件数据:发布方放值或指针都认。
func eventData[T any](data any) (T, bool) {
	switch v := data.(type) {
	case T:
		return v, true
	case *T:
		if v != nil {
			return *v, true
		}
	}
	var zero T
	return zero, false
}
