package probe

import (
	"context"
	"log/slog"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"wayfinder/internal/apiregistry"
	"wayfinder/internal/kconfig"
	"wayfinder/internal/model"
	"wayfinder/internal/ports"
	"wayfinder/internal/settings"
)

const (
	// connectivityTTL 检测结果的复用期。
	connectivityTTL = 60 * time.Second
	// connectivityWait 一次检测在测速超时与 callMargin 之外再等的时间(排队等名额、相邻发起的间隔)。
	// 测速超时取上限时,连同读默认出口的时限仍在前端写请求的 60 秒时限之内。
	connectivityWait = 15 * time.Second
	// exitLookupTimeout 读内核默认出口的时限。
	exitLookupTimeout = 5 * time.Second
	// maxExitDepth 沿组的当前选择展开出口时最多走的层数。
	maxExitDepth = 16
	// kernelTimeoutText 内核测速超时时失败原文的开头。
	kernelTimeoutText = "Timeout"
)

// 检测的两项在 legs 里的位置。
const (
	legDirect = iota
	legProxy
	legCount
)

type legs [legCount]checkLeg

// connectivity 网络检测,实现 ports.ConnectivityChecker:直连一项用国内测速地址经内核的直连出站,
// 代理一项用全局测速地址经内核的默认出口。两项作为 kindCheck 一起排进测速调度的 interactive 档,与节点测速共用名额。
// 同一键的检测正在进行时并入它;两项都得出内核结论的结果在 connectivityTTL 内复用,但带 UnselectedGroup 的结果
// (出口组还没有选定成员,内核刚启动或刚换过出站)不复用:组选定后出口就变了,下一次请求重新检测。
type connectivity struct {
	s *scheduler

	mu       sync.Mutex
	inflight map[checkKey]*checkRun
	// last 最近一次检测的结果可复用时指向它;最近一次不可复用时为 nil,不拿更早的结果顶替。
	last *checkRun
}

var _ ports.ConnectivityChecker = (*connectivity)(nil)

func newConnectivity(s *scheduler) *connectivity {
	return &connectivity{s: s, inflight: map[checkKey]*checkRun{}}
}

// checkKey 检测的合并与复用键:两项的有效参数、内核进程(重启后不复用)、代理一项的出口及其展开。
type checkKey struct {
	direct, proxy params
	pid           int
	startedAt     int64
	exit          string
}

// checkRun 一次检测;report 与 at 在 done 关闭前写好,之后只读。
type checkRun struct {
	key    checkKey
	done   chan struct{}
	report model.ConnectivityReport
	at     time.Time
}

// checkLeg 检测的一项:要测的内核标签与参数。skipped 为 true 时这一项不测,check 里已是结果。
type checkLeg struct {
	check   model.ConnectivityCheck
	tag     string
	params  params
	accept  statusSet
	skipped bool
}

// Check 见 ports.ConnectivityChecker。
func (c *connectivity) Check(ctx context.Context, req model.ConnectivityRequest) (model.ConnectivityReport, error) {
	s := c.s
	kc, err := ports.Lookup[ports.KernelController](s.hub)
	if err != nil {
		return model.ConnectivityReport{}, err
	}
	st, err := kc.Status(ctx)
	if err != nil {
		return model.ConnectivityReport{}, err
	}
	doc, err := s.loadDoc(ctx)
	if err != nil {
		return model.ConnectivityReport{}, err
	}
	var l legs
	l[legDirect] = newLeg("domesticUrl", kconfig.TagDirect, doc.Probe.DomesticURL, doc.Probe)
	l[legProxy] = newLeg("url", "", doc.Probe.URL, doc.Probe)
	if st.State != model.KernelRunning {
		reason := notRunningReason(st)
		return model.ConnectivityReport{
			Direct:    l[legDirect].notRunning(reason),
			Proxy:     l[legProxy].notRunning(reason),
			CheckedAt: s.clk.Now().UTC(),
		}, nil
	}

	key := checkKey{direct: l[legDirect].params, proxy: l[legProxy].params, pid: st.PID}
	if st.StartedAt != nil {
		key.startedAt = st.StartedAt.UnixNano()
	}
	clash, err := ports.Lookup[ports.Clash](s.hub)
	if err != nil {
		l[legDirect].skip(err)
		l[legProxy].skip(err)
	} else if exit, chain, unselected, err := c.defaultExit(ctx, clash); err != nil {
		l[legProxy].skip(err)
	} else {
		p := &l[legProxy]
		p.tag, p.check.Exit, p.check.Chain, p.check.UnselectedGroup = exit, exit, chain, unselected
		key.exit = strings.Join(append([]string{exit}, chain...), "\x00")
	}
	return c.join(ctx, key, req.Force, clash, l)
}

