package diagnose

import (
	"context"
	"errors"
	"net/netip"
	"time"

	"wayfinder/internal/model"
	"wayfinder/internal/routing"
)

// lookup 规则页推算:按域名 / IP / 关键字算出 DNS → 入口 → 规则 → 出口。不发起真实连接,
// 唯一的例外是:目标是域名、推算为直连 DNS 且内核在跑时,为了给出入口判定做一次真实的直连 DNS 查询拿到地址。
// src 为请求里的来源终端:给了才按终端策略推算(命中的终端策略覆盖目标分流,按 MAC 放行的终端在入口旁路),
// 为空时只按目标分流推算。推算函数的错误原样返回;只有入口推算因为拿不到地址而回的 bad_request 例外(见 needsAddress)。
func (s *service) lookup(ctx context.Context, rawQuery string, src *model.RuleLookupSource) (model.RouteTrace, error) {
	q, err := parseLookupQuery(rawQuery)
	if err != nil {
		return model.RouteTrace{}, err
	}
	if err := applySource(&q.target, src); err != nil {
		return model.RouteTrace{}, err
	}
	snap, err := s.snapshot(ctx)
	if err != nil {
		return model.RouteTrace{}, err
	}
	trace := model.RouteTrace{Target: q.display}
	var ns notes
	if !snap.up {
		ns.add(model.NoteKernelStopped, nil)
	}
	if snap.fallback != nil {
		ns.add(NoteKernelFallback, map[string]string{"reason": snap.fallback.Message})
	}
	t := q.target

	dnsStep := model.DNSStep{Resolver: model.ResolverNone}
	if t.Domain != "" {
		if dnsStep, err = s.predictDNS(ctx, snap.in, t); err != nil {
			return model.RouteTrace{}, err
		}
		switch {
		case dnsStep.Resolver == model.ResolverDirect && snap.up:
			t.IP = s.queryForLookup(ctx, snap, t.Domain, &dnsStep, &ns)
		case dnsStep.Resolver == model.ResolverRewrite:
			// DNS 改写的地址就在设置里,不必查询;入口按其中第一个地址判定。
			if addrs := answerAddrs(dnsStep.Answers); len(addrs) > 0 {
				t.IP = addrs[0]
			}
		}
	}
	trace.DNS = &dnsStep

	entry, err := s.predictEntry(ctx, snap.in, t, dnsStep)
	switch {
	case err == nil:
		trace.Entry = &entry
	case needsAddress(err, t, dnsStep):
		ns.add(NoteEntryNeedsAddress, nil)
	default:
		return model.RouteTrace{}, err
	}
	if trace.Entry != nil && entry.Decision == model.EntryBypass {
		// 入口旁路:不进内核,规则不参与,直接出去。
		exit := directExit()
		trace.Exit = &exit
		trace.Notes = ns
		return trace, nil
	}
	if t.IP.IsValid() && inRanges(t.IP, fakeIPRanges(snap.doc)) {
		// 内核按 FakeIP 地址对应的域名分流,推算不知道是哪个域名:按地址推出的规则会是错的,不给。
		ns.add(NoteFakeIPAddress, nil)
		trace.Notes = ns
		return trace, nil
	}

	dec, err := s.explain(ctx, snap.in, t)
	if err != nil {
		return model.RouteTrace{}, err
	}
	trace.Rule = ruleStep(dec)
	if hijacksDNS(dec) {
		// 查询由内核的 DNS 回答,不经出站。
		ns.add(NoteDNSHijacked, nil)
		trace.Notes = ns
		return trace, nil
	}
	exit := decisionExit(dec)
	if exit.Chain, err = chainOf(ctx, snap, decisionTag(dec), &ns); err != nil {
		return model.RouteTrace{}, err
	}
	trace.Exit = &exit
	trace.Notes = ns
	return trace, nil
}

// queryForLookup 经内核的 DNS 路由(Clash.DNSQuery)做一次真实查询:应答写进 DNS 一步,拿到应答时加 dns_queried,
// 返回第一个地址(没有时为零值)。查询失败如实记在 DNS 一步里,不中断推算;
// 查询时发现内核已经停了,与内核不在跑时一样不查询,加 kernel_stopped。
func (s *service) queryForLookup(ctx context.Context, snap *snapshot, domain string, step *model.DNSStep, ns *notes) netip.Addr {
	qctx, cancel := context.WithTimeout(ctx, s.dnsTimeout)
	defer cancel()
	start := time.Now()
	res, err := clashResolve(qctx, snap.clash, domain, snap.doc.DNS.Strategy)
	if err != nil && kernelDown(err) {
		ns.add(model.NoteKernelStopped, nil)
		return netip.Addr{}
	}
	if err == nil { // 拿到了应答(可能没有地址);查询失败时 DNS 一步只有 Error,没有来自这次查询的应答
		ns.add(NoteDNSQueried, nil)
	}
	step.Answers = res.answers
	step.DurationMs = int(time.Since(start).Milliseconds())
	switch {
	case err != nil:
		step.Error = asModelError(err)
	case len(res.addrs) == 0:
		step.Error = noAddrError(domain, res)
	default:
		return res.addrs[0]
	}
	return netip.Addr{}
}

// needsAddress 报告入口推算的错误是不是「入口判定需要目标地址」:推算对象没有地址、DNS 也不是 FakeIP 时,
// tproxy.PredictEntry 按约定回 bad_request(入口集合按地址判定)。这不是请求本身的错,推算照常给出规则与出口。
// 设置本身的错误(同样是 bad_request)随后由 routing.Explain 原样报出。
func needsAddress(err error, t routing.Target, dnsStep model.DNSStep) bool {
	var me *model.Error
	return errors.As(err, &me) && me.Code == model.CodeBadRequest &&
		!t.IP.IsValid() && dnsStep.Resolver != model.ResolverFakeIP
}

// asModelError 把任意错误转成 *model.Error(已经是的原样返回)。
func asModelError(err error) *model.Error {
	var e *model.Error
	if errors.As(err, &e) {
		return e
	}
	return model.Errorf(model.CodeInternal, "%s", err.Error())
}
