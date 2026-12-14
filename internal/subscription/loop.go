package subscription

import (
	"time"

	"wayfinder/internal/model"
	"wayfinder/internal/settings"
)

// onStoreChange 订阅、节点组、链式代理(影响显示名)或面板时区变化时唤醒定时循环重排计划、重算快照。
func (svc *Service) onStoreChange(ch settings.Change) {
	if ch.Has(settings.SectionSubscriptions) || ch.Has(settings.SectionGroups) ||
		ch.Has(settings.SectionChains) || ch.Has(settings.SectionPanel) {
		svc.signalWake()
	}
}

func (svc *Service) signalWake() {
	select {
	case svc.wake <- struct{}{}:
	default:
	}
}

// run 定时循环:到下一次计划时刻(最长一分钟复查一次)或设置变化时 reconcile;服务停止时退出。
func (svc *Service) run() {
	svc.reconcile()
	for {
		select {
		case <-svc.ctx.Done():
			return
		case <-svc.wake:
		case <-svc.clock.After(svc.sleepDuration()):
		}
		if svc.ctx.Err() != nil {
			return
		}
		svc.reconcile()
	}
}

// reconcile 修剪已删订阅的运行态与缓存、把到点的订阅排进定时队列(已排队或刷新中的不再排),并重算快照、按需下发。
func (svc *Service) reconcile() {
	doc, err := svc.store.Load(svc.ctx)
	if err != nil {
		return
	}
	alive := make(map[string]bool, len(doc.Subscriptions))
	for _, s := range doc.Subscriptions {
		alive[s.ID] = true
	}
	loc := loadLocation(doc.Panel.TimeZone)
	now := svc.clock.Now()
	queued := false
	svc.mu.Lock()
	for id := range svc.states {
		if !alive[id] && svc.flights[id] == nil {
			delete(svc.states, id)
		}
	}
	for _, sub := range doc.Subscriptions {
		if sub.Source == model.SourceRemote && sub.Enabled && svc.dueLocked(sub, loc, now) {
			svc.states[sub.ID].queued = true
			svc.queue = append(svc.queue, sub.ID)
			queued = true
		}
	}
	svc.mu.Unlock()
	if queued {
		select {
		case svc.kick <- struct{}{}:
		default:
		}
	}
	svc.gcCache()
	svc.recompute(svc.ctx)
	svc.flushApply("subscription settings change")
}

// dueLocked 一条启用的远程订阅现在是否该排进定时队列:刷新中或已排队的不算(调用方持有 svc.mu)。
func (svc *Service) dueLocked(sub model.Subscription, loc *time.Location, now time.Time) bool {
	st := svc.stateForLocked(sub.ID)
	if st.updating || st.queued {
		return false
	}
	return svc.scheduledLocked(sub, loc, now)
}

// scheduledLocked 按计划现在是否该刷新:缺内容的按退避尽快补拉,其余按自动更新计划与失败退避。
func (svc *Service) scheduledLocked(sub model.Subscription, loc *time.Location, now time.Time) bool {
	st := svc.stateForLocked(sub.ID)
	at, ok := refreshAt(sub.AutoUpdate, loc, st.lastSuccess, st.lastAttempt, st.failCount, svc.needsContentLocked(sub), now)
	return ok && !at.After(now)
}

// needsContentLocked 远程订阅里有还没拉到过内容的链接(新订阅、新加的链接、缓存丢失)。
func (svc *Service) needsContentLocked(sub model.Subscription) bool {
	st := svc.states[sub.ID]
	for _, u := range splitURLs(sub.URLs) {
		if st == nil || st.links[linkFingerprint(u)] == nil {
			return true
		}
	}
	return false
}

// sleepDuration 到最近一次计划刷新的等待时长,夹在 [5s, 1min] 之间以便周期性复查。
func (svc *Service) sleepDuration() time.Duration {
	doc, err := svc.store.Load(svc.ctx)
	if err != nil {
		return time.Minute
	}
	loc := loadLocation(doc.Panel.TimeZone)
	now := svc.clock.Now()
	best := time.Minute
	svc.mu.Lock()
	for _, sub := range doc.Subscriptions {
		if sub.Source != model.SourceRemote || !sub.Enabled {
			continue
		}
		st := svc.states[sub.ID]
		if st == nil || st.updating || st.queued {
			continue
		}
		if at, ok := refreshAt(sub.AutoUpdate, loc, st.lastSuccess, st.lastAttempt, st.failCount, svc.needsContentLocked(sub), now); ok {
			best = min(best, at.Sub(now))
		}
	}
	svc.mu.Unlock()
	return max(best, 5*time.Second)
}

// launcher 依次发起定时队列里的刷新,相邻两次之间错开 svc.stagger,避免同时发起。
func (svc *Service) launcher() {
	var last time.Time
	for {
		svc.mu.Lock()
		var id string
		if len(svc.queue) > 0 {
			id, svc.queue = svc.queue[0], svc.queue[1:]
		}
		svc.mu.Unlock()
		if id == "" {
			select {
			case <-svc.ctx.Done():
				return
			case <-svc.kick:
				continue
			}
		}
		if wait := svc.stagger - svc.clock.Now().Sub(last); !last.IsZero() && wait > 0 {
			select {
			case <-svc.ctx.Done():
				return
			case <-svc.clock.After(wait):
			}
		}
		svc.launchScheduled(id)
		last = svc.clock.Now()
	}
}

// launchScheduled 发起一条排队的定时刷新;发起前按最新设置再确认一次仍该刷新(期间可能已手动刷新、停用或删除)。
func (svc *Service) launchScheduled(id string) {
	doc, err := svc.store.Load(svc.ctx)
	var (
		sub model.Subscription
		ok  bool
		loc = time.Local
	)
	if err == nil {
		sub, ok = findSub(doc, id)
		loc = loadLocation(doc.Panel.TimeZone)
	}
	svc.mu.Lock()
	due := false
	if st := svc.states[id]; st != nil {
		due = ok && sub.Source == model.SourceRemote && sub.Enabled && !st.updating && svc.scheduledLocked(sub, loc, svc.clock.Now())
		if !due {
			st.queued = false
		}
	}
	svc.mu.Unlock()
	// 要刷新的不在这里清排队标记:startFlight 在同一把锁里把它换成「刷新中」,中间不会被再排一次。
	if due {
		if _, err := svc.startFlight(sub, false, "subscription scheduled refresh"); err != nil {
			svc.mu.Lock()
			if st := svc.states[id]; st != nil {
				st.queued = false
			}
			svc.mu.Unlock()
		}
	}
}
