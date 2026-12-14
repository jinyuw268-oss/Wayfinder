package runtime

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"wayfinder/internal/apiregistry"
	"wayfinder/internal/model"
	"wayfinder/internal/ports"
)

const (
	backoffMin = time.Second
	backoffMax = 15 * time.Second
	// errorResend 持续失败期间向客户端重发错误的间隔。
	errorResend = 30 * time.Second
	// quietGrace 可以长时间没有消息的流(日志):Stream 持续这么久没有返回,即视为已连上并清除失败状态。
	// Clash.Stream 在连不上或握手被拒时立即返回,连上之后才会一直阻塞;但内核接受了连接却迟迟不回应升级时
	// (进程卡住),要等握手时限才返回(内核客户端的 Stream 拨号与握手共用内核管理接口的请求时限,10 秒)。
	// 取它之上再留 2 秒,免得把卡在握手上的连接当成已连上:那样错误提示会时有时无,退避也会被重置。
	quietGrace = 12 * time.Second
)

var (
	errKernelNotRunning = model.NewError(model.CodeUnavailable, "内核未运行")
	errStreamClosed     = model.NewError(model.CodeKernelUnreachable, "内核实时流已断开")
)

// upstream 一次连接用到的上游:内核管理接口客户端,以及连接前读到的内核状态(读不到时为 nil)。
type upstream struct {
	clash  ports.Clash
	kernel *model.KernelStatus
}

// session 连接函数手里的回调:每收到一条上游消息调 alive,有可发出的数据时调 emit。
type session[T any] struct {
	f *feed[T]
	r *runner
}

func (s session[T]) alive() { s.f.markAlive(s.r) }

func (s session[T]) emit(v T, at time.Time) { s.f.emit(s.r, v, at) }

// feedConfig 一个上游订阅中枢的参数。
type feedConfig[T any] struct {
	hub *ports.Hub
	clk clock
	g   *group
	// connect 连上上游并持续读取,直到 ctx 结束或连接断开。
	connect func(ctx context.Context, up upstream, s session[T]) error
	// onDemand 为 true 时只在有订阅者时连接上游,最后一个订阅者离开即断开。
	onDemand bool
	// quiet 为 true 时上游可以长时间没有消息(见 quietGrace)。
	quiet bool
	// fresh 最新样本的保留期:新订阅者加入时,保留期内的最新样本立即给它;为 0 时不保留。
	fresh time.Duration
}

// runner 一个上游连接循环;中枢只认当前的 runner,已被替换的 runner 的回调一律忽略。
type runner struct {
	cancel context.CancelFunc
	gotMsg atomic.Bool
}

// feed 一种实时流的订阅中枢:只开一条上游连接,扇出给全部订阅者;失败时记下原因并按指数退避重连。
type feed[T any] struct {
	cfg  feedConfig[T]
	kick chan struct{}

	mu        sync.Mutex
	subs      map[*subscriber[T]]struct{}
	err       *model.Error
	errSeq    uint64 // 失败状态每次变化(开始、原因变化、恢复)加一
	latest    T
	latestAt  time.Time
	hasLatest bool
	run       *runner
}

func newFeed[T any](cfg feedConfig[T]) *feed[T] {
	return &feed[T]{cfg: cfg, kick: make(chan struct{}, 1), subs: map[*subscriber[T]]struct{}{}}
}

// start 启动常开中枢的上游连接循环。
func (f *feed[T]) start() {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.run == nil {
		f.startRunnerLocked()
	}
}

func (f *feed[T]) startRunnerLocked() {
	ctx, cancel := context.WithCancel(f.cfg.g.ctx)
	r := &runner{cancel: cancel}
	if !f.cfg.g.spawn(func() {
		defer cancel()
		f.loop(ctx, r)
	}) {
		cancel()
		return
	}
	f.run = r
}

// wake 让处于退避等待中的连接循环立即重连(内核转为运行时)。
func (f *feed[T]) wake() {
	select {
	case f.kick <- struct{}{}:
	default:
	}
}

func (f *feed[T]) loop(ctx context.Context, r *runner) {
	delay := backoffMin
	for {
		select {
		case <-f.kick: // 连接之前的唤醒已经过时
		default:
		}
		err := f.attempt(ctx, r)
		if ctx.Err() != nil {
			return
		}
		if r.gotMsg.Swap(false) {
			delay = backoffMin
		}
		f.fail(r, err)
		t := f.cfg.clk.NewTimer(delay)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C():
		case <-f.kick:
			t.Stop()
		}
		delay = min(delay*2, backoffMax)
	}
}

