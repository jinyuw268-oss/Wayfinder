// probe_queue:所有经统一入口的测速共用一份并发额度与最小起测间隔(每个内核实例一份),分三档优先级分配空名额,
// 后台档不占满、始终给前两档留名额;同一「节点 + 地址 + 可接受状态码」的在测 / 排队请求合并等同一结果,高优先级加入时
// 给还没起测的提档;排队不计入探测超时(超时从拿到名额起算);测速跑在内核实例的上下文上,发起方放弃等待也照常测完记结果。
//
// 结果按「节点 + 地址 + 可接受状态码」分键记录,urltest 组按自己的条件读取来选路(不同条件互不影响)。
// 正被某个 urltest 组以同一条件选中的节点测失败时先保留上一次的成功记录、延迟复查;复查通过记新结果,仍失败才删记录并让
// 相关组重选;没被使用的失败即删。新旧按整毫秒比较。协调器本身不依赖出站(inUse / reselect 由接线注入),便于测试。

package urltest

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sagernet/sing-box/adapter"
	N "github.com/sagernet/sing/common/network"
)

// 默认额度:同时最多 4 个、相邻两次起测至少隔 250ms、复查延迟 10s。
const (
	wayfinderDefaultLimit        = 4
	wayfinderDefaultMinInterval  = 250 * time.Millisecond
	wayfinderDefaultRecheckDelay = 10 * time.Second
)

// ProbePriority 测速优先级;值越大越优先。
type ProbePriority int

const (
	ProbeBackground ProbePriority = iota
	ProbeInteractive
	ProbeCritical
)

// ParseProbePriority 换算优先级写法;空或无法识别时回落到 fallback。
func ParseProbePriority(text string, fallback ProbePriority) ProbePriority {
	switch text {
	case "critical":
		return ProbeCritical
	case "interactive":
		return ProbeInteractive
	case "background":
		return ProbeBackground
	default:
		return fallback
	}
}

// probeKey 测速记录与合并的键:节点标签 + 测速地址 + 可接受状态码的规范化写法。
type probeKey struct {
	tag    string
	link   string
	status string
}

func newProbeKey(tag, link string, expected StatusSet) probeKey {
	return probeKey{tag: tag, link: link, status: expected.String()}
}

// ProbeResult 一次测速的结果。Err 非空表示失败;Status 在收到 HTTP 应答时有值;TimedOut 表示测速在超时内没完成。
type ProbeResult struct {
	Delay    uint16
	Status   int
	Err      error
	TimedOut bool
	// ProductCaptureNonce comes only from the Dial closure that really ran.
	// An existing queued or running call retains the original caller's nonce.
	ProductCaptureNonce string
}

// ProbeTarget 一次测速的对象。Dial 在拿到名额后被调用,传入的 ctx 带有从这一刻起算的 Timeout。
type ProbeTarget struct {
	Tag      string
	Link     string
	Expected StatusSet
	Timeout  time.Duration
	Dial     func(ctx context.Context) ProbeResult
}

type probeCall struct {
	key      probeKey
	target   ProbeTarget
	priority ProbePriority
	recheck  bool
	started  bool
	done     chan struct{}
	result   ProbeResult
}

type probeRecord struct {
	delay uint16
	at    time.Time
}

// QueueLevelStatus 一档的在测与排队数。
type QueueLevelStatus struct {
	Running int `json:"running"`
	Queued  int `json:"queued"`
}

// QueueStatus 测速排队状态(GET /wayfinder/probes 的应答)。
type QueueStatus struct {
	Limit       int              `json:"limit"`
	Running     int              `json:"running"`
	Queued      int              `json:"queued"`
	Critical    QueueLevelStatus `json:"critical"`
	Interactive QueueLevelStatus `json:"interactive"`
	Background  QueueLevelStatus `json:"background"`
}

// ProbeQueue 测速协调器。
type ProbeQueue struct {
	instanceCtx  context.Context
	history      *HistoryStorage
	limit        int
	minInterval  time.Duration
	recheckDelay time.Duration
	now          func() time.Time
	after        func(d time.Duration, f func())
	inUse        func(tag, link string, expected StatusSet) bool
	reselect     func(tag string)

	access        sync.Mutex
	queue         []*probeCall
	calls         map[probeKey]*probeCall
	running       [3]int
	lastStart     time.Time
	intervalArmed bool
	records       map[probeKey]probeRecord
	failing       map[probeKey]int64 // 失败时刻(整毫秒),等待复查
}

