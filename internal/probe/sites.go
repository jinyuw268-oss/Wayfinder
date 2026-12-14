package probe

import (
	"context"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	"wayfinder/internal/apiregistry"
	"wayfinder/internal/kconfig"
	"wayfinder/internal/model"
	"wayfinder/internal/ports"
	"wayfinder/internal/settings"
	"wayfinder/internal/siteexplain"
)

// SiteQuery 是常用网站检测交给分流推算的目标。来源终端保持零值。
type SiteQuery = siteexplain.Query

// SiteChoice 是分流推算交回的出口。
type SiteChoice = siteexplain.Choice

// sitesChecker 按当前分流推算每个常用网站的出口,再测最终出站。
// 拒绝不测速;出口组还没有当前选择时不测、也不把这次结果放进 60 秒缓存。
type sitesChecker struct {
	s       *scheduler
	paths   ports.Paths
	explain func(context.Context, *kconfig.Input, SiteQuery) (SiteChoice, error)

	mu       chan struct{}
	last     *sitesCached
	inflight map[string]*sitesRun
}

type sitesCached struct {
	key    string
	report model.SitesReport
	at     time.Time
}

type sitesRun struct {
	key    string
	done   chan struct{}
	report model.SitesReport
}

func newSites(s *scheduler, paths ports.Paths) *sitesChecker {
	return &sitesChecker{s: s, paths: paths, mu: make(chan struct{}, 1), inflight: map[string]*sitesRun{}}
}

func (c *sitesChecker) lock()   { c.mu <- struct{}{} }
func (c *sitesChecker) unlock() { <-c.mu }

func handleSites(w http.ResponseWriter, r *http.Request) error {
	var req model.SitesRequest
	if err := apiregistry.DecodeJSON(r, &req); err != nil {
		return err
	}
	moduleMu.Lock()
	sc := sitesRunning
	moduleMu.Unlock()
	if sc == nil {
		return model.NewError(model.CodeUnavailable, "测速尚未就绪")
	}
	rep, err := sc.Check(r.Context(), req)
	if err != nil {
		return err
	}
	return apiregistry.OK(w, rep)
}

// Check 检测面板设置里的常用网站。force 为真时不复用 60 秒内的结果。
func (c *sitesChecker) Check(ctx context.Context, req model.SitesRequest) (model.SitesReport, error) {
	s := c.s
	kc, err := ports.Lookup[ports.KernelController](s.hub)
	if err != nil {
		return model.SitesReport{}, err
	}
	st, err := kc.Status(ctx)
	if err != nil {
		return model.SitesReport{}, err
	}
	doc, err := s.loadDoc(ctx)
	if err != nil {
		return model.SitesReport{}, err
	}
	in := kconfig.NewInput(doc, nil, c.paths)
	if st.State != model.KernelRunning {
		reason := notRunningReason(st)
		now := s.clk.Now().UTC()
		sites := make([]model.SiteCheck, 0, len(doc.Panel.Sites))
		for _, site := range doc.Panel.Sites {
			item, err := c.planSite(ctx, in, doc, nil, nil, site)
			if err != nil {
				return model.SitesReport{}, err
			}
			if item.probe {
				item.check.Failure = model.ConnectivityKernelNotRunning
				item.check.Reason = reason
				item.check.OK = false
			}
			sites = append(sites, item.check)
		}
		return model.SitesReport{Sites: sites, CheckedAt: now}, nil
	}
	clash, err := ports.Lookup[ports.Clash](s.hub)
	if err != nil {
		return model.SitesReport{}, err
	}
	proxies, perr := clash.Proxies(ctx)

	plans := make([]sitePlan, 0, len(doc.Panel.Sites))
	var key strings.Builder
	key.WriteString(strconv.Itoa(st.PID))
	key.WriteByte(0)
	if st.StartedAt != nil {
		key.WriteString(strconv.FormatInt(st.StartedAt.UnixNano(), 10))
	}
	for _, site := range doc.Panel.Sites {
		item, err := c.planSite(ctx, in, doc, proxies, perr, site)
		if err != nil {
			return model.SitesReport{}, err
		}
		plans = append(plans, item)
		key.WriteByte(0)
		key.WriteString(site.Name)
		key.WriteByte(0)
		key.WriteString(site.URL)
		key.WriteByte(0)
		key.WriteString(string(item.check.ExitKind))
		key.WriteByte(0)
		key.WriteString(item.check.ExitName)
		key.WriteByte(0)
		key.WriteString(item.tag)
		key.WriteByte(0)
		key.WriteString(item.check.UnselectedGroup)
	}
	key.WriteByte(0)
	key.WriteString(strconv.Itoa(doc.Probe.TimeoutMs))
	key.WriteByte(0)
	key.WriteString(canonicalStatus(doc.Probe.AcceptStatus))
	cacheKey := key.String()

	reusable := true
	for _, item := range plans {
		if item.check.UnselectedGroup != "" {
			reusable = false
		}
	}
	return c.settle(ctx, req.Force, cacheKey, reusable, plans, clash, doc.Probe)
}