// attempt 连接一次上游,返回连接结束的原因。
func (f *feed[T]) attempt(ctx context.Context, r *runner) error {
	up, err := f.upstream(ctx)
	if err != nil {
		return err
	}
	if f.cfg.quiet {
		stop := f.graceWatch(r)
		defer stop()
	}
	if err := f.cfg.connect(ctx, up, session[T]{f, r}); err != nil {
		return err
	}
	return errStreamClosed
}

// graceWatch 连接持续 quietGrace 仍未结束即视为已连上;返回的函数结束观察并等观察的 goroutine 退出。
func (f *feed[T]) graceWatch(r *runner) func() {
	t := f.cfg.clk.NewTimer(quietGrace)
	done := make(chan struct{})
	exited := make(chan struct{})
	go func() {
		defer close(exited)
		select {
		case <-t.C():
			f.markAlive(r)
		case <-done:
		}
	}()
	return func() {
		t.Stop()
		close(done)
		<-exited
	}
}

// upstream 连接前的检查:内核管理接口客户端未接线时返回该错误;内核进程管理可用且内核不在运行时返回「内核未运行」。
func (f *feed[T]) upstream(ctx context.Context) (upstream, error) {
	clash, err := ports.Lookup[ports.Clash](f.cfg.hub)
	if err != nil {
		return upstream{}, err
	}
	up := upstream{clash: clash}
	if kc, err := ports.Lookup[ports.KernelController](f.cfg.hub); err == nil {
		if st, err := kc.Status(ctx); err == nil {
			if st.State != model.KernelRunning {
				return upstream{}, errKernelNotRunning
			}
			up.kernel = &st
		}
	}
	return up, nil
}

func (f *feed[T]) markAlive(r *runner) {
	r.gotMsg.Store(true)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.run != r || f.err == nil {
		return
	}
	f.err = nil
	f.errSeq++
	f.notifyLocked()
}

func (f *feed[T]) emit(r *runner, v T, at time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.run != r {
		return
	}
	if f.cfg.fresh > 0 {
		f.latest, f.latestAt, f.hasLatest = v, at, true
	}
	for s := range f.subs {
		s.push(v)
	}
}

// broadcast 发给全部订阅者,不经上游(面板自己的日志)。
func (f *feed[T]) broadcast(v T) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for s := range f.subs {
		s.push(v)
	}
}

func (f *feed[T]) fail(r *runner, err error) {
	e := apiregistry.AsError(err)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.run != r {
		return
	}
	if f.err != nil && f.err.Code == e.Code && f.err.Message == e.Message {
		return
	}
	f.err = e
	f.errSeq++
	f.notifyLocked()
}

func (f *feed[T]) notifyLocked() {
	for s := range f.subs {
		s.signal()
	}
}

// state 当前的失败原因(没有失败时为 nil)与失败状态的序号。
func (f *feed[T]) state() (*model.Error, uint64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.err, f.errSeq
}

// freshSample 收到不超过 maxAge 的最新样本与其收到的时刻。
func (f *feed[T]) freshSample(now time.Time, maxAge time.Duration) (T, time.Time, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.hasLatest || now.Sub(f.latestAt) > maxAge {
		var zero T
		return zero, time.Time{}, false
	}
	return f.latest, f.latestAt, true
}

// reason 拿不到样本的原因:中枢处于失败状态时为该原因,否则为 fallback。
func (f *feed[T]) reason(fallback *model.Error) *model.Error {
	if e, _ := f.state(); e != nil {
		return e
	}
	return fallback
}

// subscribe 加入一个订阅者:limit 为缓冲条数,countDrops 为 true 时记下溢出丢弃的条数,keep 为空表示全收。
// 保留期内的最新样本立即放进缓冲;按需中枢在第一个订阅者到来时连接上游。
func (f *feed[T]) subscribe(limit int, countDrops bool, keep func(T) bool) *subscriber[T] {
	s := &subscriber[T]{notify: make(chan struct{}, 1), limit: limit, countDrops: countDrops, keep: keep}
	now := f.cfg.clk.Now()
	f.mu.Lock()
	defer f.mu.Unlock()
	f.subs[s] = struct{}{}
	if f.hasLatest && now.Sub(f.latestAt) <= f.cfg.fresh {
		s.push(f.latest)
	}
	if f.cfg.onDemand && f.run == nil {
		f.startRunnerLocked()
	}
	return s
}

