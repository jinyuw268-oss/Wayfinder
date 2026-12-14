package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/url"
	"strconv"
	"sync"
	"time"

	"wayfinder/internal/model"
	"wayfinder/internal/ports"
)

const (
	// sampleFresh 概览与内存接口采用的样本有效期。
	sampleFresh = 3 * time.Second
	// memoryWait 内存接口在没有新样本时等下一条的上限。
	memoryWait = 2 * time.Second
	// calibrateEvery 流量总量用内核连接表校准的间隔。
	calibrateEvery = 30 * time.Second
	// logQueue 日志实时流每个订阅者的缓冲条数。
	logQueue = 256
)

var (
	errNotReady      = model.NewError(model.CodeUnavailable, "实时态模块未就绪")
	errStopped       = model.NewError(model.CodeUnavailable, "实时态模块已停止")
	errNoTraffic     = model.NewError(model.CodeUnavailable, "尚未收到内核的流量数据")
	errNoMemory      = model.NewError(model.CodeUnavailable, "尚未收到内核的内存数据")
	errMemoryTimeout = model.NewError(model.CodeTimeout, "等待内核内存数据超时")
)

// instance Hub 里登记的实时态模块实例。接口类型不导出,只有本包能按它取到实例。
type instance interface {
	runtimeService() *Service
}

// Service 实时态模块的一个实例:各实时流的上游订阅中枢与最近日志。经 FromHub 取得。
type Service struct {
	hub      *ports.Hub
	clk      clock
	procRoot string
	g        *group
	ring     *logRing

	logs    *feed[model.LogEntry]
	traffic *feed[model.TrafficSample]
	memory  *feed[model.MemSample]

	connMu sync.Mutex
	conns  map[time.Duration]*feed[model.ConnectionsSnapshot]

	// teeLogger / prevLogger 由 teeMu 保护,见 installTee。
	teeLogger  *slog.Logger
	prevLogger *slog.Logger
}

func (s *Service) runtimeService() *Service { return s }

// FromHub 取 hub 里登记的实时态模块实例;模块未启动时返回 unavailable。
func FromHub(h *ports.Hub) (*Service, error) {
	inst, err := ports.Lookup[instance](h)
	if err != nil {
		return nil, errNotReady
	}
	return inst.runtimeService(), nil
}

// use 接口实现取实例:请求 context 里的 Hub 没有实例,或实例已停止时返回 unavailable。
func use(ctx context.Context) (*Service, error) {
	s, err := FromHub(ports.HubFrom(ctx))
	if err != nil {
		return nil, err
	}
	if s.g.ctx.Err() != nil {
		return nil, errStopped
	}
	return s, nil
}

var _ ports.LogHistory = (*Service)(nil)

// RecentLogs 按时间从旧到新返回级别不低于 least 的最后 limit 条最近日志(内核与面板两种来源);
// limit ≤ 0 时取缓冲里满足级别的全部。模块启动时以 ports.LogHistory 登记,供诊断导出使用。
func (s *Service) RecentLogs(least model.LogLevel, limit int) []model.LogEntry {
	return s.ring.recent(least, limit)
}

// newService 建一个实例;parent 结束时全部后台任务随之结束。procRoot 为空时不读 /proc。
func newService(parent context.Context, hub *ports.Hub, clk clock, procRoot string) *Service {
	s := &Service{
		hub:      hub,
		clk:      clk,
		procRoot: procRoot,
		g:        newGroup(parent),
		ring:     newLogRing(recentLogCap),
		conns:    map[time.Duration]*feed[model.ConnectionsSnapshot]{},
	}
	s.logs = newFeed(feedConfig[model.LogEntry]{hub: hub, clk: clk, g: s.g, connect: s.connectLogs, quiet: true})
	s.traffic = newFeed(feedConfig[model.TrafficSample]{hub: hub, clk: clk, g: s.g, connect: s.connectTraffic, fresh: sampleFresh})
	s.memory = newFeed(feedConfig[model.MemSample]{hub: hub, clk: clk, g: s.g, connect: s.connectMemory, fresh: sampleFresh})
	return s
}

// start 装上面板日志的包装,打开常开的上游连接,并在内核转为运行时立即重连。
func (s *Service) start() {
	s.installTee()
	s.logs.start()
	s.traffic.start()
	s.memory.start()
	s.watchKernel()
}