// ProbeQueueOption 调整协调器(主要供测试注入额度、时钟与回调)。
type ProbeQueueOption func(*ProbeQueue)

func WithProbeLimit(limit int) ProbeQueueOption {
	return func(q *ProbeQueue) {
		if limit > 0 {
			q.limit = limit
		}
	}
}

func WithProbeMinInterval(d time.Duration) ProbeQueueOption {
	return func(q *ProbeQueue) { q.minInterval = d }
}

func WithProbeRecheckDelay(d time.Duration) ProbeQueueOption {
	return func(q *ProbeQueue) { q.recheckDelay = d }
}

func WithProbeClock(now func() time.Time, after func(time.Duration, func())) ProbeQueueOption {
	return func(q *ProbeQueue) {
		if now != nil {
			q.now = now
		}
		if after != nil {
			q.after = after
		}
	}
}

// WithProbeInUse 判断某节点此刻是否正被某个 urltest 组以给定条件选中。
func WithProbeInUse(inUse func(tag, link string, expected StatusSet) bool) ProbeQueueOption {
	return func(q *ProbeQueue) { q.inUse = inUse }
}

// WithProbeReselect 复查仍失败、记录已删除后,让用到该节点的组重新选路。
func WithProbeReselect(reselect func(tag string)) ProbeQueueOption {
	return func(q *ProbeQueue) { q.reselect = reselect }
}

// NewProbeQueue 建一个测速协调器。instanceCtx 是内核实例的生存期上下文:测速在它上面跑,与发起请求的取消无关。
func NewProbeQueue(instanceCtx context.Context, history *HistoryStorage, options ...ProbeQueueOption) *ProbeQueue {
	if instanceCtx == nil {
		instanceCtx = context.Background()
	}
	q := &ProbeQueue{
		instanceCtx:  instanceCtx,
		history:      history,
		limit:        wayfinderDefaultLimit,
		minInterval:  wayfinderDefaultMinInterval,
		recheckDelay: wayfinderDefaultRecheckDelay,
		now:          time.Now,
		after:        func(d time.Duration, f func()) { time.AfterFunc(d, f) },
		calls:        make(map[probeKey]*probeCall),
		records:      make(map[probeKey]probeRecord),
		failing:      make(map[probeKey]int64),
	}
	for _, option := range options {
		option(q)
	}
	return q
}

// Limit 并发额度,组测速按它决定固定的工作协程数。
func (q *ProbeQueue) Limit() int {
	return q.limit
}

// Submit 发起(或合并进)一次测速并等结果。ctx 只管本次等待:ctx 结束时立即返回 ctx 的错误,测速照常测完并记录。
func (q *ProbeQueue) Submit(ctx context.Context, priority ProbePriority, target ProbeTarget) ProbeResult {
	return q.submit(ctx, priority, target, false)
}

func (q *ProbeQueue) submit(ctx context.Context, priority ProbePriority, target ProbeTarget, recheck bool) ProbeResult {
	call := q.enqueue(priority, target, recheck)
	select {
	case <-call.done:
		return call.result
	case <-ctx.Done():
		return ProbeResult{Err: ctx.Err(), TimedOut: true}
	}
}

func (q *ProbeQueue) enqueue(priority ProbePriority, target ProbeTarget, recheck bool) *probeCall {
	key := newProbeKey(target.Tag, target.Link, target.Expected)
	q.access.Lock()
	defer q.access.Unlock()
	if existing, merged := q.calls[key]; merged {
		if recheck {
			existing.recheck = true
		}
		if !existing.started && priority > existing.priority {
			existing.priority = priority
			q.admitLocked()
		}
		return existing
	}
	call := &probeCall{key: key, target: target, priority: priority, recheck: recheck, done: make(chan struct{})}
	q.calls[key] = call
	q.queue = append(q.queue, call)
	q.admitLocked()
	return call
}

func (q *ProbeQueue) runningLocked() int {
	return q.running[ProbeBackground] + q.running[ProbeInteractive] + q.running[ProbeCritical]
}

// nextLocked 选下一个起测的调用:优先级高的先,同档先到先测;后台档在测数达到 limit-1 时不再起测。
func (q *ProbeQueue) nextLocked() int {
	best := -1
	for index, call := range q.queue {
		if call.priority == ProbeBackground && q.running[ProbeBackground] >= q.limit-1 {
			continue
		}
		if best == -1 || call.priority > q.queue[best].priority {
			best = index
		}
	}
	return best
}

