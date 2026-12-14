package routing

import (
	"context"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"wayfinder/internal/kconfig"
	"wayfinder/internal/model"
	"wayfinder/internal/ports"
	"wayfinder/internal/settings"
)

// 缺文件的规则集下载失败后的重试间隔:从 retryMin 起每次翻倍,最长 retryMax;设置变化时从头算。
const (
	retryMin = time.Minute
	retryMax = time.Hour
)

// runtimeState 本包运行时状态,模块启动时建立,接口与后台任务共用。
type runtimeState struct {
	paths ports.Paths
	sets  *ruleSetStore
	// kick 设置变化(分流、面板时区)后检查缺失的规则集并重排定时更新;容量 1,多次变化合并成一次。
	kick        chan struct{}
	cancel      context.CancelFunc
	done        chan struct{}
	unsubscribe func()

	// failures 最近一次下载失败的规则集,下载成功即去掉;规则集列表据此标出失败。来源里没有的(absent)后台补下载
	// 不反复重试,定时更新、立即更新与设置变化后照常再试。
	failMu   sync.Mutex
	failures map[string]fetchFailure
}

// fetchFailure 一个规则集最近一次下载失败的结果。
type fetchFailure struct {
	reason string
	at     time.Time
	// absent 来源的每个下载地址都回 404。
	absent bool
}

var state atomic.Pointer[runtimeState]

func newState(paths ports.Paths) *runtimeState {
	return &runtimeState{paths: paths, sets: newRuleSetStore(paths.RuleSetDir), kick: make(chan struct{}, 1), done: make(chan struct{})}
}

// current 返回运行时状态;模块还没启动时报 unavailable。
func current() (*runtimeState, error) {
	s := state.Load()
	if s == nil {
		return nil, model.NewError(model.CodeUnavailable, "分流模块未启动")
	}
	return s, nil
}

func (s *runtimeState) poke() {
	select {
	case s.kick <- struct{}{}:
	default:
	}
}

// startModule 模块启动:登记设置变化回调,启动后台任务(缺文件的规则集下载、定时更新)。
func startModule(ctx context.Context, env *ports.Env) error {
	st, err := ports.Lookup[settings.Store](env.Hub)
	if err != nil {
		return err
	}
	s := newState(env.Paths)
	ctx, s.cancel = context.WithCancel(ports.WithHub(ctx, env.Hub))
	s.unsubscribe = st.Subscribe(func(c settings.Change) {
		if c.Has(settings.SectionRouting) || c.Has(settings.SectionPanel) {
			s.poke()
		}
	})
	state.Store(s)
	s.poke()
	go s.run(ctx)
	return nil
}

func stopModule(ctx context.Context) error {
	s := state.Load()
	if s == nil {
		return nil
	}
	s.unsubscribe()
	s.cancel()
	select {
	case <-s.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *runtimeState) run(ctx context.Context) {
	defer close(s.done)
	sched := time.NewTimer(time.Hour)
	sched.Stop()
	retry := time.NewTimer(time.Hour)
	retry.Stop()
	backoff := retryMin
	var lastRun time.Time
	reschedule := func() {
		sched.Stop()
		doc, err := loadDoc(ctx)
		if err != nil {
			slog.Default().Warn("routing: settings unavailable, rule-set schedule not set", "err", err)
			return
		}
		if next, ok := nextRun(doc, s.paths.RuleSetDir, time.Now(), lastRun); ok {
			sched.Reset(time.Until(next))
		}
	}
	fetch := func(retryAbsent bool) {
		retry.Stop()
		if !s.fetchMissing(ctx, retryAbsent) && ctx.Err() == nil {
			retry.Reset(backoff)
			backoff = min(2*backoff, retryMax)
		}
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.kick:
			// 设置变了(来源或条目可能变了):来源里没有的也再试一次。
			backoff = retryMin
			reschedule()
			fetch(true)
		case <-retry.C:
			fetch(false)
		case <-sched.C:
			lastRun = time.Now()
			s.scheduledUpdate(ctx)
			reschedule()
		}
	}
}

// referencedSets 被启用条目引用的公共规则集,按条目顺序去重。
func referencedSets(doc *settings.Document) []string {
	var out []string
	for _, e := range doc.Routing.Entries {
		if !e.Enabled {
			continue
		}
		for _, n := range e.Match.RuleSets {
			if _, ok := publicKind(n); ok && !slices.Contains(out, n) {
				out = append(out, n)
			}
		}
	}
	return out
}

// update 下载 names 并汇报,按结果更新失败记录。已在配置里的规则集文件被替换后内核会自己重读;此前没有文件、
// 这次下载成功的规则集要重新生成配置才会生效,所以有这类规则集时在后台 ApplyFull。
func (s *runtimeState) update(ctx context.Context, doc *settings.Document, names []string, reason string) fetchResult {
	var fresh []string
	for _, n := range names {
		if _, ok := ruleSetFile(s.paths.RuleSetDir, n); !ok {
			fresh = append(fresh, n)
		}
	}
	res := s.sets.fetch(ctx, doc.Routing, doc.Kernel.LocalInboundPort, names)
	s.noteResults(res)
	if slices.ContainsFunc(res.Updated, func(n string) bool { return slices.Contains(fresh, n) }) {
		applyAsync(ctx, ports.ApplyFull, reason)
	}
	return res
}

