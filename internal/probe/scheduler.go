package probe

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"sync"
	"time"

	"wayfinder/internal/apiregistry"
	"wayfinder/internal/model"
	"wayfinder/internal/ports"
	"wayfinder/internal/settings"
)

const (
	// callMargin 内核调用的截止时间在测速超时之外再留的余量,卡住的调用到点即放开名额。
	callMargin = 2 * time.Second
	// retryInterval 设置读不到时,后台循环隔这么久再试。
	retryInterval = time.Minute
)

var errStopped = model.NewError(model.CodeUnavailable, "测速调度已停止")

// tier 优先级档位,数值小的先取名额。
type tier int

const (
	tierCritical tier = iota
	tierInteractive
	tierBackground
	tierCount
)

func tierOf(p model.ProbePriority) (tier, bool) {
	switch p {
	case model.ProbeCritical:
		return tierCritical, true
	case model.ProbeInteractive:
		return tierInteractive, true
	case model.ProbeBackground:
		return tierBackground, true
	}
	return 0, false
}

// priority 档位对应的优先级写法,随每次测速请求带给内核(ports.DelayParams.Priority)。
func (t tier) priority() model.ProbePriority {
	switch t {
	case tierCritical:
		return model.ProbeCritical
	case tierInteractive:
		return model.ProbeInteractive
	}
	return model.ProbeBackground
}

// jobKind 工作项种类。
type jobKind int

const (
	kindNode  jobKind = iota // Clash.NodeDelay:测一个内核标签
	kindGroup                // Clash.GroupDelay:让内核测一个组的全部成员并重新择优
	// kindCheck Clash.NodeDelay:网络检测的一项(经某个出口测某个地址),不记该标签的结论、不触发复查,
	// 也不让 Latest 把该标签报成测速中。
	kindCheck
)

// jobKey 去重键:同一键在排队或在测时不再新建。
type jobKey struct {
	kind jobKind
	tag  string
	params
}

type jobState int

const (
	jobQueued jobState = iota
	jobRunning
	jobDone
)

// job 一个工作项。除 done 外的字段都由 scheduler.mu 保护;done 关闭后 probe / err 只读。
type job struct {
	key    jobKey
	accept statusSet
	// tier 排队所在档位;开始测之后不再变,结束时据此归还名额。
	tier    tier
	state   jobState
	waiters int
	batches []*batch
	// recheck 为 true 时,得出 failed / unexpected 后看是否要复查(故障转移与复查自己发起的测速不再触发)。
	recheck bool
	// kernelTimed 为 true 时本面板不给这次调用设截止时间,由内核客户端的请求时限把关
	// (组测速遇到有测速队列的内核,见 kernelQueue);开始测时定下。
	kernelTimed bool
	done        chan struct{}
	probe       model.NodeProbe
	err         error
}

func (j *job) dropBatch(b *batch) bool {
	i := slices.Index(j.batches, b)
	if i < 0 {
		return false
	}
	j.batches = slices.Delete(j.batches, i, i+1)
	return true
}

// batch 一次受理(Submit 或一轮后台测速)涉及的工作项;全部结束后发 EventProbeDone。
type batch struct {
	tags []string
	// ids 标签 → 对象 id;换算不到的标签不在里面。
	ids       map[string]string
	jobs      []*job
	pending   int
	concluded map[string]bool
	finished  bool
}

// settle 记下一个工作项的结束;返回批次是否因此全部结束。
func (b *batch) settle(tag string, concluded bool) bool {
	if concluded {
		b.concluded[tag] = true
	}
	b.pending--
	return b.checkFinished()
}

func (b *batch) checkFinished() bool {
	if b.pending > 0 || b.finished {
		return false
	}
	b.finished = true
	return true
}

// started 本次受理涉及的对象 id(按受理顺序,去重);批次建好后 tags / ids 不再变。
func (b *batch) started() []string {
	return b.idsWhere(func(string) bool { return true })
}

// concludedIDs 得出结论的对象 id;只在批次结束后调用。
func (b *batch) concludedIDs() []string {
	return b.idsWhere(func(tag string) bool { return b.concluded[tag] })
}