// admitLocked 在额度与最小间隔允许时起测排队中的调用;间隔未到时登记一次到点再试。
func (q *ProbeQueue) admitLocked() {
	for q.runningLocked() < q.limit {
		index := q.nextLocked()
		if index < 0 {
			return
		}
		if !q.lastStart.IsZero() {
			if wait := q.minInterval - q.now().Sub(q.lastStart); wait > 0 {
				if !q.intervalArmed {
					q.intervalArmed = true
					q.after(wait, func() {
						q.access.Lock()
						q.intervalArmed = false
						q.admitLocked()
						q.access.Unlock()
					})
				}
				return
			}
		}
		call := q.queue[index]
		q.queue = append(q.queue[:index], q.queue[index+1:]...)
		call.started = true
		q.running[call.priority]++
		q.lastStart = q.now()
		go q.run(call)
	}
}

func (q *ProbeQueue) run(call *probeCall) {
	ctx, cancel := q.instanceCtx, context.CancelFunc(func() {})
	if call.target.Timeout > 0 {
		ctx, cancel = context.WithTimeout(q.instanceCtx, call.target.Timeout)
	}
	result := call.target.Dial(ctx)
	if result.Err != nil && ctx.Err() != nil {
		result.TimedOut = true
	}
	cancel()
	at := q.now()

	// inUse 会读出站管理器,不能在持有本协调器的锁时调用。
	q.access.Lock()
	recheck := call.recheck
	q.access.Unlock()
	inUse := false
	if result.Err != nil && !recheck && q.inUse != nil {
		inUse = q.inUse(call.key.tag, call.target.Link, call.target.Expected)
	}

	q.access.Lock()
	call.result = result
	reselect := q.settleLocked(call, at, inUse)
	delete(q.calls, call.key)
	q.running[call.priority]--
	close(call.done)
	q.admitLocked()
	q.access.Unlock()

	if reselect && q.reselect != nil {
		q.reselect(call.key.tag)
	}
}

// settleLocked 按结果更新分键记录、展示用的延迟历史与复查;返回是否要让相关组重选。
func (q *ProbeQueue) settleLocked(call *probeCall, at time.Time, inUse bool) bool {
	key := call.key
	if call.result.Err == nil {
		q.records[key] = probeRecord{delay: call.result.Delay, at: at}
		delete(q.failing, key)
		q.history.StoreURLTestHistory(key.tag, &adapter.URLTestHistory{Time: at, Delay: call.result.Delay})
		return false
	}
	if call.recheck {
		delete(q.records, key)
		delete(q.failing, key)
		q.history.DeleteURLTestHistory(key.tag)
		return true
	}
	if inUse {
		// 先保留上一次的成功记录,复查之后再定。已在等复查时不重新计时。
		if _, pending := q.failing[key]; !pending {
			q.failing[key] = at.UnixMilli()
			target := call.target
			q.after(q.recheckDelay, func() { q.recheck(key, target) })
		}
		return false
	}
	delete(q.records, key)
	delete(q.failing, key)
	q.history.DeleteURLTestHistory(key.tag)
	return false
}

func (q *ProbeQueue) recheck(key probeKey, target ProbeTarget) {
	if q.instanceCtx.Err() != nil {
		return
	}
	q.access.Lock()
	failedAt, pending := q.failing[key]
	if !pending {
		q.access.Unlock()
		return
	}
	if record, found := q.records[key]; found && record.at.UnixMilli() > failedAt {
		delete(q.failing, key)
		q.access.Unlock()
		return
	}
	q.access.Unlock()
	q.submit(q.instanceCtx, ProbeCritical, target, true)
}

// Delay 某节点在给定条件下当前有效的延迟记录(成功的测速结果;正被使用的节点失败后在复查前仍保留)。
func (q *ProbeQueue) Delay(tag, link string, expected StatusSet) (uint16, bool) {
	q.access.Lock()
	defer q.access.Unlock()
	record, found := q.records[newProbeKey(tag, link, expected)]
	return record.delay, found
}

