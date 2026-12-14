package probe

import (
	"context"
	"log/slog"
	"slices"
	"time"

	"wayfinder/internal/model"
	"wayfinder/internal/ports"
	"wayfinder/internal/settings"
)

// foState 一个故障转移组的调度状态(由 scheduler.mu 保护)。
type foState struct {
	// base 上一次判定开始(或首次见到该组)的时间;下一次判定在 base + 检查间隔。
	base    time.Time
	running bool
	// due 被要求立即判定;again 判定进行中又被要求时,结束后马上再判定一次。
	due   bool
	again bool
	// downLogged 这一轮故障(全部页签不通)已记过 warn,恢复后清掉。
	downLogged bool
}

// failoverInterval 每组检查间隔:组的 IntervalSec > 0 用它,否则 180 秒;与后台测速间隔无关。
func failoverInterval(g model.Group) time.Duration {
	if g.Probe.IntervalSec > 0 {
		return secs(g.Probe.IntervalSec)
	}
	return secs(defaultFailoverSecs)
}

// failoverLoop 按各组的检查间隔调度故障转移判定;设置变化或被要求立即判定时提前醒来。
func (s *scheduler) failoverLoop() {
	defer s.wg.Done()
	for {
		d := s.failoverRound(s.base)
		if _, alive := s.wait(s.base, d, s.foKick); !alive {
			return
		}
	}
}

// failoverRound 读设置里的故障转移组,到点(或被要求立即判定)且没在判定的组各起一次判定;顺带重算哪些组的
// 测速参数不合法(给 Latest 用)。返回距最近一个到点还有多久(-1 表示没有要等的)。
func (s *scheduler) failoverRound(ctx context.Context) time.Duration {
	doc, err := s.loadDoc(ctx)
	if err != nil {
		if ctx.Err() == nil {
			s.noteStoreDown(err)
		}
		return retryInterval
	}
	s.noteStoreUp()
	now := s.clk.Now()
	next := time.Duration(-1)
	live := map[string]bool{}
	invalid := map[string]model.NodeProbe{}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped {
		return -1
	}
	for _, g := range doc.Groups {
		if g.Type != model.GroupFailover {
			continue
		}
		live[g.ID] = true
		if _, err := checkParams(mergeParams(doc.Probe, &g.Probe, model.ProbeRequest{})); err != nil {
			invalid[g.Name] = s.invalidStatusLocked(g.Name, err, now)
		}
		st := s.fo[g.ID]
		if st == nil {
			st = &foState{base: now}
			s.fo[g.ID] = st
		}
		if st.running {
			continue // 判定结束时会再叫醒循环
		}
		at := st.base.Add(failoverInterval(g))
		if st.due || !now.Before(at) {
			st.due, st.running, st.base = false, true, now
			s.wg.Add(1)
			go s.runFailover(g, doc.Probe)
			continue
		}
		if wait := at.Sub(now); next < 0 || wait < next {
			next = wait
		}
	}
	s.foInvalid = invalid
	for id, st := range s.fo {
		if !live[id] && !st.running {
			delete(s.fo, id)
		}
	}
	return next
}

// invalidStatusLocked 测速参数不合法的故障转移组在 Latest 里的状态:failed,原因写明没有判定以及参数哪里不对;
// 原因没变时沿用第一次发现的时间。
func (s *scheduler) invalidStatusLocked(name string, err error, now time.Time) model.NodeProbe {
	reason := shorten("测速参数不合法，故障转移没有判定："+asMessage(err), reasonLimit)
	if old, ok := s.foInvalid[name]; ok && old.Reason == reason {
		return old
	}
	at := now.UTC()
	return model.NodeProbe{Status: model.NodeFailed, Reason: reason, TestedAt: &at}
}

// triggerFailover 要求立即对该组做一次故障转移判定(正在判定时,结束后再判定一次)。
func (s *scheduler) triggerFailover(id string) {
	s.mu.Lock()
	st := s.fo[id]
	if st == nil {
		st = &foState{base: s.clk.Now()}
		s.fo[id] = st
	}
	if st.running {
		st.again = true
	} else {
		st.due = true
	}
	s.mu.Unlock()
	kick(s.foKick)
}

func (s *scheduler) runFailover(g model.Group, global settings.Probe) {
	defer s.wg.Done()
	s.judgeFailover(s.base, g, global)
	s.mu.Lock()
	if st := s.fo[g.ID]; st != nil {
		st.running = false
		if st.again {
			st.again, st.due = false, true
		}
	}
	s.mu.Unlock()
	kick(s.foKick)
}

// failoverRun 一次判定的上下文。
type failoverRun struct {
	s      *scheduler
	ctx    context.Context
	clash  ports.Clash
	group  model.Group
	params params
	accept statusSet
	lanes  []string
	cur    int
	// alive 本次判定里各页签最近一次测速通不通;出错的那次尝试不算数,不记在这里。
	alive map[int]bool
}

// judgeFailover 一次故障转移判定。页签是内核里该组 All 的各项(顺序即优先级),Now 是当前页签;
// 页签健康 = 以页签标签测一次(测它当前选中的出口)。
func (s *scheduler) judgeFailover(ctx context.Context, g model.Group, global settings.Probe) {
	log := slog.Default()
	clash, err := s.kernelReady(ctx)
	if err != nil {
		log.Debug("failover check skipped", "group", g.Name, "code", codeOf(err))
		return
	}
	proxies, err := clash.Proxies(ctx)
	if err != nil {
		log.Debug("failover check skipped", "group", g.Name, "code", codeOf(err))
		return
	}
	kp, ok := proxies[g.Name]
	cur := slices.Index(kp.All, kp.Now)
	if !ok || cur < 0 {
		log.Debug("failover check skipped: group not in the running kernel", "group", g.Name)
		return
	}
	p := mergeParams(global, &g.Probe, model.ProbeRequest{})
	accept, err := checkParams(p)
	if err != nil {
		log.Warn("failover check skipped: invalid probe parameters", "group", g.Name, "reason", asMessage(err))
		return
	}
	f := &failoverRun{s: s, ctx: ctx, clash: clash, group: g, params: p, accept: accept,
		lanes: kp.All, cur: cur, alive: map[int]bool{}}
	f.judge()
}

