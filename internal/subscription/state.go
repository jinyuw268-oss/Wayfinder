package subscription

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"wayfinder/internal/model"
	"wayfinder/internal/settings"
)

// restoreFromCache 启动时把缓存里的内容与状态读回内存:内容按链接指纹对到当前的链接上(重启前改过链接也
// 对得上,已删链接的内容不读),上次的尝试时刻与失败次数一并恢复,缓存新鲜、没到计划时间的订阅不会补拉。
func (svc *Service) restoreFromCache(doc *settings.Document) {
	for _, sub := range doc.Subscriptions {
		if sub.Source != model.SourceRemote {
			continue
		}
		dir, ok := svc.cacheDirFor(sub.ID)
		if !ok {
			continue // 这种 id 不建缓存(见 saveCacheFor)
		}
		meta, bodies, err := loadCache(dir)
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				svc.logger.Warn("订阅缓存读不了，将重新拉取", "subscription", sub.ID, "err", err)
			}
			continue
		}
		pos := linkPositions(sub)
		svc.mu.Lock()
		st := svc.stateForLocked(sub.ID)
		for _, l := range meta.Links {
			if _, ok := pos[l.SHA256]; !ok {
				continue
			}
			if body, ok := bodies[l.SHA256]; ok {
				ld := newLinkData(body)
				ld.persisted.Store(true)
				st.links[l.SHA256] = ld
			}
			st.linkOK[l.SHA256] = l.OK
		}
		st.lastSuccess, st.lastAttempt, st.failCount = meta.UpdatedAt, meta.LastAttempt, meta.FailCount
		st.traffic, st.usage, st.lastError = meta.Traffic, meta.Usage, meta.LastError
		sources := svc.sourcesLocked(sub)
		svc.mu.Unlock()
		plan, _ := buildPlan(sub, sources)
		svc.mu.Lock()
		st.nodeIDs = plan.nodeIDSet()
		svc.mu.Unlock()
	}
}

// saveCacheFor 把一条远程订阅的运行态写进缓存。在 cacheMu 内按最新设置确认订阅仍在、仍是远程订阅,
// 与删除订阅时清缓存互斥,已删的订阅不会被重新建出目录。id 不能用作目录名时不建缓存、记警告,
// 这条订阅照常使用,只是重启后要重新拉取。
func (svc *Service) saveCacheFor(id string) {
	svc.cacheMu.Lock()
	defer svc.cacheMu.Unlock()
	doc, err := svc.store.Load(svc.ctx)
	if err != nil {
		return
	}
	sub, ok := findSub(doc, id)
	if !ok || sub.Source != model.SourceRemote {
		return
	}
	dir, ok := svc.cacheDirFor(id)
	if !ok {
		svc.logger.Warn("订阅 id 不能用作缓存目录名，不保存缓存", "subscription", id)
		return
	}
	svc.mu.Lock()
	st := svc.states[id]
	if st == nil {
		svc.mu.Unlock()
		return
	}
	meta := cacheMeta{
		UpdatedAt: st.lastSuccess, LastAttempt: st.lastAttempt, FailCount: st.failCount,
		Traffic: st.traffic, Usage: st.usage, LastError: st.lastError,
	}
	content := map[string]*linkData{}
	for _, u := range splitURLs(sub.URLs) {
		fp := linkFingerprint(u)
		meta.Links = append(meta.Links, cacheLink{SHA256: fp, OK: st.linkOK[fp]})
		if ld := st.links[fp]; ld != nil {
			content[fp] = ld
		}
	}
	svc.mu.Unlock()
	if err := saveCache(dir, meta, content); err != nil {
		svc.logger.Warn("订阅缓存落盘失败", "subscription", id, "err", err)
	}
}

// syncLinks 链接列表改了以后:已删链接的内容立即从内存与缓存里丢掉,其余内容按指纹留给对应的链接,
// 新链接在拉到之前没有内容。
func (svc *Service) syncLinks(sub model.Subscription) {
	pos := linkPositions(sub)
	svc.mu.Lock()
	st := svc.states[sub.ID]
	if st != nil {
		pruneLinksLocked(st, pos)
	}
	svc.mu.Unlock()
	if st != nil {
		svc.saveCacheFor(sub.ID)
	}
}

// dropSourceState 来源类型改了以后:丢掉上一种来源留下的内容、流量信息、失败原因与计划状态,
// 并删除缓存目录(只有远程订阅有缓存)。
func (svc *Service) dropSourceState(id string) {
	svc.mu.Lock()
	if st := svc.states[id]; st != nil {
		st.links, st.linkOK = map[string]*linkData{}, map[string]bool{}
		st.traffic, st.usage, st.lastError = nil, usageUnrecorded, ""
		st.lastSuccess, st.lastAttempt, st.failCount = time.Time{}, time.Time{}, 0
	}
	svc.mu.Unlock()
	svc.removeCache(id)
}

// removeCache 删除一条订阅的缓存目录(与写缓存互斥)。只删 subscriptions 目录的直接子目录;
// id 不能用作目录名时什么都不删(这种 id 从不建缓存)。
func (svc *Service) removeCache(id string) {
	dir, ok := svc.cacheDirFor(id)
	if !ok {
		return
	}
	svc.cacheMu.Lock()
	defer svc.cacheMu.Unlock()
	deleteCache(dir)
}

// gcCache 删掉已不是远程订阅的缓存目录(经备份恢复等其他途径删掉或改成内联的订阅)。
func (svc *Service) gcCache() {
	svc.cacheMu.Lock()
	defer svc.cacheMu.Unlock()
	entries, err := os.ReadDir(svc.cacheDir)
	if err != nil {
		return
	}
	doc, err := svc.store.Load(svc.ctx)
	if err != nil {
		return
	}
	remote := map[string]bool{}
	for _, s := range doc.Subscriptions {
		if s.Source == model.SourceRemote {
			remote[s.ID] = true
		}
	}
	for _, e := range entries {
		if !remote[e.Name()] {
			_ = os.RemoveAll(filepath.Join(svc.cacheDir, e.Name()))
		}
	}
}