// noteResults 按一批下载的结果更新失败记录:成功的去掉,失败的记下原因、时间与是否来源里没有。
func (s *runtimeState) noteResults(res fetchResult) {
	s.failMu.Lock()
	defer s.failMu.Unlock()
	if s.failures == nil {
		s.failures = map[string]fetchFailure{}
	}
	for _, n := range res.Updated {
		delete(s.failures, n)
	}
	for i, n := range res.Failed {
		s.failures[n] = fetchFailure{
			reason: strings.TrimPrefix(res.Errors[i], n+"："),
			at:     res.At,
			absent: slices.Contains(res.absent, n),
		}
	}
}

func (s *runtimeState) isAbsent(name string) bool {
	s.failMu.Lock()
	defer s.failMu.Unlock()
	return s.failures[name].absent
}

// failureSnapshot 失败记录的副本(规则集列表用)。
func (s *runtimeState) failureSnapshot() map[string]fetchFailure {
	s.failMu.Lock()
	defer s.failMu.Unlock()
	return maps.Clone(s.failures)
}

// logFetch 记一批下载的结果:来源里没有的单独一条(只有名字,不带每个地址的原文,免得系统日志按行长截断),
// 其余失败带原因记一条 failed。返回除来源里没有的之外是否全部成功。
func logFetch(res fetchResult, done, failed string) bool {
	var names, errs []string
	for i, n := range res.Failed {
		if !slices.Contains(res.absent, n) {
			names, errs = append(names, n), append(errs, res.Errors[i])
		}
	}
	log := slog.Default()
	if len(res.absent) > 0 {
		log.Warn("routing: rule sets not in the source (every download address answered 404), left out of the config",
			"rule_sets", res.absent)
	}
	if len(names) > 0 {
		log.Warn(failed, "failed", names, "errors", errs)
	}
	if len(res.Updated) > 0 {
		log.Info(done, "rule_sets", res.Updated)
	}
	return len(names) == 0
}

// fetchMissing 下载被启用条目引用、还没有文件的公共规则集;没有要下载的或全部下载成功时返回 true。
// 来源里没有的只在 retryAbsent(设置变化后)时再试,不靠这里的退避重试;定时更新与立即更新也会再试。
func (s *runtimeState) fetchMissing(ctx context.Context, retryAbsent bool) bool {
	doc, err := loadDoc(ctx)
	if err != nil {
		slog.Default().Warn("routing: settings unavailable, rule-set check skipped", "err", err)
		return false
	}
	_, missing := publicSets(kconfig.NewInput(doc, nil, s.paths))
	if !retryAbsent {
		missing = slices.DeleteFunc(missing, s.isAbsent)
	}
	if len(missing) == 0 {
		return true
	}
	res := s.update(ctx, doc, missing, "rule sets downloaded")
	return logFetch(res, "routing: missing rule sets downloaded", "routing: rule-set download failed, will retry")
}

// scheduledUpdate 定时更新:重新下载被启用条目引用的全部公共规则集。
func (s *runtimeState) scheduledUpdate(ctx context.Context) {
	doc, err := loadDoc(ctx)
	if err != nil {
		slog.Default().Warn("routing: settings unavailable, scheduled rule-set update skipped", "err", err)
		return
	}
	names := referencedSets(doc)
	if len(names) == 0 {
		return
	}
	res := s.update(ctx, doc, names, "rule sets updated")
	logFetch(res, "routing: rule sets updated", "routing: scheduled rule-set update incomplete")
}

// nextRun 下一次定时更新的时刻;定时更新关闭或设置不完整时 ok 为 false。
//   - daily:面板时区的 HH:MM(时区拿不到时用系统时区);
//   - interval:从最旧的已下载规则集文件起算,面板重启不会让更新一再推迟;但距上一次定时更新(lastRun)
//     至少隔一个间隔,某个规则集一直下载失败时不会反复立即重试。
func nextRun(doc *settings.Document, dir string, now, lastRun time.Time) (time.Time, bool) {
	u := doc.Routing.RuleSetUpdate
	if !u.Enabled {
		return time.Time{}, false
	}
	switch u.Mode {
	case model.UpdateDaily:
		hm, err := time.Parse("15:04", u.At)
		if err != nil {
			return time.Time{}, false
		}
		loc := panelLocation(doc)
		t := now.In(loc)
		next := time.Date(t.Year(), t.Month(), t.Day(), hm.Hour(), hm.Minute(), 0, 0, loc)
		if !next.After(t) {
			next = time.Date(t.Year(), t.Month(), t.Day()+1, hm.Hour(), hm.Minute(), 0, 0, loc)
		}
		return next, true
	case model.UpdateInterval:
		if u.IntervalMin <= 0 {
			return time.Time{}, false
		}
		every := time.Duration(u.IntervalMin) * time.Minute
		base := now
		for _, n := range referencedSets(doc) {
			if fi, ok := ruleSetFile(dir, n); ok && fi.ModTime().Before(base) {
				base = fi.ModTime()
			}
		}
		if lastRun.After(base) {
			base = lastRun
		}
		next := base.Add(every)
		if next.Before(now) {
			next = now
		}
		return next, true
	}
	return time.Time{}, false
}

// panelLocation 面板时区(IANA 名);没设或本机没有该时区数据时用系统时区。
func panelLocation(doc *settings.Document) *time.Location {
	tz := strings.TrimSpace(doc.Panel.TimeZone)
	if tz == "" {
		return time.Local
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		slog.Default().Warn("routing: panel time zone unavailable, using the system time zone", "tz", tz, "err", err)
		return time.Local
	}
	return loc
}