// settle 复用 60 秒内的结果,或并入正在进行的同一轮;都没有时才新测。
// force 只跳过复用,仍并入正在进行的检测。
func (c *sitesChecker) settle(ctx context.Context, force bool, cacheKey string, reusable bool, plans []sitePlan, clash ports.Clash, probe settings.Probe) (model.SitesReport, error) {
	s := c.s
	c.lock()
	if !force {
		if last := c.last; last != nil && last.key == cacheKey && s.clk.Now().Sub(last.at) < connectivityTTL {
			rep := cloneSites(last.report)
			rep.Cached = true
			c.unlock()
			return rep, nil
		}
	}
	if run, ok := c.inflight[cacheKey]; ok {
		c.unlock()
		slog.Default().Debug("site check joined the one in progress", "force", force)
		return waitSites(ctx, run)
	}
	if !s.track() {
		c.unlock()
		return model.SitesReport{}, errStopped
	}
	run := &sitesRun{key: cacheKey, done: make(chan struct{})}
	c.inflight[cacheKey] = run
	c.unlock()
	go c.measureAll(run, clash, plans, probe, reusable)
	return waitSites(ctx, run)
}

func (c *sitesChecker) measureAll(run *sitesRun, clash ports.Clash, plans []sitePlan, probe settings.Probe, reusable bool) {
	s := c.s
	defer s.wg.Done()
	budget := time.Duration(probe.TimeoutMs)*time.Millisecond + callMargin + connectivityWait
	ctx, cancel := s.clk.WithTimeout(s.base, budget)
	defer cancel()
	for i := range plans {
		if !plans[i].probe {
			continue
		}
		ok, delay, failure, reason := c.measure(ctx, clash, plans[i].tag, plans[i].check.URL, probe)
		plans[i].check.OK = ok
		plans[i].check.DelayMs = delay
		plans[i].check.Failure = failure
		plans[i].check.Reason = reason
	}
	sites := make([]model.SiteCheck, len(plans))
	for i := range plans {
		sites[i] = plans[i].check
	}
	rep := model.SitesReport{Sites: sites, CheckedAt: s.clk.Now().UTC()}
	now := s.clk.Now()
	c.lock()
	if c.inflight[run.key] == run {
		delete(c.inflight, run.key)
	}
	if reusable {
		c.last = &sitesCached{key: run.key, report: rep, at: now}
	}
	run.report = rep
	c.unlock()
	close(run.done)
}

func waitSites(ctx context.Context, run *sitesRun) (model.SitesReport, error) {
	select {
	case <-run.done:
	case <-ctx.Done():
		select {
		case <-run.done:
		default:
			return model.SitesReport{}, ctxError(ctx)
		}
	}
	return cloneSites(run.report), nil
}

func cloneSites(r model.SitesReport) model.SitesReport {
	r.Sites = append([]model.SiteCheck(nil), r.Sites...)
	return r
}

type sitePlan struct {
	check model.SiteCheck
	tag   string
	probe bool
}

func (c *sitesChecker) planSite(ctx context.Context, in *kconfig.Input, doc *settings.Document, proxies map[string]ports.ClashProxy, proxiesErr error, site settings.WatchSite) (sitePlan, error) {
	if !settings.ValidWatchURL(site.URL) {
		return sitePlan{check: model.SiteCheck{
			URL:     site.URL,
			Host:    hostOf(site.URL),
			Failure: model.ConnectivityError,
			Reason:  "常用网站的网址须为带主机的 http 或 https",
		}}, nil
	}
	target, err := siteTarget(site.URL)
	if err != nil {
		return sitePlan{}, err
	}
	decide := c.explain
	if decide == nil {
		decide = siteexplain.Explain
	}
	if decide == nil {
		return sitePlan{}, model.Errorf(model.CodeInternal, "常用网站检测还没有接上分流推算")
	}
	d, err := decide(ctx, in, target)
	if err != nil {
		return sitePlan{}, err
	}
	kind, name, mark, blocked := siteExit(doc, d)
	ch := model.SiteCheck{URL: site.URL, Host: hostOf(site.URL), ExitKind: kind, ExitName: name, Mark: mark, Blocked: blocked}
	if blocked {
		return sitePlan{check: ch}, nil
	}
	if proxiesErr != nil {
		e := apiregistry.AsError(proxiesErr)
		ch.Failure, ch.Reason = model.ConnectivityError, e.Message
		return sitePlan{check: ch}, nil
	}
	tag, unselected := expandProbeTag(proxies, d.ExitTag)
	if unselected != "" {
		ch.UnselectedGroup = unselected
		return sitePlan{check: ch}, nil
	}
	return sitePlan{check: ch, tag: tag, probe: true}, nil
}

