package probe

import (
	"context"
	"log/slog"
	"strings"

	"wayfinder/internal/kconfig"
	"wayfinder/internal/model"
	"wayfinder/internal/ports"
	"wayfinder/internal/settings"
)

// target 一个要测的内核标签与它的有效参数。
type target struct {
	tag    string
	params params
	accept statusSet
}

func newTarget(tag string, p params) (target, error) {
	accept, err := checkParams(p)
	if err != nil {
		return target{}, err
	}
	return target{tag: tag, params: p, accept: accept}, nil
}

// Submit 异步受理测速:校验、确认内核在运行、把目标换算成内核标签后排队,立即返回涉及的对象 id。
func (s *scheduler) Submit(ctx context.Context, req model.ProbeRequest) (model.ProbeAccepted, error) {
	t, err := checkRequest(req)
	if err != nil {
		return model.ProbeAccepted{}, err
	}
	clash, doc, err := s.prepare(ctx)
	if err != nil {
		return model.ProbeAccepted{}, err
	}
	targets, ids, err := s.resolve(ctx, doc, clash, req)
	if err != nil {
		return model.ProbeAccepted{}, err
	}
	b, err := s.enqueueBatch(targets, ids, t, false)
	if err != nil {
		return model.ProbeAccepted{}, err
	}
	return model.ProbeAccepted{Started: b.started()}, nil
}

// Probe 同步测一个节点或一条链,按 req.Priority 排队(空则 interactive),等到结果或 ctx 结束。
func (s *scheduler) Probe(ctx context.Context, req model.ProbeRequest) (model.NodeProbe, error) {
	if req.Scope != model.ProbeNode && req.Scope != model.ProbeChain {
		return model.NodeProbe{}, model.Errorf(model.CodeBadRequest, "同步测速只支持 node 与 chain，收到 %q", req.Scope)
	}
	t, err := checkRequest(req)
	if err != nil {
		return model.NodeProbe{}, err
	}
	clash, doc, err := s.prepare(ctx)
	if err != nil {
		return model.NodeProbe{}, err
	}
	targets, _, err := s.resolve(ctx, doc, clash, req)
	if err != nil {
		return model.NodeProbe{}, err
	}
	tg := targets[0]
	return s.await(ctx, jobKey{kind: kindNode, tag: tg.tag, params: tg.params}, tg.accept, t, true)
}

// prepare 先确认内核在运行,再读当前设置。
func (s *scheduler) prepare(ctx context.Context) (ports.Clash, *settings.Document, error) {
	clash, err := s.kernelReady(ctx)
	if err != nil {
		return nil, nil, err
	}
	doc, err := s.loadDoc(ctx)
	if err != nil {
		return nil, nil, err
	}
	return clash, doc, nil
}

// kernelReady 确认内核在运行并取内核管理接口客户端,顺带按需重读内核的测速队列信息(noteKernelQueue)。
func (s *scheduler) kernelReady(ctx context.Context) (ports.Clash, error) {
	kc, err := ports.Lookup[ports.KernelController](s.hub)
	if err != nil {
		return nil, err
	}
	st, err := kc.Status(ctx)
	if err != nil {
		return nil, err
	}
	if st.State != model.KernelRunning {
		return nil, model.NewError(model.CodeUnavailable, "内核未运行")
	}
	clash, err := ports.Lookup[ports.Clash](s.hub)
	if err != nil {
		return nil, err
	}
	s.noteKernelQueue(ctx, clash)
	return clash, nil
}

func (s *scheduler) nodes(ctx context.Context) ([]ports.NodeDefinition, error) {
	ns, err := ports.Lookup[ports.NodeSource](s.hub)
	if err != nil {
		return nil, err
	}
	return ns.Nodes(ctx)
}

