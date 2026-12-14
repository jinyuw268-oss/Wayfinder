package diagnose

import (
	"context"
	"net"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"time"

	"wayfinder/internal/kconfig"
	"wayfinder/internal/model"
	"wayfinder/internal/ports"
	"wayfinder/internal/routing"
)

// diagnose 真实路由诊断入口:校验请求、按方式分派、计时。整个诊断受 s.timeout 限制。
func (s *service) diagnose(ctx context.Context, req model.DiagnoseRequest) (model.RouteDiagnosis, error) {
	if err := validateMode(req.Mode); err != nil {
		return model.RouteDiagnosis{}, err
	}
	method, err := normalizeMethod(string(req.Method))
	if err != nil {
		return model.RouteDiagnosis{}, err
	}
	at, err := parseDiagnoseTarget(req.Target)
	if err != nil {
		return model.RouteDiagnosis{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()

	started := time.Now()
	var (
		trace  model.RouteTrace
		client *model.VirtualClient
	)
	switch req.Mode {
	case model.DiagnoseSelf:
		trace, err = s.diagnoseSelf(ctx, method, at)
	case model.DiagnoseKernel:
		trace, err = s.diagnoseKernel(ctx, method, at)
	case model.DiagnoseVirtualClient:
		trace, client, err = s.virtualClient(ctx, method, at)
	}
	if err != nil {
		return model.RouteDiagnosis{}, err
	}
	return model.RouteDiagnosis{
		Mode:       req.Mode,
		Trace:      trace,
		Client:     client,
		StartedAt:  started.UTC(),
		DurationMs: int(time.Since(started).Milliseconds()),
	}, nil
}

// diagnoseSelf 面板自测:向本机 LAN DNS 查询,从本机发起访问。
func (s *service) diagnoseSelf(ctx context.Context, method string, at accessTarget) (model.RouteTrace, error) {
	snap, err := s.snapshot(ctx)
	if err != nil {
		return model.RouteTrace{}, err
	}
	d := &net.Dialer{}
	strategy := snap.doc.DNS.Strategy
	return s.probe(ctx, snap, method, at, liveProbe{
		query: func(ctx context.Context, name string) (dnsResult, error) {
			return queryDirect(ctx, d.DialContext, s.selfDNS, name, strategy)
		},
		server: s.selfDNS,
		access: httpAccess{dial: d.DialContext},
	})
}

// diagnoseKernel 内核诊断:经内核的回环混合入站以 HTTP 代理方式访问,DNS 由内核完成,一律进内核。
// DNS 一步经 Clash.DNSQuery 补充,没有地址也照常访问。
func (s *service) diagnoseKernel(ctx context.Context, method string, at accessTarget) (model.RouteTrace, error) {
	snap, err := s.snapshot(ctx)
	if err != nil {
		return model.RouteTrace{}, err
	}
	if !snap.up {
		return model.RouteTrace{}, snap.downErr
	}
	port := snap.doc.Kernel.LocalInboundPort
	if port <= 0 {
		return model.RouteTrace{}, model.NewError(model.CodeNotSupported,
			"内核诊断需要内核的回环混合入站（设置 → 内核 → 回环入站端口），当前未开启")
	}
	d := &net.Dialer{}
	strategy := snap.doc.DNS.Strategy
	return s.probe(ctx, snap, method, at, liveProbe{
		query: func(ctx context.Context, name string) (dnsResult, error) {
			return clashResolve(ctx, snap.clash, name, strategy)
		},
		access: httpAccess{
			dial:  d.DialContext,
			proxy: &url.URL{Scheme: "http", Host: net.JoinHostPort("127.0.0.1", strconv.Itoa(port))},
		},
		viaKernel: true,
	})
}

// dnsQuerier 查询一个域名的地址记录;问谁、查哪些记录类型由构造方决定。
type dnsQuerier func(ctx context.Context, name string) (dnsResult, error)

// liveProbe 三种诊断方式的差别:DNS 一步怎么查、访问怎么发起。
type liveProbe struct {
	query dnsQuerier
	// server 查询对象(如 "127.0.0.1:53");内核不在跑时作为 system 的回答者写进 DNS 一步。
	server string
	// access 访问的拨号方式;按域名直接访问时由 DNS 一步的地址填 addrs。
	access httpAccess
	// viaKernel 经内核回环入站访问(内核诊断):一律进内核、看不到入口,DNS 一步没有地址也照常访问。
	viaKernel bool
	// sourceIP / sourceMAC 内核看到的来源终端(模拟终端的租约地址与 MAC);sourceIP 为零值时取这次访问的本地地址。
	sourceIP  netip.Addr
	sourceMAC string
}

// probe 一次真实探测:DNS 一步 → 访问并观察内核连接表 → 按观察结果组装入口、规则与出口(见 assemble)。
// 按域名直接访问时只拨 DNS 一步给出的地址;没拿到地址时真实终端也访问不了,结果停在 DNS 一步。
func (s *service) probe(ctx context.Context, snap *snapshot, method string, at accessTarget, p liveProbe) (model.RouteTrace, error) {
	trace := model.RouteTrace{Target: at.url.String()}
	var ns notes
	if p.viaKernel {
		ns.add(model.NoteKernelModeNoEntry, nil)
	}
	if !snap.up {
		ns.add(model.NoteKernelStopped, nil)
	}
	t := at.routingTarget()
	dnsStep := model.DNSStep{Resolver: model.ResolverNone}
	var addrs []netip.Addr
	if t.Domain != "" {
		var err error
		if dnsStep, addrs, err = s.liveDNS(ctx, snap, t, p, &ns); err != nil {
			return model.RouteTrace{}, err
		}
	}
	trace.DNS = &dnsStep
	direct := t.Domain != "" && !p.viaKernel
	if direct {
		if len(addrs) == 0 {
			trace.Notes = ns
			return trace, nil
		}
		p.access.addrs = addrs
	}

	var clash ports.Clash
	if snap.up {
		clash = snap.clash
	}
	obs, err := watchAccess(ctx, clash, p.access, method, at, s.pollInterval, s.accessTimeout)
	if err != nil {
		return model.RouteTrace{}, err
	}
	if direct && dnsStep.Resolver != model.ResolverFakeIP {
		// 内核看到的目标是终端实际连接的地址(加嗅探到的域名);FakeIP 地址内核会换回域名,不填。
		t.IP = addrs[0]
		if obs.remote.IsValid() {
			t.IP = obs.remote.Addr()
		}
	}
	// 终端策略按来源匹配:来源就是这次连接的源地址(内核诊断为回环入站的 127.0.0.1),模拟终端另有 MAC。
	t.SourceIP, t.SourceMAC = p.sourceIP, p.sourceMAC
	if !t.SourceIP.IsValid() {
		t.SourceIP = obs.local.Addr()
	}
	if err := s.assemble(ctx, &trace, snap, t, obs, p.viaKernel, &ns); err != nil {
		return model.RouteTrace{}, err
	}
	attachAccess(trace.Exit, obs.access)
	trace.Notes = ns
	return trace, nil
}

// liveDNS DNS 一步:真实查询域名并判定由谁回答,返回 DNS 一步与应答里的地址(按查询顺序)。
// 查询失败或没有地址记在 DNS 一步里;只有推算出错时返回错误。判定:应答落在 FakeIP 段 → fakeip;
// 内核不在跑 → system(回答者为查询对象);否则看内核 DNS 日志:命中缓存 → cache,向上游查询 → 推算的
// direct / proxy;等不到日志 → 推算值并加 log_stream_timeout;查询失败 → 推算值。
func (s *service) liveDNS(ctx context.Context, snap *snapshot, t routing.Target, p liveProbe, ns *notes) (model.DNSStep, []netip.Addr, error) {
	var (
		pred   model.DNSStep
		hunter *dnsLogHunter
	)
	if snap.up {
		var err error
		if pred, err = s.predictDNS(ctx, snap.in, t); err != nil {
			return model.DNSStep{}, nil, err
		}
		hunter = startLogHunter(ctx, snap.clash, t.Domain, s.logSettle)
		defer hunter.stop()
	}

	qctx, cancel := context.WithTimeout(ctx, s.dnsTimeout)
	start := time.Now()
	res, err := p.query(qctx, t.Domain)
	cancel()
	step := model.DNSStep{Answers: res.answers, DurationMs: int(time.Since(start).Milliseconds())}
	switch {
	case err != nil:
		step.Error = asModelError(err)
	case len(res.addrs) == 0:
		step.Error = noAddrError(t.Domain, res)
	}

	ranges := fakeIPRanges(snap.doc)
	switch {
	case slices.ContainsFunc(res.addrs, func(a netip.Addr) bool { return inRanges(a, ranges) }):
		step.Resolver, step.Server = model.ResolverFakeIP, kconfig.TagDNSFakeIP
	case !snap.up:
		step.Resolver, step.Server = model.ResolverSystem, p.server
	case err != nil:
		step.Resolver, step.Server = pred.Resolver, pred.Server
	case pred.Resolver == model.ResolverRewrite:
		// DNS 改写由内核按设置直接回答,不向上游查询,日志里没有查询记录可等。应答里的地址都在改写的地址之中才算
		// 改写回答的;对不上时是别处回答的(如 dnsmasq 缓存里的旧应答),记为路由器 DNS。
		if addrsWithin(res.addrs, answerAddrs(pred.Answers)) {
			step.Resolver = model.ResolverRewrite
		} else {
			step.Resolver, step.Server = model.ResolverSystem, p.server
		}
	default:
		switch outcome, params := hunter.wait(ctx, s.logWait); outcome {
		case logCacheHit:
			step.Resolver = model.ResolverCache
		case logExchanged:
			step.Resolver, step.Server = pred.Resolver, pred.Server
		default:
			step.Resolver, step.Server = pred.Resolver, pred.Server
			ns.add(model.NoteLogStreamTimeout, params)
		}
	}
	return step, res.addrs, nil
}

// addrsWithin 报告 got 里的地址是否都在 want 里(got 为空时为真)。
func addrsWithin(got, want []netip.Addr) bool {
	for _, a := range got {
		if !slices.Contains(want, a) {
			return false
		}
	}
	return true
}

// routingTarget 把访问目标换成分流推算对象(域名目标还没有地址)。
func (at accessTarget) routingTarget() routing.Target {
	return routing.Target{Domain: at.domain, IP: at.ip, Port: at.port, Network: "tcp"}
}