func (b *batch) idsWhere(keep func(tag string) bool) []string {
	out := make([]string, 0, len(b.tags))
	for _, tag := range b.tags {
		if id, ok := b.ids[tag]; ok && keep(tag) && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}

// quota 名额上限:total 为全部,nonCritical 为 interactive 与 background 合计,background 为 background 自己。
type quota struct{ total, nonCritical, background int }

// quotaOf 由设置得出名额上限。设置合法时(两档保留名额之和 ≤ 并发 − 1)就是设定值;
// 存下的值不合法时收紧保留名额,保证每档至少有 1 个名额。目标内核有自己的测速队列时,总数不超过内核的 limit,
// 后台档不超过 limit − 1(见 kernelQueue)。
func quotaOf(p settings.Probe, kq kernelQueue) quota {
	total := max(p.Concurrency, 1)
	if kq.present && kq.limit > 0 {
		total = min(total, kq.limit)
	}
	rc := min(max(p.ReservedCritical, 0), total-1)
	ri := min(max(p.ReservedInteractive, 0), total-1-rc)
	q := quota{total: total, nonCritical: total - rc, background: total - rc - ri}
	if kq.present && kq.limit > 1 {
		q.background = min(q.background, kq.limit-1)
	}
	return q
}

// scheduler 测速调度器,实现 ports.Prober。
type scheduler struct {
	hub *ports.Hub
	clk clock

	base   context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	bgKick chan struct{}
	foKick chan struct{}

	mu          sync.Mutex
	stopped     bool
	cfg         settings.Probe
	cfgRev      int64
	haveCfg     bool
	subscribed  bool
	unsub       func()
	reloading   bool
	reloadAgain bool
	storeDown   bool

	queue                      [tierCount][]*job
	running                    [tierCount]int
	jobs                       map[jobKey]*job
	testing                    map[string]int
	latest                     map[string]model.NodeProbe
	productRouteTags           map[string]struct{}
	productRouteGenerationSeen *ports.ProductRouteGeneration
	// kq 目标内核的测速队列信息(noteKernelQueue 更新);groupsRunning 在测的组测速个数。
	kq            kernelQueue
	groupsRunning int

	lastLaunch  time.Time
	launched    bool
	launchTimer stopper
	launchGen   int

	rechecks map[string]bool
	bgBatch  *batch
	fo       map[string]*foState
	// foInvalid 测速参数不合法、没法判定的故障转移组:组名 → 给 Latest 的状态(failed 与原因);
	// 由 failoverRound 每轮按设置整张重建,在那之前为 nil。
	foInvalid map[string]model.NodeProbe
}

var _ ports.Prober = (*scheduler)(nil)

func newScheduler(hub *ports.Hub, clk clock) *scheduler {
	return &scheduler{
		hub:      hub,
		clk:      clk,
		base:     context.Background(),
		bgKick:   make(chan struct{}, 1),
		foKick:   make(chan struct{}, 1),
		jobs:     map[jobKey]*job{},
		testing:  map[string]int{},
		latest:   map[string]model.NodeProbe{},
		rechecks: map[string]bool{},
		fo:       map[string]*foState{},
	}
}

// start 读一次设置并登记变更通知(读不到时由后台循环稍后再试),启动后台测速与故障转移循环。
func (s *scheduler) start(ctx context.Context) {
	s.base, s.cancel = context.WithCancel(ports.WithHub(ctx, s.hub))
	if _, err := s.loadDoc(s.base); err != nil {
		s.noteStoreDown(err)
	}
	cfg, _ := s.config()
	s.wg.Add(2)
	go s.backgroundLoop(s.clk.Now(), cfg.BackgroundIntervalSec)
	go s.failoverLoop()
}

// stop 停止调度:撤掉排队项(同步等待者收到 unavailable)、停后台循环,等全部工作 goroutine 退出。
func (s *scheduler) stop(ctx context.Context) error {
	s.mu.Lock()
	if s.stopped {
		s.mu.Unlock()
		return nil
	}
	s.stopped = true
	s.resetLaunchTimerLocked()
	for t := range s.queue {
		for _, j := range s.queue[t] {
			s.closeJobLocked(j, errStopped)
		}
		s.queue[t] = nil
	}
	unsub := s.unsub
	s.unsub = nil
	s.mu.Unlock()
	if unsub != nil {
		unsub()
	}
	if s.cancel != nil {
		s.cancel()
	}
	done := make(chan struct{})
	go func() {
		s.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return model.NewError(model.CodeTimeout, "等待测速任务退出超时")
	}
}

// ---- 设置 -------------------------------------------------------------------

// loadDoc 经 Hub 取设置存储并读取当前文档,顺带更新调度用的测速设置、登记变更通知。
func (s *scheduler) loadDoc(ctx context.Context) (*settings.Document, error) {
	store, err := ports.Lookup[settings.Store](s.hub)
	if err != nil {
		return nil, err
	}
	s.subscribe(store)
	doc, err := store.Load(ctx)
	if err != nil {
		return nil, err
	}
	s.observe(doc)
	return doc, nil
}

func (s *scheduler) subscribe(store settings.Store) {
	s.mu.Lock()
	if s.subscribed || s.stopped {
		s.mu.Unlock()
		return
	}
	s.subscribed = true
	s.mu.Unlock()
	cancel := store.Subscribe(func(c settings.Change) { s.onChange(store, c) })
	s.mu.Lock()
	if s.stopped {
		s.mu.Unlock()
		cancel()
		return
	}
	s.unsub = cancel
	s.mu.Unlock()
}

// onChange 设置变更回调(不阻塞):测速设置变了就在 goroutine 里重读;节点组或测速设置变了提醒故障转移循环
// (重排检查时间,并重算哪些组的测速参数不合法)。
func (s *scheduler) onChange(store settings.Store, c settings.Change) {
	if c.Has(settings.SectionProbe) {
		s.reload(store)
	}
	if c.Has(settings.SectionGroups) || c.Has(settings.SectionProbe) {
		kick(s.foKick)
	}
}

// reload 重读测速设置;重读期间又有变更时读完再读一次,保证最后用上的是最新的。
func (s *scheduler) reload(store settings.Store) {
	s.mu.Lock()
	if s.stopped {
		s.mu.Unlock()
		return
	}
	if s.reloading {
		s.reloadAgain = true
		s.mu.Unlock()
		return
	}
	s.reloading = true
	s.wg.Add(1)
	s.mu.Unlock()
	go func() {
		defer s.wg.Done()
		for {
			doc, err := store.Load(s.base)
			if err == nil {
				s.observe(doc)
			} else if s.base.Err() == nil {
				slog.Default().Warn("probe settings reload failed", "code", codeOf(err))
			}
			s.mu.Lock()
			if !s.reloadAgain || s.stopped {
				s.reloading = false
				s.mu.Unlock()
				return
			}
			s.reloadAgain = false
			s.mu.Unlock()
		}
	}()
}

// observe 采用文档里的测速设置(不比已采用的旧);变了就按新的额度与间隔重新派发,并叫醒后台循环重新计时。
func (s *scheduler) observe(doc *settings.Document) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped || (s.haveCfg && doc.Revision < s.cfgRev) {
		return
	}
	changed := !s.haveCfg || s.cfg != doc.Probe
	s.cfg, s.cfgRev, s.haveCfg = doc.Probe, doc.Revision, true
	if changed {
		s.resetLaunchTimerLocked()
		s.dispatchLocked()
		kick(s.bgKick)
	}
}

