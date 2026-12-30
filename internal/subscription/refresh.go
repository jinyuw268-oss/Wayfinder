package subscription

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"

	"wayfinder/internal/model"
	"wayfinder/internal/ports"
	"wayfinder/internal/settings"
)

var (
	errSubNotFound = model.NewError(model.CodeNotFound, "订阅不存在")
	errStopping    = model.NewError(model.CodeUnavailable, "订阅模块正在停止")
)

// flight 一条订阅的一次刷新。同一订阅同时只有一次在跑:拉取设置相同的请求共用它的结果,设置变了
// (如刚改了链接)的请求排在它后面另跑一次。刷新在服务的 ctx 下运行,发起请求的连接断开不影响它。
type flight struct {
	key    string
	batch  bool // 属于「刷新全部」:结束时不单独下发,由批次统一下发一次
	reason string
	done   chan struct{}
	res    model.RefreshResult
	err    error
}

// fetchKey 决定拉取结果的那些设置(来源、链接、User-Agent、证书校验、内联内容)的指纹。
func fetchKey(sub model.Subscription) string {
	h := sha256.New()
	fmt.Fprintf(h, "%s\x00%s\x00%s\x00%t\x00", sub.Source, strings.Join(splitURLs(sub.URLs), "\n"), sub.UserAgent, sub.VerifyTLS)
	if sub.Source == model.SourceInline {
		h.Write([]byte(sub.Inline))
	}
	return hex.EncodeToString(h.Sum(nil))
}

// startFlight 为一条订阅发起一次刷新,或加入设置相同、正在进行的那次;不阻塞。服务已停止时返回 unavailable。
func (svc *Service) startFlight(sub model.Subscription, batch bool, reason string) (*flight, error) {
	key := fetchKey(sub)
	svc.mu.Lock()
	prev := svc.flights[sub.ID]
	if prev != nil && prev.key == key {
		svc.stateForLocked(sub.ID).queued = false // 定时队列里的那次由进行中的这次代替
		svc.mu.Unlock()
		return prev, nil
	}
	f := &flight{key: key, batch: batch, reason: reason, done: make(chan struct{})}
	svc.flights[sub.ID] = f
	st := svc.stateForLocked(sub.ID)
	st.updating, st.queued = true, false
	svc.mu.Unlock()
	if svc.goBackground(func() { svc.runFlight(sub.ID, f, prev) }) {
		return f, nil
	}
	svc.finishFlight(sub.ID, f)
	f.err = errStopping
	close(f.done)
	return nil, errStopping
}

func (svc *Service) runFlight(id string, f *flight, prev *flight) {
	if prev != nil {
		select {
		case <-prev.done:
		case <-svc.ctx.Done():
		}
	}
	f.res, f.err = svc.refreshOnce(id)
	if f.err == nil {
		// 先重算快照,再清「刷新中」、发事件、交回结果:看到刷新结束的一方读到的已是新节点与新的节点数。
		svc.recompute(svc.ctx)
	}
	svc.finishFlight(id, f)
	if f.err == nil {
		svc.publish(f.res)
		if !f.batch {
			svc.flushApply(f.reason)
		}
	}
	close(f.done)
}

// finishFlight 刷新结束:没有排在后面的刷新时清掉「刷新中」。
func (svc *Service) finishFlight(id string, f *flight) {
	svc.mu.Lock()
	defer svc.mu.Unlock()
	if svc.flights[id] == f {
		delete(svc.flights, id)
		if st := svc.states[id]; st != nil {
			st.updating = false
		}
	}
}

// waitFlight 等一次刷新结束;ctx 先结束时返回 ctx 的错误,刷新照常在后台完成。
func waitFlight(ctx context.Context, f *flight) (model.RefreshResult, error) {
	select {
	case <-f.done:
		return f.res, f.err
	case <-ctx.Done():
		return model.RefreshResult{}, ctx.Err()
	}
}