func (c *sitesChecker) measure(ctx context.Context, clash ports.Clash, tag, rawURL string, probe settings.Probe) (bool, int, model.ConnectivityFailure, string) {
	leg := newLeg("url", tag, rawURL, probe)
	if leg.skipped {
		return false, 0, leg.check.Failure, leg.check.Reason
	}
	c.s.noteKernelQueue(ctx, clash)
	var got model.NodeProbe
	var callErr error
	err := c.s.awaitEach(ctx, []jobKey{{kind: kindCheck, tag: tag, params: leg.params}}, leg.accept, tierInteractive, false,
		func(i int, p model.NodeProbe, e error) bool {
			got, callErr = p, e
			return true
		})
	switch {
	case err != nil:
		leg.skip(err)
	case callErr != nil:
		leg.skip(callErr)
	default:
		leg.apply(got)
	}
	return leg.check.OK, leg.check.DelayMs, leg.check.Failure, leg.check.Reason
}

func siteTarget(raw string) (SiteQuery, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Hostname() == "" {
		return SiteQuery{}, model.Errorf(model.CodeBadRequest, "常用网站的网址无效")
	}
	host := u.Hostname()
	if u.Scheme != "http" && u.Scheme != "https" {
		return SiteQuery{}, model.Errorf(model.CodeBadRequest, "常用网站的网址无效")
	}
	var port uint16
	if p := u.Port(); p != "" {
		n, convErr := strconv.Atoi(p)
		if convErr != nil || n < 1 || n > 65535 {
			return SiteQuery{}, model.Errorf(model.CodeBadRequest, "常用网站的网址无效")
		}
		port = uint16(n)
	} else if u.Scheme == "https" {
		port = 443
	} else {
		port = 80
	}
	t := SiteQuery{Port: port, Network: "tcp"}
	if ip, ipErr := netip.ParseAddr(host); ipErr == nil {
		t.IP = ip
	} else {
		t.Domain = strings.TrimSuffix(strings.ToLower(host), ".")
	}
	return t, nil
}

func siteExit(doc *settings.Document, d SiteChoice) (model.SiteExitKind, string, *model.SiteMark, bool) {
	if d.Reject || d.Exit.Kind == model.RefReject {
		name := d.ExitTag
		if name == "" {
			name = kconfig.TagReject
		}
		return model.SiteExitReject, name, &model.SiteMark{Kind: "reject"}, true
	}
	name := d.ExitTag
	switch d.Exit.Kind {
	case model.RefDirect:
		if name == "" {
			name = kconfig.TagDirect
		}
		return model.SiteExitDirect, name, &model.SiteMark{Kind: "direct"}, false
	case model.RefGroup:
		return model.SiteExitGroup, name, lineSiteMark(groupMark(doc, d.Exit.ID)), false
	case model.RefChain:
		return model.SiteExitChain, name, lineSiteMark(chainMark(doc, d.Exit.ID)), false
	default:
		return model.SiteExitNode, name, nil, false
	}
}

func lineSiteMark(m *model.LineMark) *model.SiteMark {
	if m == nil {
		return nil
	}
	color := m.Color
	return &model.SiteMark{Color: &color, Number: m.Number}
}

func groupMark(doc *settings.Document, id string) *model.LineMark {
	for i := range doc.Groups {
		if doc.Groups[i].ID == id {
			return doc.Groups[i].Mark
		}
	}
	return nil
}

func chainMark(doc *settings.Document, id string) *model.LineMark {
	for i := range doc.Chains {
		if doc.Chains[i].ID == id {
			return doc.Chains[i].Mark
		}
	}
	return nil
}

func expandProbeTag(proxies map[string]ports.ClashProxy, exitTag string) (string, string) {
	p, ok := proxies[exitTag]
	if !ok || !isKernelGroup(p) {
		return exitTag, ""
	}
	chain, unselected := exitChain(proxies, exitTag)
	if unselected != "" {
		return "", unselected
	}
	if len(chain) == 0 {
		return exitTag, ""
	}
	return chain[len(chain)-1], ""
}