func (s *scheduler) config() (settings.Probe, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg, s.haveCfg
}

// noteStoreDown 设置读不到时只记一次日志,恢复后再出问题会再记。
func (s *scheduler) noteStoreDown(err error) {
	s.mu.Lock()
	first := !s.storeDown
	s.storeDown = true
	s.mu.Unlock()
	if first {
		slog.Default().Warn("probe settings unavailable; background probing waits until they can be read", "code", codeOf(err))
	}
}

func (s *scheduler) noteStoreUp() {
	s.mu.Lock()
	s.storeDown = false
	s.mu.Unlock()
}

// ---- 排队与派发 -------------------------------------------------------------

// enqueueLocked 同键的项已在排队或在测时并入它(排队中的低档项提到更高档);否则新建排队项。
// 调用方挂上等待者或批次后须调 dispatchLocked。
func (s *scheduler) enqueueLocked(key jobKey, accept statusSet, t tier, recheck bool) *job {
	if j, ok := s.jobs[key]; ok {
		j.recheck = j.recheck || recheck
		if j.state == jobQueued && t < j.tier {
			s.unqueueLocked(j)
			j.tier = t
			s.queue[t] = append(s.queue[t], j)
		}
		return j
	}
	j := &job{key: key, accept: accept, tier: t, recheck: recheck, done: make(chan struct{})}
	s.jobs[key] = j
	s.queue[t] = append(s.queue[t], j)
	return j
}