// resolve 把请求的目标换算成内核标签与有效参数(请求里的字段 > 组的测速参数 > 全局设置),
// 同时给出标签 → 对象 id 的对照(节点 id 经 NodeSource,链 / 组 id 经设置)。
func (s *scheduler) resolve(ctx context.Context, doc *settings.Document, clash ports.Clash, req model.ProbeRequest) ([]target, map[string]string, error) {
	global := doc.Probe
	if req.Scope == model.ProbeChain {
		for _, c := range doc.Chains {
			if c.ID != req.Target {
				continue
			}
			if !c.Enabled {
				return nil, nil, model.Errorf(model.CodeConflict, "链式代理「%s」未启用", c.Name)
			}
			tg, err := newTarget(c.Name, mergeParams(global, nil, req))
			if err != nil {
				return nil, nil, err
			}
			return []target{tg}, map[string]string{c.Name: c.ID}, nil
		}
		return nil, nil, model.Errorf(model.CodeNotFound, "链式代理不存在：%s", req.Target)
	}

	nodes, err := s.nodes(ctx)
	if err != nil {
		return nil, nil, err
	}
	if req.Scope == model.ProbeNode {
		for _, n := range nodes {
			if n.Node.ID != req.Target {
				continue
			}
			tg, err := newTarget(n.Node.Name, mergeParams(global, nil, req))
			if err != nil {
				return nil, nil, err
			}
			return []target{tg}, map[string]string{n.Node.Name: n.Node.ID}, nil
		}
		return nil, nil, model.Errorf(model.CodeNotFound, "节点不存在：%s", req.Target)
	}

	var group *model.Group
	if req.Scope == model.ProbeGroup {
		for i := range doc.Groups {
			if doc.Groups[i].ID == req.Target {
				group = &doc.Groups[i]
			}
		}
		if group == nil {
			return nil, nil, model.Errorf(model.CodeNotFound, "节点组不存在：%s", req.Target)
		}
	}
	proxies, err := clash.Proxies(ctx)
	if err != nil {
		return nil, nil, err
	}
	e := newExpansion(doc, proxies)
	if group != nil {
		if _, ok := proxies[group.Name]; !ok {
			return nil, nil, model.Errorf(model.CodeConflict, "节点组「%s」不在运行中的内核里，请先部署", group.Name)
		}
		if err := e.addGroup(*group, global, req); err != nil {
			return nil, nil, err
		}
	} else {
		for _, g := range doc.Groups {
			if _, ok := proxies[g.Name]; !ok {
				slog.Default().Info("group not in the running kernel; skipped in this round", "group", g.Name)
				continue
			}
			if err := e.addGroup(g, global, req); err != nil {
				slog.Default().Warn("group skipped in this round: invalid probe parameters", "group", g.Name, "reason", asMessage(err))
			}
		}
		p := mergeParams(global, nil, req)
		accept, err := checkParams(p)
		if err != nil {
			return nil, nil, err
		}
		for _, n := range nodes {
			e.add(n.Node.Name, p, accept)
		}
	}
	return e.targets, idIndex(doc, nodes), nil
}

// idIndex 标签 → 对象 id(显示名同时是内核标签,全局唯一)。
func idIndex(doc *settings.Document, nodes []ports.NodeDefinition) map[string]string {
	ids := map[string]string{}
	for _, g := range doc.Groups {
		ids[g.Name] = g.ID
	}
	for _, c := range doc.Chains {
		ids[c.Name] = c.ID
	}
	for _, n := range nodes {
		ids[n.Node.Name] = n.Node.ID
	}
	return ids
}

// expansion 把组展开成要测的标签,全体按标签去重(先加入的参数为准)。
type expansion struct {
	proxies    map[string]ports.ClashProxy
	userGroups map[string]bool
	targets    []target
	covered    map[string]bool
}

func newExpansion(doc *settings.Document, proxies map[string]ports.ClashProxy) *expansion {
	e := &expansion{proxies: proxies, userGroups: map[string]bool{}, covered: map[string]bool{}}
	for _, g := range doc.Groups {
		e.userGroups[g.Name] = true
	}
	return e
}

// addGroup 以运行中内核里该组的成员为准展开:成员是设置里的用户组时整体测一次(测它当前选中的出口);
// 是组内部的子组时递归展开(防环);跳过直连 / 拒绝类成员。组里的全部项都用该组的有效参数。
func (e *expansion) addGroup(g model.Group, global settings.Probe, req model.ProbeRequest) error {
	p := mergeParams(global, &g.Probe, req)
	accept, err := checkParams(p)
	if err != nil {
		return model.Errorf(model.CodeBadRequest, "节点组「%s」的测速参数不合法：%s", g.Name, asMessage(err))
	}
	e.walk(g.Name, p, accept, map[string]bool{g.Name: true})
	return nil
}

// walk 展开一个组;visited 记着本次展开已经走过的组(含最外层的组),再遇到时跳过以防环。
func (e *expansion) walk(group string, p params, accept statusSet, visited map[string]bool) {
	for _, m := range e.proxies[group].All {
		if visited[m] || skipMember(m, e.proxies) {
			continue
		}
		if mp, ok := e.proxies[m]; ok && isKernelGroup(mp) && !e.userGroups[m] {
			visited[m] = true
			e.walk(m, p, accept, visited)
			continue
		}
		e.add(m, p, accept)
	}
}

func (e *expansion) add(tag string, p params, accept statusSet) {
	if e.covered[tag] {
		return
	}
	e.covered[tag] = true
	e.targets = append(e.targets, target{tag: tag, params: p, accept: accept})
}

// isKernelGroup 报告内核里的一项是不是组(带成员列表,或类型是选择 / 自动择优组)。
func isKernelGroup(p ports.ClashProxy) bool {
	return len(p.All) > 0 || strings.EqualFold(p.Type, "Selector") || strings.EqualFold(p.Type, "URLTest")
}

// skipMember 直连 / 拒绝类成员不测:内核类型 Direct、Block、Reject、DNS,或保留标签 direct / reject。
func skipMember(tag string, proxies map[string]ports.ClashProxy) bool {
	switch strings.ToLower(tag) {
	case kconfig.TagDirect, kconfig.TagReject:
		return true
	}
	if p, ok := proxies[tag]; ok {
		for _, t := range []string{"Direct", "Block", "Reject", "DNS"} {
			if strings.EqualFold(p.Type, t) {
				return true
			}
		}
	}
	return false
}

func asMessage(err error) string {
	if e, ok := err.(*model.Error); ok {
		return e.Message
	}
	return err.Error()
}