// stop 恢复默认 logger,停止全部上游连接与实时流并等它们退出。
func (s *Service) stop(ctx context.Context) error {
	s.uninstallTee()
	return s.g.close(ctx)
}

// watchKernel 订阅事件总线:内核转为运行时唤醒全部中枢立即重连。没有事件总线时只靠退避重连。
func (s *Service) watchKernel() {
	bus, err := ports.Lookup[ports.Bus](s.hub)
	if err != nil {
		return
	}
	events, cancel := bus.Subscribe(16)
	ok := s.g.spawn(func() {
		defer cancel()
		for {
			select {
			case <-s.g.ctx.Done():
				return
			case e, open := <-events:
				if !open {
					return
				}
				if e.Type == model.EventKernelState && kernelRunning(e.Data) {
					s.wakeAll()
				}
			}
		}
	})
	if !ok {
		cancel()
	}
}

func kernelRunning(data any) bool {
	switch st := data.(type) {
	case model.KernelStatus:
		return st.State == model.KernelRunning
	case *model.KernelStatus:
		return st != nil && st.State == model.KernelRunning
	}
	return false
}

func (s *Service) wakeAll() {
	s.logs.wake()
	s.traffic.wake()
	s.memory.wake()
	s.connMu.Lock()
	defer s.connMu.Unlock()
	for _, f := range s.conns {
		f.wake()
	}
}

// panelLog 收一条面板日志:写进最近日志并推给日志实时流。
func (s *Service) panelLog(e model.LogEntry) {
	if e.Message == "" {
		return
	}
	s.ring.add(e)
	s.logs.broadcast(e)
}

func (s *Service) connectLogs(ctx context.Context, up upstream, sess session[model.LogEntry]) error {
	q := url.Values{"level": {string(model.LogDebug)}}
	return up.clash.Stream(ctx, ports.StreamLogs, q, func(raw json.RawMessage) error {
		now := s.clk.Now()
		e, ok, err := logEntry(raw, now)
		if err != nil {
			return err
		}
		sess.alive()
		if ok {
			s.ring.add(e)
			sess.emit(e, now)
		}
		return nil
	})
}

// connectTraffic 以内核连接表的累计值为基数(取不到就不连,免得发出没有总量的样本),
// 累加每秒增量,每 calibrateEvery 用连接表校准一次;校准失败时沿用累加值,下一轮再校准。
func (s *Service) connectTraffic(ctx context.Context, up upstream, sess session[model.TrafficSample]) error {
	base, err := up.clash.Connections(ctx)
	if err != nil {
		return err
	}
	upTotal, downTotal := base.UploadTotal, base.DownloadTotal
	nextCalibration := s.clk.Now().Add(calibrateEvery)
	return up.clash.Stream(ctx, ports.StreamTraffic, nil, func(raw json.RawMessage) error {
		upBps, downBps, err := decodeTraffic(raw)
		if err != nil {
			return err
		}
		sess.alive()
		upTotal += upBps
		downTotal += downBps
		now := s.clk.Now()
		if !now.Before(nextCalibration) {
			if c, err := up.clash.Connections(ctx); err == nil {
				upTotal, downTotal = c.UploadTotal, c.DownloadTotal
			}
			nextCalibration = now.Add(calibrateEvery)
		}
		sess.emit(model.TrafficSample{
			UpBps: upBps, DownBps: downBps, UpTotalBytes: upTotal, DownTotalBytes: downTotal, At: now.UTC(),
		}, now)
		return nil
	})
}

// connectMemory 内核进程号在每次(重)连时从内核状态刷新,供读 /proc 的常驻内存。
func (s *Service) connectMemory(ctx context.Context, up upstream, sess session[model.MemSample]) error {
	pid := 0
	if up.kernel != nil {
		pid = up.kernel.PID
	}
	procRSS := func() (int64, bool) { return readProcRSS(s.procRoot, pid) }
	return up.clash.Stream(ctx, ports.StreamMemory, nil, func(raw json.RawMessage) error {
		now := s.clk.Now()
		m, ok, err := memorySample(raw, procRSS, now.UTC())
		if err != nil {
			return err
		}
		sess.alive()
		if ok {
			sess.emit(m, now)
		}
		return nil
	})
}