func (s *scheduler) unqueueLocked(j *job) {
	q := s.queue[j.tier]
	if i := slices.Index(q, j); i >= 0 {
		s.queue[j.tier] = slices.Delete(q, i, i+1)
	}
}

// closeJobLocked 结束一个还没开始测的项(不改任何结论)。
func (s *scheduler) closeJobLocked(j *job, err error) {
	delete(s.jobs, j.key)
	j.state = jobDone
	j.err = err
	close(j.done)
}

// admitLocked 报告某档现在能否再发起一项:总数不超并发额度,interactive 与 background 合计
// 不占 critical 的保留名额,background 再不占 interactive 的保留名额。
// 目标内核有测速队列时,组测速在测期间一项也不发起:内核正用满额度测这个组的成员(见 kernelQueue)。
func (s *scheduler) admitLocked(t tier) bool {
	if s.kq.present && s.groupsRunning > 0 {
		return false
	}
	q := quotaOf(s.cfg, s.kq)
	c, i, b := s.running[tierCritical], s.running[tierInteractive], s.running[tierBackground]
	if c+i+b >= q.total {
		return false
	}
	switch t {
	case tierInteractive:
		return i+b < q.nonCritical
	case tierBackground:
		return i+b < q.nonCritical && b < q.background
	}
	return true
}

// dispatchLocked 按 critical > interactive > background、同档先来先测发起排队项,
// 相邻两次发起至少相隔 MinIntervalMs(没到点就定时再派发)。
func (s *scheduler) dispatchLocked() {
	if s.stopped || !s.haveCfg || s.launchTimer != nil {
		return
	}
	for {
		j := s.nextLocked()
		if j == nil {
			return
		}
		now := s.clk.Now()
		if gap := time.Duration(s.cfg.MinIntervalMs) * time.Millisecond; gap > 0 && s.launched {
			if wait := s.lastLaunch.Add(gap).Sub(now); wait > 0 {
				s.armLaunchLocked(wait)
				return
			}
		}
		s.launchLocked(j, now)
	}
}

func (s *scheduler) nextLocked() *job {
	for t := tierCritical; t < tierCount; t++ {
		if len(s.queue[t]) > 0 && s.admitLocked(t) {
			return s.queue[t][0]
		}
	}
	return nil
}

func (s *scheduler) armLaunchLocked(d time.Duration) {
	gen := s.launchGen
	s.wg.Add(1)
	s.launchTimer = s.clk.AfterFunc(d, func() {
		defer s.wg.Done()
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.launchGen != gen {
			return
		}
		s.launchTimer = nil
		s.launchGen++
		s.dispatchLocked()
	})
}

// resetLaunchTimerLocked 撤掉等待中的派发定时(设置变了或要停止时)。
func (s *scheduler) resetLaunchTimerLocked() {
	if s.launchTimer == nil {
		return
	}
	if s.launchTimer.Stop() {
		s.wg.Done()
	}
	s.launchTimer = nil
	s.launchGen++
}

func (s *scheduler) launchLocked(j *job, now time.Time) {
	s.unqueueLocked(j)
	j.state = jobRunning
	s.running[j.tier]++
	if j.key.kind == kindGroup {
		s.groupsRunning++
		j.kernelTimed = s.kq.present
	}
	if j.key.kind != kindCheck {
		s.testing[j.key.tag]++
	}
	s.lastLaunch, s.launched = now, true
	s.wg.Add(1)
	go s.run(j)
}