func (f *failoverRun) judge() {
	cfg, _ := f.s.config()
	delay := secs(cfg.RecheckDelaySec)
	ok, concluded := f.test(tierCritical, f.cur)
	if !concluded {
		return
	}
	if !ok {
		// 当前页签不通:延迟后复查,仍不通才按顺序找第一个通的页签。
		if !f.s.sleep(f.ctx, delay) {
			return
		}
		if ok, concluded = f.test(tierCritical, f.cur); !concluded {
			return
		}
	}
	if !ok {
		var others []int
		for i := range f.lanes {
			if i != f.cur {
				others = append(others, i)
			}
		}
		if i, found := f.first(tierCritical, others); found {
			f.switchTo(i)
			return
		}
		f.allDown(others)
		return
	}
	f.s.failoverUp(f.group.ID)
	if f.cur == 0 {
		return
	}
	// 当前页签通、前面还有更高优先级的页签:以 background 测它们,有通的就延迟后再确认一次(回切防抖)。
	higher := make([]int, f.cur)
	for i := range higher {
		higher[i] = i
	}
	i, found := f.first(tierBackground, higher)
	if !found || !f.s.sleep(f.ctx, delay) {
		return
	}
	if ok, concluded := f.test(tierCritical, i); concluded && ok {
		f.switchTo(i)
	}
}

// test 测一个页签;concluded 为 false 表示这次尝试出错(不算数)。
func (f *failoverRun) test(t tier, i int) (ok, concluded bool) {
	res, err := f.s.await(f.ctx, f.key(i), f.accept, t, false)
	if err != nil {
		return false, false
	}
	f.alive[i] = passed(res)
	return f.alive[i], true
}

// first 按优先级顺序一次排进这些页签,再按顺序看结果:前面的都不通(或出错)、轮到的这个通时立即返回它,
// 不再等后面的页签(还在排队的撤掉,在测的照常记结论)。出错的尝试不算数。
func (f *failoverRun) first(t tier, idx []int) (int, bool) {
	keys := make([]jobKey, len(idx))
	for k, i := range idx {
		keys[k] = f.key(i)
	}
	found := -1
	_ = f.s.awaitEach(f.ctx, keys, f.accept, t, false, func(k int, p model.NodeProbe, err error) bool {
		if err != nil {
			return true
		}
		f.alive[idx[k]] = passed(p)
		if passed(p) {
			found = idx[k]
			return false
		}
		return true
	})
	return found, found >= 0
}

func (f *failoverRun) key(i int) jobKey {
	return jobKey{kind: kindNode, tag: f.lanes[i], params: f.params}
}

// switchTo 切到第 i 个页签并发事件;切换失败只记 warn,不发事件。
func (f *failoverRun) switchTo(i int) {
	log := slog.Default()
	g := f.group
	if err := f.clash.Select(f.ctx, g.Name, f.lanes[i]); err != nil {
		log.Warn("failover switch failed", "group", g.Name, "lane", f.lanes[i], "code", codeOf(err))
		return
	}
	f.s.failoverUp(g.ID)
	log.Info("failover switched", "group", g.Name, "from", f.lanes[f.cur], "to", f.lanes[i])
	alive := 0
	for _, ok := range f.alive {
		if ok {
			alive++
		}
	}
	f.s.publish(model.Event{Type: model.EventFailoverSwitched, Data: model.GroupView{
		ID:         g.ID,
		Name:       g.Name,
		Type:       model.GroupFailover,
		Now:        f.lanes[i],
		ActiveLane: &i,
		Probe: model.ProbeParams{
			URL:          f.params.URL,
			AcceptStatus: f.params.AcceptStatus,
			TimeoutMs:    f.params.TimeoutMs,
			IntervalSec:  int(failoverInterval(g) / time.Second),
			ToleranceMs:  g.Probe.ToleranceMs,
		},
		Alive: alive,
		Total: len(f.lanes),
	}})
}

// allDown 没有通的页签:保持现状;同一轮故障只记一次 warn。全部尝试都出错时不下结论。
func (f *failoverRun) allDown(others []int) {
	concluded := false
	for _, i := range others {
		if _, ok := f.alive[i]; ok {
			concluded = true
		}
	}
	if !concluded {
		slog.Default().Debug("failover check inconclusive: every lane probe failed with an error", "group", f.group.Name)
		return
	}
	s := f.s
	s.mu.Lock()
	st := s.fo[f.group.ID]
	first := st != nil && !st.downLogged
	if st != nil {
		st.downLogged = true
	}
	s.mu.Unlock()
	if first {
		slog.Default().Warn("failover group has no working lane; keeping the current one", "group", f.group.Name, "lanes", len(f.lanes))
	}
}

// failoverUp 组恢复(当前页签通或已切换),下一轮故障会重新记 warn。
func (s *scheduler) failoverUp(id string) {
	s.mu.Lock()
	if st := s.fo[id]; st != nil {
		st.downLogged = false
	}
	s.mu.Unlock()
}