// join 复用、并入或发起一次检测并等它的结果;ctx 先结束时返回相应的错误,检测本身照常做完。
func (c *connectivity) join(ctx context.Context, key checkKey, force bool, clash ports.Clash, l legs) (model.ConnectivityReport, error) {
	s := c.s
	c.mu.Lock()
	if last := c.last; !force && last != nil && last.key == key && s.clk.Now().Sub(last.at) < connectivityTTL {
		rep := cloneReport(last.report)
		c.mu.Unlock()
		rep.Cached = true
		return rep, nil
	}
	run, ok := c.inflight[key]
	switch {
	case ok:
		slog.Default().Debug("connectivity check joined the one in progress", "force", force)
	case !s.track():
		c.mu.Unlock()
		return model.ConnectivityReport{}, errStopped
	default:
		run = &checkRun{key: key, done: make(chan struct{})}
		c.inflight[key] = run
		go c.run(run, clash, l)
	}
	c.mu.Unlock()
	select {
	case <-run.done:
	case <-ctx.Done():
		select {
		case <-run.done: // 结果与放弃同时到达时,以结果为准
		default:
			return model.ConnectivityReport{}, ctxError(ctx)
		}
	}
	return cloneReport(run.report), nil
}

// run 做一次检测,不随发起它的请求取消;截止时间为测速超时加 callMargin 与 connectivityWait。
func (c *connectivity) run(run *checkRun, clash ports.Clash, l legs) {
	s := c.s
	defer s.wg.Done()
	budget := callMargin + connectivityWait
	for _, leg := range l {
		if !leg.skipped {
			budget = max(budget, time.Duration(leg.params.TimeoutMs)*time.Millisecond+callMargin+connectivityWait)
		}
	}
	ctx, cancel := s.clk.WithTimeout(s.base, budget)
	reusable := c.measure(ctx, clash, &l)
	cancel()
	for _, leg := range l {
		if leg.check.UnselectedGroup != "" {
			reusable = false
		}
	}

	now := s.clk.Now()
	c.mu.Lock()
	run.report = model.ConnectivityReport{Direct: l[legDirect].check, Proxy: l[legProxy].check, CheckedAt: now.UTC()}
	run.at = now
	if c.inflight[run.key] == run {
		delete(c.inflight, run.key)
	}
	c.last = nil
	if reusable {
		c.last = run
	}
	c.mu.Unlock()
	close(run.done)
}

// measure 把要测的项一起排进 interactive 档并等结果,写进各项的 check;返回是否每一项都得出了内核结论。
// 两项的可接受状态码都取全局设置,用同一个集合判定。
func (c *connectivity) measure(ctx context.Context, clash ports.Clash, l *legs) bool {
	s := c.s
	var (
		keys []jobKey
		idx  []int
	)
	for i, leg := range l {
		if !leg.skipped {
			keys = append(keys, jobKey{kind: kindCheck, tag: leg.tag, params: leg.params})
			idx = append(idx, i)
		}
	}
	if len(keys) == 0 {
		return false
	}
	s.noteKernelQueue(ctx, clash)
	concluded := 0
	err := s.awaitEach(ctx, keys, l[idx[0]].accept, tierInteractive, false, func(i int, p model.NodeProbe, err error) bool {
		if err != nil {
			l[idx[i]].skip(err)
		} else {
			l[idx[i]].apply(p)
			concluded++
		}
		return true
	})
	if err != nil {
		for _, i := range idx {
			l[i].skip(err)
		}
	}
	return concluded == legCount
}

func newLeg(field, tag, rawURL string, p settings.Probe) checkLeg {
	lp := params{URL: strings.TrimSpace(rawURL), TimeoutMs: p.TimeoutMs, AcceptStatus: canonicalStatus(p.AcceptStatus)}
	l := checkLeg{tag: tag, params: lp, check: model.ConnectivityCheck{URL: lp.URL, Host: hostOf(lp.URL), Exit: tag}}
	err := checkURL(field, lp.URL)
	if err == nil {
		l.accept, err = checkParams(lp)
	}
	if err != nil {
		l.skip(err)
	}
	return l
}