func (s *Service) connectConnections(ctx context.Context, up upstream, sess session[model.ConnectionsSnapshot], q url.Values) error {
	return up.clash.Stream(ctx, ports.StreamConnections, q, func(raw json.RawMessage) error {
		c, err := decodeConnections(raw)
		if err != nil {
			return err
		}
		sess.alive()
		now := s.clk.Now()
		sess.emit(connectionsSnapshot(c, now.UTC()), now)
		return nil
	})
}

// subscribeConnections 取(没有就建)该间隔的连接表中枢并加入一个订阅者。
func (s *Service) subscribeConnections(interval time.Duration) (*feed[model.ConnectionsSnapshot], *subscriber[model.ConnectionsSnapshot]) {
	s.connMu.Lock()
	defer s.connMu.Unlock()
	f := s.conns[interval]
	if f == nil {
		q := url.Values{"interval": {strconv.FormatInt(interval.Milliseconds(), 10)}}
		f = newFeed(feedConfig[model.ConnectionsSnapshot]{
			hub: s.hub, clk: s.clk, g: s.g, onDemand: true, fresh: max(sampleFresh, 2*interval),
			connect: func(ctx context.Context, up upstream, sess session[model.ConnectionsSnapshot]) error {
				return s.connectConnections(ctx, up, sess, q)
			},
		})
		s.conns[interval] = f
	}
	return f, f.subscribe(1, false, nil)
}

// unsubscribeConnections 移除订阅者;最后一个离开时中枢断开上游并被丢弃。
func (s *Service) unsubscribeConnections(interval time.Duration, f *feed[model.ConnectionsSnapshot], sub *subscriber[model.ConnectionsSnapshot]) {
	s.connMu.Lock()
	defer s.connMu.Unlock()
	if f.unsubscribe(sub) && s.conns[interval] == f {
		delete(s.conns, interval)
	}
}

// freshConnections 各连接表中枢里 sampleFresh 内最新的快照。
func (s *Service) freshConnections(now time.Time) (model.ConnectionsSnapshot, bool) {
	s.connMu.Lock()
	defer s.connMu.Unlock()
	var (
		best   model.ConnectionsSnapshot
		bestAt time.Time
		found  bool
	)
	for _, f := range s.conns {
		if v, at, ok := f.freshSample(now, sampleFresh); ok && (!found || at.After(bestAt)) {
			best, bestAt, found = v, at, true
		}
	}
	return best, found
}

// memoryNow 有效期内的最新内存样本;没有就等下一条(最多 memoryWait),仍没有时返回中枢当前的错误或超时。
func (s *Service) memoryNow(ctx context.Context) (model.MemSample, error) {
	if v, _, ok := s.memory.freshSample(s.clk.Now(), sampleFresh); ok {
		return v, nil
	}
	sub := s.memory.subscribe(1, false, nil)
	defer s.memory.unsubscribe(sub)
	t := s.clk.NewTimer(memoryWait)
	defer t.Stop()
	for {
		if items, _ := sub.take(); len(items) > 0 {
			return items[len(items)-1], nil
		}
		select {
		case <-sub.notify:
		case <-t.C():
			return model.MemSample{}, s.memory.reason(errMemoryTimeout)
		case <-ctx.Done():
			return model.MemSample{}, errMemoryTimeout
		case <-s.g.ctx.Done():
			return model.MemSample{}, errStopped
		}
	}
}

// stream 运行一条实时流的推送:登记为后台任务(停止时等它退出),模块停止时随之结束。
func (s *Service) stream(ctx context.Context, run func(ctx context.Context) error) error {
	if !s.g.enter() {
		return errStopped
	}
	defer s.g.leave()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(s.g.ctx, cancel)()
	return run(ctx)
}

// module 经模块登记启动的实例。模块的 Stop 拿不到 Hub,由它记着要停哪些实例;接口实现只经 Hub 取实例。
type module struct {
	mu       sync.Mutex
	services []*Service
}

func (m *module) start(ctx context.Context, env *ports.Env) error {
	s := newService(ctx, env.Hub, realClock{}, defaultProcRoot())
	ports.Provide[instance](env.Hub, s)
	ports.Provide[ports.LogHistory](env.Hub, s)
	s.start()
	m.mu.Lock()
	m.services = append(m.services, s)
	m.mu.Unlock()
	return nil
}

func (m *module) stop(ctx context.Context) error {
	m.mu.Lock()
	list := m.services
	m.services = nil
	m.mu.Unlock()
	var errs []error
	for _, s := range list {
		if err := s.stop(ctx); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}