// Lookup 取给定条件下比 sinceMillis(毫秒时间戳)新的成功结果,供测速接口的 since 参数:有就直接用,不重复测。
func (q *ProbeQueue) Lookup(tag, link string, expected StatusSet, sinceMillis int64) (ProbeResult, bool) {
	q.access.Lock()
	defer q.access.Unlock()
	record, found := q.records[newProbeKey(tag, link, expected)]
	if !found || record.at.UnixMilli() <= sinceMillis {
		return ProbeResult{}, false
	}
	return ProbeResult{Delay: record.delay}, true
}

// Forget 丢掉某个标签在各条件下的记录、待复查标记与延迟历史(出站被替换、删除或拨号失败时调用)。
// 不要在持有出站管理器锁时调用。
func (q *ProbeQueue) Forget(tag string) {
	q.access.Lock()
	for key := range q.records {
		if key.tag == tag {
			delete(q.records, key)
		}
	}
	for key := range q.failing {
		if key.tag == tag {
			delete(q.failing, key)
		}
	}
	q.access.Unlock()
	q.history.DeleteURLTestHistory(tag)
}

// Status 当前排队状态。
func (q *ProbeQueue) Status() QueueStatus {
	q.access.Lock()
	defer q.access.Unlock()
	var queued [3]int
	for _, call := range q.queue {
		queued[call.priority]++
	}
	return QueueStatus{
		Limit:       q.limit,
		Running:     q.runningLocked(),
		Queued:      len(q.queue),
		Critical:    QueueLevelStatus{Running: q.running[ProbeCritical], Queued: queued[ProbeCritical]},
		Interactive: QueueLevelStatus{Running: q.running[ProbeInteractive], Queued: queued[ProbeInteractive]},
		Background:  QueueLevelStatus{Running: q.running[ProbeBackground], Queued: queued[ProbeBackground]},
	}
}

// Fresh 给定条件下的记录是否在 within 之内测过(周期检查据此跳过刚测过的节点)。
func (q *ProbeQueue) Fresh(tag, link string, expected StatusSet, within time.Duration) bool {
	q.access.Lock()
	defer q.access.Unlock()
	record, found := q.records[newProbeKey(tag, link, expected)]
	return found && q.now().Sub(record.at) < within
}

// ProbeOutbound 在给定条件下测一次出站:URL 测速(URLTestStatus)后按可接受状态码判定。
func ProbeOutbound(ctx context.Context, detour N.Dialer, link string, expected StatusSet) ProbeResult {
	delay, status, err := URLTestStatus(ctx, link, detour)
	if err == nil {
		err = wayfinderJudgeStatus(expected, status)
	}
	if err != nil {
		return ProbeResult{Status: status, Err: err}
	}
	return ProbeResult{Delay: delay, Status: status}
}

// RoundGate 让一组的「一轮测速」被多个调用方共享:没有进行中的轮次时起一轮,轮次中进来的调用等它测完、拿同一份结果,
// 不另起一轮(组正在测时外部请求不会拿到空结果);后来者优先级更高时把这一轮之后提交的成员提档。
// 轮次在独立的协程里跑完,调用方只用自己的 ctx 等待。
type RoundGate struct {
	access  sync.Mutex
	current *roundState
}

type roundState struct {
	done     chan struct{}
	result   map[string]uint16
	priority atomic.Int32
}

// Run 起一轮(started=true)或加入进行中的一轮(started=false),等它结束并返回结果;ctx 结束时提前返回 ctx 的错误,
// 轮次本身照常跑完。run 每次提交成员前调用 level() 取这一轮当前的优先级。
func (g *RoundGate) Run(ctx context.Context, priority ProbePriority, run func(level func() ProbePriority) map[string]uint16) (map[string]uint16, bool, error) {
	g.access.Lock()
	state, started := g.current, false
	if state == nil {
		state, started = &roundState{done: make(chan struct{})}, true
		state.priority.Store(int32(priority))
		g.current = state
		go func() {
			result := run(func() ProbePriority { return ProbePriority(state.priority.Load()) })
			g.access.Lock()
			state.result = result
			g.current = nil
			g.access.Unlock()
			close(state.done)
		}()
	} else {
		for {
			current := state.priority.Load()
			if int32(priority) <= current || state.priority.CompareAndSwap(current, int32(priority)) {
				break
			}
		}
	}
	g.access.Unlock()
	select {
	case <-state.done:
		return state.result, started, nil
	case <-ctx.Done():
		return nil, started, ctx.Err()
	}
}
