package tproxy

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"wayfinder/internal/model"
	"wayfinder/internal/ports"
	"wayfinder/internal/settings"
)

// eventBuffer 守护模块订阅事件总线的缓冲:退避期间(最长约 65 秒)到达的事件先排在这里。
const eventBuffer = 64

func init() {
	m := &tproxyModule{}
	ports.RegisterModule(ports.Module{Name: "tproxy", Order: ports.OrderRouting, Start: m.start, Stop: m.stop})
}

// tproxyModule 后台模块 "tproxy":运行 auto_redirect 的失败退避与降级守护(degrade.go 的 supervisor)。
type tproxyModule struct {
	mu     sync.Mutex
	cancel context.CancelFunc
	done   chan struct{}
}

func (m *tproxyModule) start(ctx context.Context, env *ports.Env) error {
	bus, err := ports.Lookup[ports.Bus](env.Hub)
	if err != nil {
		return err
	}
	runCtx, cancel := context.WithCancel(ports.WithHub(ctx, env.Hub))
	events, unsubscribe := bus.Subscribe(eventBuffer)
	s := newSupervisor(bus)
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer unsubscribe()
		// 先订阅再查一次内核状态:内核可能在本模块订阅之前就已因 auto_redirect 启动失败或改起了直连兜底,
		// 也可能已在正常运行(发布一次当前状态)。
		if st, err := kernelStatus(runCtx); err != nil {
			slog.Debug("transparent proxy supervisor: kernel status not available at start", "err", err)
		} else {
			s.handle(runCtx, model.Event{Type: model.EventKernelState, Data: st})
		}
		s.run(runCtx, events)
	}()
	m.mu.Lock()
	m.cancel, m.done = cancel, done
	m.mu.Unlock()
	return nil
}

func (m *tproxyModule) stop(ctx context.Context) error {
	m.mu.Lock()
	cancel, done := m.cancel, m.done
	m.mu.Unlock()
	if cancel == nil {
		return nil
	}
	cancel()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func newSupervisor(bus ports.Bus) *supervisor {
	return &supervisor{
		state:    sharedState,
		redeploy: redeploy,
		apply:    applyFull,
		publish:  bus.Publish,
		load:     loadSettings,
		sleep:    sleepContext,
		now:      time.Now,
		backoff:  defaultBackoff,
	}
}

func kernelStatus(ctx context.Context) (model.KernelStatus, error) {
	kc, err := ports.Use[ports.KernelController](ctx)
	if err != nil {
		return model.KernelStatus{}, err
	}
	return kc.Status(ctx)
}

// redeploy 按当前设置重新部署:内核启动即失败(failed)时 Applier 不会部署(它对未运行的内核回 none),
// 改经 KernelController 重新启动;其余状态交给 Applier 全量下发(跑着直连兜底时 K 总是全量部署,
// 内核未运行时它什么都不做)。
func redeploy(ctx context.Context, reason string) error {
	kc, err := ports.Use[ports.KernelController](ctx)
	if err != nil {
		return err
	}
	st, err := kc.Status(ctx)
	if err != nil {
		return err
	}
	if st.State != model.KernelFailed {
		return applyFull(ctx, reason)
	}
	op, err := kc.Do(ctx, model.ActionStart)
	if err != nil {
		return err
	}
	if op.OK {
		return nil
	}
	if op.Error != nil {
		return op.Error
	}
	return model.Errorf(model.CodeInternal, "内核%s未成功，且没有给出原因", op.Action)
}

// applyFull 经 Applier 全量下发,下发结果里的错误原样返回。
func applyFull(ctx context.Context, reason string) error {
	ap, err := ports.Use[ports.Applier](ctx)
	if err != nil {
		return err
	}
	res, err := ap.Apply(ctx, ports.ApplyRequest{Scope: ports.ApplyFull, Reason: reason})
	if err != nil {
		return err
	}
	if res.Error != nil {
		return res.Error
	}
	if !res.OK {
		return model.NewError(model.CodeInternal, "内核下发未成功，且没有给出原因")
	}
	return nil
}

func loadSettings(ctx context.Context) (*settings.Document, error) {
	store, err := ports.Use[settings.Store](ctx)
	if err != nil {
		return nil, err
	}
	return store.Load(ctx)
}

func sleepContext(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