// run 调内核测速。ctx 取自模块 ctx 并带截止时间(测速超时加 callMargin),卡住的调用到点即返回、放开名额;
// 组测速遇到有测速队列的内核时不另设截止时间,由内核客户端按队列估算的请求时限把关(见 kernelQueue)。
func (s *scheduler) run(j *job) {
	defer s.wg.Done()
	var (
		res   ports.DelayResult
		group map[string]ports.DelayResult
		route *ports.ProductRouteGeneration
	)
	clash, err := ports.Lookup[ports.Clash](s.hub)
	if err == nil {
		ctx, cancel := s.base, context.CancelFunc(func() {})
		if !j.kernelTimed {
			ctx, cancel = s.clk.WithTimeout(s.base, time.Duration(j.key.TimeoutMs)*time.Millisecond+callMargin)
		}
		p := ports.DelayParams{URL: j.key.URL, TimeoutMs: j.key.TimeoutMs, AcceptStatus: j.key.AcceptStatus, Priority: j.tier.priority()}
		if j.key.kind == kindGroup {
			group, err = clash.GroupDelay(ctx, j.key.tag, p)
		} else {
			if j.key.kind == kindNode {
				route = s.productRouteGeneration(ctx)
				p.ProveFreshProductRoute = route != nil
			}
			res, err = clash.NodeDelay(ctx, j.key.tag, p)
			if route != nil && (!res.ProductRouteFresh || s.productRouteGeneration(ctx) != route) {
				route = nil
			}
		}
		cancel()
	}
	s.finish(j, res, group, route, err)
}

// finish 记下结果并归还名额。出错时不记结论(保留该标签上一次的结论);错误是内核不可达或依赖未就绪时,
// 把这一项所属批次里还在排队的项撤下。网络检测的项只把判定交给等待者。
func (s *scheduler) finish(j *job, res ports.DelayResult, group map[string]ports.DelayResult, route *ports.ProductRouteGeneration, err error) {
	now := s.clk.Now()
	tag := j.key.tag
	var done []*batch
	startRecheck := false

	s.mu.Lock()
	delete(s.jobs, j.key)
	j.state = jobDone
	s.running[j.tier]--
	if j.key.kind == kindGroup {
		s.groupsRunning--
	}
	if j.key.kind != kindCheck {
		if s.testing[tag]--; s.testing[tag] <= 0 {
			delete(s.testing, tag)
		}
	}
	concluded := false
	if err != nil && j.key.kind == kindNode {
		s.markProductRouteLocked(tag, nil)
	}
	if err == nil {
		switch j.key.kind {
		case kindNode:
			j.probe = judge(res, j.accept, s.cfg.SlowThresholdMs, now)
			s.latest[tag] = j.probe
			s.markProductRouteLocked(tag, route)
			concluded = true
			startRecheck = j.recheck && !passed(j.probe) && s.claimRecheckLocked(tag)
		case kindGroup:
			for member, r := range group {
				s.latest[member] = judge(r, j.accept, s.cfg.SlowThresholdMs, now)
				s.markProductRouteLocked(member, nil)
			}
		case kindCheck:
			j.probe = judge(res, j.accept, s.cfg.SlowThresholdMs, now)
		}
	}
	j.err = err
	batches := j.batches
	j.batches = nil
	for _, b := range batches {
		if b.settle(tag, concluded) {
			done = append(done, b)
		}
	}
	if code := codeOf(err); code == model.CodeKernelUnreachable || code == model.CodeUnavailable {
		for _, b := range batches {
			if s.cancelBatchLocked(b) {
				done = append(done, b)
			}
		}
	}
	close(j.done)
	for _, b := range done {
		s.batchDoneLocked(b)
	}
	stopping := s.stopped
	s.dispatchLocked()
	s.mu.Unlock()

	if startRecheck {
		go s.runRecheck(tag, j.key.params, j.accept)
	}
	if stopping || s.base.Err() != nil {
		return
	}
	if err != nil && j.key.kind != kindCheck {
		slog.Default().Warn("probe failed; previous result kept", "tag", tag, "code", codeOf(err))
	}
	for _, b := range done {
		s.publish(model.Event{Type: model.EventProbeDone, Data: model.ProbeAccepted{Started: b.concludedIDs()}})
	}
}

// claimRecheckLocked 为标签登记一个待复查(每个标签同时最多一个);已有待复查或调度已停止时返回 false。
// 登记成功后调用方须启动 runRecheck。
func (s *scheduler) claimRecheckLocked(tag string) bool {
	if s.stopped || s.rechecks[tag] {
		return false
	}
	s.rechecks[tag] = true
	s.wg.Add(1)
	return true
}