// refreshOnce 按最新设置刷新一条订阅:远程订阅并发拉取全部链接后按链接合并,内联订阅重新读一遍内容。
// 拉取期间订阅被删除时什么都不留(不写缓存),返回 not_found;服务停止导致的中断不计为失败。
func (svc *Service) refreshOnce(id string) (model.RefreshResult, error) {
	ctx := svc.ctx
	doc, err := svc.store.Load(ctx)
	if err != nil {
		return model.RefreshResult{}, err
	}
	sub, ok := findSub(doc, id)
	if !ok {
		return model.RefreshResult{}, errSubNotFound
	}
	now := svc.clock.Now().UTC()
	fetched := splitURLs(sub.URLs)
	var results []fetchResult
	if sub.Source == model.SourceRemote {
		port, up := svc.kernelReach(ctx, doc)
		results = svc.fetchAll(ctx, fetched, sub.UserAgent, sub.VerifyTLS, port, up)
		if ctx.Err() != nil {
			return model.RefreshResult{}, errStopping
		}
		// 以拉取结束时的设置为准:期间被删掉的订阅或链接不留内容。
		if doc, err = svc.store.Load(ctx); err != nil {
			return model.RefreshResult{}, err
		}
		if sub, ok = findSub(doc, id); !ok {
			return model.RefreshResult{}, errSubNotFound
		}
	}

	res := model.RefreshResult{SubscriptionID: id, OK: true, At: now}
	remote := sub.Source == model.SourceRemote && results != nil
	svc.mu.Lock()
	st := svc.stateForLocked(id)
	oldIDs := st.nodeIDs
	var errs []string
	if remote {
		res.OK, errs = mergeLocked(st, sub, fetched, results)
		st.lastAttempt = now
	}
	sources := svc.sourcesLocked(sub)
	svc.mu.Unlock()

	plan, readErrs := buildPlan(sub, sources)
	if !remote && len(readErrs) > 0 {
		res.OK = false
	}
	errs = append(errs, readErrs...)
	newIDs := plan.nodeIDSet()

	svc.mu.Lock()
	st.nodeIDs = newIDs
	switch {
	case res.OK:
		st.lastError, st.lastSuccess = "", now
		if remote {
			st.failCount = 0
		}
	default:
		st.lastError = strings.Join(errs, "；")
		if remote {
			st.failCount++
		}
	}
	svc.mu.Unlock()

	res.NodeCount = plan.keptCount()
	res.Failed = plan.failedCount()
	res.Added, res.Removed = diffCount(oldIDs, newIDs)
	res.Errors = errs
	if remote {
		svc.saveCacheFor(id)
	}
	return res, nil
}

// mergeLocked 把拉取结果并进运行态:内容按链接指纹存放(内容没变时保留原来那份,不必重新识别与落盘);
// 拉取期间被删掉的链接不留,已不在列表里的旧内容丢弃。失败的链接沿用上次的内容,原因按当前列表里的序号称呼。
func mergeLocked(st *subState, sub model.Subscription, fetched []string, results []fetchResult) (bool, []string) {
	pos := linkPositions(sub)
	ok := true
	var errs []string
	loaded, usage := false, false
	for i, r := range results {
		fp := linkFingerprint(fetched[i])
		idx, keep := pos[fp]
		if !keep {
			continue
		}
		if !r.ok {
			st.linkOK[fp] = false
			ok = false
			errs = append(errs, fmt.Sprintf("第 %d 条链接：%s", idx+1, r.err))
			continue
		}
		if old := st.links[fp]; old == nil || !bytes.Equal(old.body, r.data.body) {
			st.links[fp] = r.data
		}
		st.linkOK[fp] = true
		loaded = true
		if r.traffic != nil {
			st.traffic, usage = r.traffic, r.usage
		}
	}
	// 没给出流量头时总量与到期沿用上次的信息,用量标为未提供,展示端据此不显示旧数。
	if loaded {
		st.usage = usageReported
		if !usage {
			st.usage = usageAbsent
		}
	}
	pruneLinksLocked(st, pos)
	return ok, errs
}

// linkPositions 链接指纹 → 在订阅链接列表里的位置。
func linkPositions(sub model.Subscription) map[string]int {
	pos := map[string]int{}
	for i, u := range splitURLs(sub.URLs) {
		pos[linkFingerprint(u)] = i
	}
	return pos
}

// pruneLinksLocked 丢掉已不在链接列表里的内容与状态。
func pruneLinksLocked(st *subState, pos map[string]int) {
	for fp := range st.links {
		if _, ok := pos[fp]; !ok {
			delete(st.links, fp)
		}
	}
	for fp := range st.linkOK {
		if _, ok := pos[fp]; !ok {
			delete(st.linkOK, fp)
		}
	}
}

// kernelReach 取内核回环入站端口与内核是否在运行(拉取失败时的回退依据)。
func (svc *Service) kernelReach(ctx context.Context, doc *settings.Document) (int, bool) {
	port := doc.Kernel.LocalInboundPort
	if port <= 0 {
		return 0, false
	}
	kc, err := ports.Lookup[ports.KernelController](svc.hub)
	if err != nil {
		return port, false
	}
	status, err := kc.Status(ctx)
	if err != nil {
		return port, false
	}
	return port, status.State == model.KernelRunning
}