// unsubscribe 移除订阅者,返回是否已没有订阅者;按需中枢随之断开上游并清空状态。
func (f *feed[T]) unsubscribe(s *subscriber[T]) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.subs, s)
	if len(f.subs) > 0 {
		return false
	}
	if f.cfg.onDemand && f.run != nil {
		f.run.cancel()
		f.run = nil
		f.err = nil
		var zero T
		f.latest, f.latestAt, f.hasLatest = zero, time.Time{}, false
	}
	return true
}

// serve 把订阅者收到的数据与中枢的失败状态推给客户端,直到 ctx 结束。
// 失败状态:刚订阅时已在失败即发一次;失败开始、错误码或原文变化时再发;持续失败期间每 errorResend 重发。
// 失败期间仍有数据发出时(日志流里的面板日志)随后再发一次当前错误:前端收到数据会清掉错误提示,这样提示不会丢。
// notice 不为空时,订阅者有溢出丢弃的条数时在追上后补发一条说明。
func (f *feed[T]) serve(ctx context.Context, sub *subscriber[T], w apiregistry.StreamWriter, notice func(dropped int) T) error {
	var (
		sentSeq uint64
		resend  timer
	)
	stopResend := func() {
		if resend != nil {
			resend.Stop()
			resend = nil
		}
	}
	defer stopResend()
	for {
		items, dropped := sub.take()
		for _, v := range items {
			if err := w.Send(ctx, v); err != nil {
				return err
			}
		}
		sent := len(items) > 0
		if dropped > 0 && notice != nil {
			if err := w.Send(ctx, notice(dropped)); err != nil {
				return err
			}
			sent = true
		}
		switch e, seq := f.state(); {
		case e == nil:
			stopResend()
		case seq != sentSeq || sent:
			if err := w.SendError(ctx, e); err != nil {
				return err
			}
			sentSeq = seq
			stopResend()
			resend = f.cfg.clk.NewTimer(errorResend)
		}
		var resendC <-chan time.Time
		if resend != nil {
			resendC = resend.C()
		}
		select {
		case <-ctx.Done():
			return nil
		case <-sub.notify:
		case <-resendC:
			resend = nil
			sentSeq = 0 // 仍在失败就在循环开头重发
		}
	}
}

// subscriber 一个订阅者的有界缓冲。满了丢最旧的;countDrops 为 true 时记下丢了多少条。
type subscriber[T any] struct {
	notify     chan struct{}
	limit      int
	countDrops bool
	keep       func(T) bool

	mu      sync.Mutex
	queue   []T
	dropped int
}

func (s *subscriber[T]) push(v T) {
	if s.keep != nil && !s.keep(v) {
		return
	}
	s.mu.Lock()
	if len(s.queue) >= s.limit {
		n := len(s.queue) - s.limit + 1
		clear(s.queue[:n])
		s.queue = s.queue[n:]
		if s.countDrops {
			s.dropped += n
		}
	}
	s.queue = append(s.queue, v)
	s.mu.Unlock()
	s.signal()
}

func (s *subscriber[T]) signal() {
	select {
	case s.notify <- struct{}{}:
	default:
	}
}

// take 取走缓冲里的全部条目与丢弃计数。
func (s *subscriber[T]) take() ([]T, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	items, dropped := s.queue, s.dropped
	s.queue, s.dropped = nil, 0
	return items, dropped
}

// group 实例的后台任务:关闭后不再接受新任务,close 等全部退出。
type group struct {
	ctx    context.Context
	cancel context.CancelFunc

	mu     sync.Mutex
	closed bool
	wg     sync.WaitGroup
}

func newGroup(parent context.Context) *group {
	ctx, cancel := context.WithCancel(parent)
	return &group{ctx: ctx, cancel: cancel}
}

// spawn 在新 goroutine 里运行 fn;已关闭时不运行并返回 false。
func (g *group) spawn(fn func()) bool {
	if !g.enter() {
		return false
	}
	go func() {
		defer g.leave()
		fn()
	}()
	return true
}

// enter 登记一个在调用方 goroutine 里运行的任务(实时流的推送);已关闭时返回 false。
func (g *group) enter() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.closed {
		return false
	}
	g.wg.Add(1)
	return true
}

func (g *group) leave() { g.wg.Done() }

// close 取消全部任务并等它们退出;ctx 先到期时返回 timeout。
func (g *group) close(ctx context.Context) error {
	g.mu.Lock()
	g.closed = true
	g.mu.Unlock()
	g.cancel()
	done := make(chan struct{})
	go func() {
		g.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return model.NewError(model.CodeTimeout, "等待实时态后台任务退出超时")
	}
}