// cancelBatchLocked 把批次从它还在排队的项上摘下;没有别的批次与等待者的项撤出队列(保留旧结论)。
// 返回批次是否因此全部结束。
func (s *scheduler) cancelBatchLocked(b *batch) bool {
	for _, j := range b.jobs {
		if j.state != jobQueued || !j.dropBatch(b) {
			continue
		}
		b.pending--
		if len(j.batches) == 0 && j.waiters == 0 {
			s.unqueueLocked(j)
			s.closeJobLocked(j, model.NewError(model.CodeUnavailable, "测速已撤销"))
		}
	}
	return b.checkFinished()
}

func (s *scheduler) batchDoneLocked(b *batch) {
	if s.bgBatch == b {
		s.bgBatch = nil
	}
}

// enqueueBatch 把一批目标排进队列(去重并入已有项),返回批次;空批次立即算结束。
// background 为 true 时是后台定时测速的一轮,结束前下一轮跳过。
func (s *scheduler) enqueueBatch(targets []target, ids map[string]string, t tier, background bool) (*batch, error) {
	b := &batch{ids: ids, concluded: map[string]bool{}}
	for _, tg := range targets {
		b.tags = append(b.tags, tg.tag)
	}
	s.mu.Lock()
	if s.stopped {
		s.mu.Unlock()
		return nil, errStopped
	}
	for _, tg := range targets {
		j := s.enqueueLocked(jobKey{kind: kindNode, tag: tg.tag, params: tg.params}, tg.accept, t, true)
		j.batches = append(j.batches, b)
		b.jobs = append(b.jobs, j)
		b.pending++
	}
	finished := b.checkFinished()
	if background && !finished {
		s.bgBatch = b
	}
	s.dispatchLocked()
	s.mu.Unlock()
	if finished {
		s.publish(model.Event{Type: model.EventProbeDone, Data: model.ProbeAccepted{Started: b.concludedIDs()}})
	}
	return b, nil
}

// await 排进一项并等它结束;ctx 先结束时返回相应的错误。
func (s *scheduler) await(ctx context.Context, key jobKey, accept statusSet, t tier, recheck bool) (model.NodeProbe, error) {
	var (
		probe model.NodeProbe
		perr  error
	)
	if err := s.awaitEach(ctx, []jobKey{key}, accept, t, recheck, func(_ int, p model.NodeProbe, err error) bool {
		probe, perr = p, err
		return true
	}); err != nil {
		return model.NodeProbe{}, err
	}
	return probe, perr
}

// awaitEach 按给定顺序一次排进多项(同档先来先测),再按顺序等各项结束、把结论或错误交给 each;
// each 返回 false 时不再等后面的项。提前停下或 ctx 先结束时撤下自己:没有别的等待者与批次的项若还在排队,
// 就撤出队列(在测的照常测完、记结论)。ctx 先结束时返回相应的错误。
func (s *scheduler) awaitEach(ctx context.Context, keys []jobKey, accept statusSet, t tier, recheck bool,
	each func(i int, p model.NodeProbe, err error) bool) error {
	s.mu.Lock()
	if s.stopped {
		s.mu.Unlock()
		return errStopped
	}
	jobs := make([]*job, len(keys))
	for i, k := range keys {
		jobs[i] = s.enqueueLocked(k, accept, t, recheck)
		jobs[i].waiters++
	}
	s.dispatchLocked()
	s.mu.Unlock()
	for i, j := range jobs {
		select {
		case <-j.done:
		case <-ctx.Done():
			select {
			case <-j.done: // 结果与放弃同时到达时,以结果为准
			default:
				s.abandon(jobs[i:])
				return ctxError(ctx)
			}
		}
		if !each(i, copyProbe(j.probe), j.err) {
			s.abandon(jobs[i+1:])
			return nil
		}
	}
	return nil
}

// abandon 等待者放弃这些项。
func (s *scheduler) abandon(jobs []*job) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, j := range jobs {
		j.waiters--
		if j.state == jobQueued && j.waiters == 0 && len(j.batches) == 0 {
			s.unqueueLocked(j)
			s.closeJobLocked(j, model.NewError(model.CodeUnavailable, "测速已撤销"))
		}
	}
}