// apply 记下内核的测速结论:良好与延迟偏高都算可达;内核报失败时,原文以 Timeout 开头的算超时。
func (l *checkLeg) apply(p model.NodeProbe) {
	l.skipped = true
	switch p.Status {
	case model.NodeOK, model.NodeSlow:
		l.check.OK, l.check.DelayMs = true, p.DelayMs
	case model.NodeUnexpected:
		l.check.Failure, l.check.StatusCode = model.ConnectivityUnexpectedStatus, p.StatusCode
	default:
		l.check.Failure, l.check.Reason = model.ConnectivityFailed, p.Reason
		if strings.HasPrefix(p.Reason, kernelTimeoutText) {
			l.check.Failure = model.ConnectivityTimeout
		}
	}
}

// skip 这一项按错误给出结果(已有结果时不变):not_supported、timeout 各自成类,其余算面板这边出错;
// 原因取错误信息。
func (l *checkLeg) skip(err error) {
	if l.skipped {
		return
	}
	l.skipped = true
	e := apiregistry.AsError(err)
	l.check.Reason = e.Message
	switch e.Code {
	case model.CodeNotSupported:
		l.check.Failure = model.ConnectivityNotSupported
	case model.CodeTimeout:
		l.check.Failure = model.ConnectivityTimeout
	default:
		l.check.Failure = model.ConnectivityError
	}
}

// notRunning 内核没在运行时这一项的结果。
func (l checkLeg) notRunning(reason string) model.ConnectivityCheck {
	ch := model.ConnectivityCheck{URL: l.check.URL, Host: l.check.Host, Exit: l.check.Exit}
	ch.Failure, ch.Reason = model.ConnectivityKernelNotRunning, reason
	return ch
}

func notRunningReason(st model.KernelStatus) string {
	switch st.State {
	case model.KernelStarting:
		return "内核正在启动"
	case model.KernelStopping:
		return "内核正在停止"
	case model.KernelFailed:
		if st.Error != nil && st.Error.Message != "" {
			return "内核运行异常：" + shorten(st.Error.Message, reasonLimit)
		}
		return "内核运行异常"
	}
	return "内核未运行"
}

// defaultExit 读内核的默认出口:内核管理接口合成的全局组的当前选择,即内核配置的 route.final(分流设置的兜底出口);
// 出口是组时一并返回沿各级组当前选择的展开,以及展开停在的、还没有选定成员的组(见 exitChain)。
// 内核没有给出时返回 not_supported。
func (c *connectivity) defaultExit(ctx context.Context, clash ports.Clash) (exit string, chain []string, unselected string, err error) {
	ctx, cancel := c.s.clk.WithTimeout(ctx, exitLookupTimeout)
	defer cancel()
	proxies, err := clash.Proxies(ctx)
	if err != nil {
		return "", nil, "", err
	}
	for name, p := range proxies {
		if strings.EqualFold(name, globalGroup) && p.Now != "" {
			chain, unselected = exitChain(proxies, p.Now)
			return p.Now, chain, unselected, nil
		}
	}
	return "", nil, "", model.NewError(model.CodeNotSupported, "内核没有给出默认出口")
}

// exitChain 出口是组时,从出口起沿各级组的当前选择展开(防环,最多 maxExitDepth 层);出口不是组时返回 nil。
// 展开停在一个没有当前选择的组上时(urltest 组首轮测速完成前),unselected 为这个组的名字,否则为空。
func exitChain(proxies map[string]ports.ClashProxy, exit string) (chain []string, unselected string) {
	p, ok := proxies[exit]
	if !ok || !isKernelGroup(p) {
		return nil, ""
	}
	chain = []string{exit}
	for len(chain) < maxExitDepth && p.Now != "" && !slices.Contains(chain, p.Now) {
		next := p.Now
		chain = append(chain, next)
		if p, ok = proxies[next]; !ok || !isKernelGroup(p) {
			return chain, ""
		}
	}
	if p.Now == "" {
		unselected = chain[len(chain)-1]
	}
	return chain, unselected
}

// track 登记一个调度器停止时要等的 goroutine;调度器已停止时返回 false。
func (s *scheduler) track() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped {
		return false
	}
	s.wg.Add(1)
	return true
}

func hostOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return u.Hostname()
}

func cloneReport(r model.ConnectivityReport) model.ConnectivityReport {
	r.Direct.Chain = slices.Clone(r.Direct.Chain)
	r.Proxy.Chain = slices.Clone(r.Proxy.Chain)
	return r
}
