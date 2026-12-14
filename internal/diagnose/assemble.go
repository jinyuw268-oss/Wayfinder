package diagnose

import (
	"context"

	"wayfinder/internal/model"
	"wayfinder/internal/routing"
)

// assemble 按观察结果填入口、规则与出口,观察优先:
//   - 内核不在跑:透明代理入口随内核撤掉,入口旁路、直接出去(不调推算);
//   - 连接表里找到这次访问:进内核,规则与出口取内核原样(kernelPath);
//   - 拿到了应答而表里没有:入口旁路(进了内核的连接在访问结束前一直在表里),推算进内核时加 connection_not_observed;
//   - 访问失败且表里没有:分不清是内核关掉了连接(拒绝、出站失败)还是入口放行后失败,按推算给出,
//     推算进内核时加 connection_not_observed。
//
// 内核诊断一律进内核,只区分找没找到。推算的错误原样返回。
func (s *service) assemble(ctx context.Context, trace *model.RouteTrace, snap *snapshot, t routing.Target, obs observation, viaKernel bool, ns *notes) error {
	if !snap.up {
		bypassPath(trace, "")
		return nil
	}
	entry := &model.EntryStep{Decision: model.EntryKernel}
	var pred model.EntryStep
	if !viaKernel {
		var err error
		if pred, err = s.predictEntry(ctx, snap.in, t, *trace.DNS); err != nil {
			return err
		}
		entry = kernelEntry(pred, s.tproxyStatus(snap.doc))
	}
	dec, err := s.explain(ctx, snap.in, t)
	if err != nil {
		return err
	}
	switch {
	case obs.found:
		rule, exit := kernelPath(ctx, snap.in, obs.conn, dec, ns)
		trace.Entry, trace.Rule, trace.Exit = entry, &rule, &exit
		return nil
	case viaKernel, obs.access.err != nil && pred.Decision == model.EntryKernel:
		trace.Entry = entry
		return predictedPath(ctx, trace, snap, dec, ns)
	case pred.Decision == model.EntryKernel:
		bypassPath(trace, "")
		noteNotObserved(ns, dec)
	default:
		bypassPath(trace, pred.MatchedSet)
	}
	return nil
}

// kernelEntry 进内核的入口一步:推算也是进内核时取推算的方式与命中集合,否则取透明代理的生效方式。
func kernelEntry(pred model.EntryStep, st model.TransparentProxyStatus) *model.EntryStep {
	e := &model.EntryStep{Decision: model.EntryKernel}
	if st.Effective != model.TProxyOff {
		e.Via = st.Effective
	}
	if pred.Decision == model.EntryKernel {
		e.MatchedSet = pred.MatchedSet
		if pred.Via != "" {
			e.Via = pred.Via
		}
	}
	return e
}

// predictedPath 没观察到连接时按推算给出规则与出口(出口是组时按内核当前的选择展开),并加 connection_not_observed。
func predictedPath(ctx context.Context, trace *model.RouteTrace, snap *snapshot, dec routing.Decision, ns *notes) error {
	exit := decisionExit(dec)
	chain, err := chainOf(ctx, snap, decisionTag(dec), ns)
	if err != nil {
		return err
	}
	exit.Chain = chain
	trace.Rule, trace.Exit = ruleStep(dec), &exit
	noteNotObserved(ns, dec)
	return nil
}

// bypassPath 入口旁路:不进内核、规则不参与,直接出去。
func bypassPath(trace *model.RouteTrace, matchedSet string) {
	exit := directExit()
	trace.Entry = &model.EntryStep{Decision: model.EntryBypass, MatchedSet: matchedSet}
	trace.Rule, trace.Exit = nil, &exit
}

// noteNotObserved 推算进内核而连接表里没看到这次访问;参数为推算的规则与出口。
func noteNotObserved(ns *notes, dec routing.Decision) {
	ns.add(NoteConnectionNotObserved, map[string]string{"rule": dec.Rule, "exit": decisionTag(dec)})
}

// attachAccess 把真实访问的状态码、延迟、错误原样填进出口一步。
func attachAccess(exit *model.ExitStep, res accessResult) {
	if exit == nil {
		return
	}
	exit.HTTPStatus = res.status
	exit.DelayMs = int(res.delay.Milliseconds())
	exit.Error = res.err
}