// ---- 查询 -------------------------------------------------------------------

// Latest 只读内存:名下有正在测的项(测这个标签,或让内核为这个组重新择优)→ testing;
// 测速参数不合法、没法判定的故障转移组 → failed 与原因(见 failoverRound);否则最近一次结论;从没测过 → untested。
func (s *scheduler) Latest(names []string) map[string]model.NodeProbe {
	out := make(map[string]model.NodeProbe, len(names))
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, n := range names {
		p, ok := s.latest[n]
		bad, invalid := s.foInvalid[n]
		switch {
		case s.testing[n] > 0:
			out[n] = model.NodeProbe{Status: model.NodeTesting}
		case invalid:
			out[n] = copyProbe(bad)
		case ok:
			out[n] = copyProbe(p)
		default:
			out[n] = model.NodeProbe{Status: model.NodeUntested}
		}
	}
	return out
}

// Queue 面板三档的运行 / 排队数;内核有 probe_queue 能力时附上内核排队原文。
func (s *scheduler) Queue(ctx context.Context) (model.ProbeQueueStatus, error) {
	s.mu.Lock()
	counts := func(t tier) model.QueueCounts {
		return model.QueueCounts{Running: s.running[t], Queued: len(s.queue[t])}
	}
	st := model.ProbeQueueStatus{
		Critical:    counts(tierCritical),
		Interactive: counts(tierInteractive),
		Background:  counts(tierBackground),
	}
	s.mu.Unlock()
	for _, c := range []model.QueueCounts{st.Critical, st.Interactive, st.Background} {
		st.Running += c.Running
		st.Queued += c.Queued
	}
	clash, err := ports.Lookup[ports.Clash](s.hub)
	if err != nil {
		return st, nil
	}
	caps, err := clash.Capabilities(ctx)
	if err != nil || !slices.Contains(caps, model.CapProbeQueue) {
		return st, nil
	}
	raw, err := clash.ProbeQueue(ctx)
	if err != nil {
		return model.ProbeQueueStatus{}, err
	}
	st.Kernel = raw
	return st, nil
}

// ---- 杂项 -------------------------------------------------------------------

// publish 经事件总线发事件;总线取不到就跳过。
func (s *scheduler) publish(e model.Event) {
	bus, err := ports.Lookup[ports.Bus](s.hub)
	if err != nil {
		slog.Default().Debug("event bus unavailable; event dropped", "type", e.Type, "code", codeOf(err))
		return
	}
	bus.Publish(e)
}

// wait 按注入的时钟等 d(d < 0 表示不定时)、kick 有信号或 ctx 结束;返回是否到点、ctx 是否仍有效。
func (s *scheduler) wait(ctx context.Context, d time.Duration, kick <-chan struct{}) (fired, alive bool) {
	if d == 0 {
		return true, ctx.Err() == nil
	}
	var fire chan struct{}
	if d > 0 {
		fire = make(chan struct{})
		t := s.clk.AfterFunc(d, func() { close(fire) })
		defer t.Stop()
	}
	select {
	case <-ctx.Done():
		return false, false
	case <-kick:
		return false, true
	case <-fire:
		return true, true
	}
}

// sleep 按注入的时钟等 d;ctx 先结束时返回 false。
func (s *scheduler) sleep(ctx context.Context, d time.Duration) bool {
	fired, alive := s.wait(ctx, max(d, 0), nil)
	return fired && alive
}

func kick(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

func secs(n int) time.Duration { return time.Duration(n) * time.Second }

func codeOf(err error) model.ErrorCode {
	if err == nil {
		return ""
	}
	return apiregistry.AsError(err).Code
}

// ctxError ctx 结束时给等待者的错误:到了截止时间(含以 DeadlineExceeded 为取消原因)算超时,其余算已取消。
func ctxError(ctx context.Context) error {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(context.Cause(ctx), context.DeadlineExceeded) {
		return model.NewError(model.CodeTimeout, "等待测速结果超时")
	}
	return model.NewError(model.CodeUnavailable, "测速等待已取消")
}

func copyProbe(p model.NodeProbe) model.NodeProbe {
	if p.TestedAt != nil {
		at := *p.TestedAt
		p.TestedAt = &at
	}
	return p
}
