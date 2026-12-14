package outbound

import (
	"context"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"wayfinder/internal/apiregistry"
	"wayfinder/internal/model"
	"wayfinder/internal/noderate"
	"wayfinder/internal/ports"
)

// kernelTimeout 代理页查询与选择时等待内核管理接口的上限。
const kernelTimeout = 5 * time.Second

// kernelProxies 读内核管理接口的 /proxies;Clash 未接线、内核未运行或读取失败时返回原因。
func kernelProxies(ctx context.Context) (map[string]ports.ClashProxy, error) {
	clash, err := ports.Use[ports.Clash](ctx)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, kernelTimeout)
	defer cancel()
	px, err := clash.Proxies(ctx)
	if err != nil {
		slog.Debug("outbound: kernel proxies unavailable", "err", err)
		return nil, err
	}
	return px, nil
}

func getProxies(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	doc, err := loadDoc(ctx)
	if err != nil {
		return err
	}
	defs, err := currentNodes(ctx)
	if err != nil {
		return err
	}
	c := newCatalog(doc, defs)
	type shown struct {
		g        *model.Group
		ms       []member
		excluded int
	}
	var groups []shown
	names := nodeNames(defs)
	for i := range doc.Groups {
		g := &doc.Groups[i]
		if g.Hidden {
			continue
		}
		ms, excluded, err := c.groupMembers(g)
		if err != nil {
			return err
		}
		groups = append(groups, shown{g: g, ms: ms, excluded: excluded})
		names = append(names, tagsOf(ms)...)
	}
	kernel, kerr := kernelProxies(ctx)
	probes := latestProbes(ctx, names)
	view := model.ProxiesView{
		Groups:        make([]model.GroupView, 0, len(groups)),
		Nodes:         nodeViews(doc, defs, probes),
		KernelRunning: kerr == nil,
	}
	if kerr != nil {
		view.KernelError = apiregistry.AsError(kerr)
	}
	for _, s := range groups {
		view.Groups = append(view.Groups, c.groupView(s.g, s.ms, s.excluded, kernel, probes))
	}
	return apiregistry.OK(w, view)
}

// groupView 组的运行时视图。kernel 为 nil(内核不可达)时 Now 为空、无选中项。
func (c *catalog) groupView(g *model.Group, ms []member, excluded int, kernel map[string]ports.ClashProxy, probes map[string]model.NodeProbe) model.GroupView {
	gv := model.GroupView{
		ID:             g.ID,
		Name:           g.Name,
		Type:           g.Type,
		Members:        make([]model.GroupMemberView, 0, len(ms)),
		Probe:          effectiveProbe(g, c.doc.Probe),
		Total:          len(ms),
		ExcludedByRate: excluded,
	}
	if kp, ok := kernel[g.Name]; ok {
		gv.Now = kp.Now
		if g.Type == model.GroupFailover {
			if i := slices.Index(kp.All, kp.Now); i >= 0 {
				gv.ActiveLane = &i
			}
			gv.Now = kernel[kp.Now].Now
		}
	}
	for _, m := range ms {
		p := probeOf(probes, m.Tag)
		if alive(p.Status) {
			gv.Alive++
		}
		mv := model.GroupMemberView{
			Ref:      m.Ref,
			Name:     m.Tag,
			Type:     m.Type,
			Probe:    p,
			Selected: gv.Now != "" && m.Tag == gv.Now,
		}
		if m.Ref.Kind == model.RefNode {
			if ix, ok := c.nodeIx[m.Ref.ID]; ok {
				mv.Rate = noderate.RateForNode(c.doc, c.nodes[ix].Node)
			}
		}
		gv.Members = append(gv.Members, mv)
	}
	return gv
}

func errNotMember() *model.Error {
	return model.NewError(model.CodeBadRequest, "该成员不在组里")
}

// findMember 按引用找成员;直连 / 拒绝只比种类。
func findMember(ms []member, want model.MemberRef) (member, bool) {
	if want.Kind == model.RefDirect || want.Kind == model.RefReject {
		want.ID = ""
	}
	i := slices.IndexFunc(ms, func(m member) bool { return m.Ref == want })
	if i < 0 {
		return member{}, false
	}
	return ms[i], true
}

func selectMember(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	id := r.PathValue("id")
	var req model.SelectRequest
	if err := apiregistry.DecodeJSON(r, &req); err != nil {
		return err
	}
	doc, err := loadDoc(ctx)
	if err != nil {
		return err
	}
	i := groupIndex(doc, id)
	if i < 0 {
		return errGroupNotFound()
	}
	g := &doc.Groups[i]
	if g.Type == model.GroupURLTest {
		return model.NewError(model.CodeConflict, "自动择优组由内核按测速结果选择，不能手动指定")
	}
	defs, err := currentNodes(ctx)
	if err != nil {
		return err
	}
	c := newCatalog(doc, defs)
	selector, tag, err := c.selectTarget(g, req.Member)
	if err != nil {
		return err
	}
	clash, err := ports.Use[ports.Clash](ctx)
	if err != nil {
		return err
	}
	kctx, cancel := context.WithTimeout(ctx, kernelTimeout)
	defer cancel()
	if g.Type == model.GroupFailover {
		if selector, err = c.pickLane(kctx, clash, g, req.Member); err != nil {
			return err
		}
	}
	if err := clash.Select(kctx, selector, tag); err != nil {
		return err
	}
	ms, excluded, err := c.groupMembers(g)
	if err != nil {
		return err
	}
	kernel, _ := kernelProxies(ctx)
	return apiregistry.OK(w, c.groupView(g, ms, excluded, kernel, latestProbes(ctx, tagsOf(ms))))
}

// selectTarget 校验能否手动选择 want,返回要操作的 selector 标签(故障转移组为空,由 pickLane 决定)与成员标签。
func (c *catalog) selectTarget(g *model.Group, want model.MemberRef) (string, string, error) {
	switch g.Type {
	case model.GroupSelector:
		ms, _, err := c.members(g.Name, g.Members)
		if err != nil {
			return "", "", err
		}
		m, ok := findMember(ms, want)
		if !ok {
			return "", "", errNotMember()
		}
		return g.Name, m.Tag, nil
	case model.GroupFailover:
		var tag string
		manual := false
		for _, lane := range g.Lanes {
			ms, _, err := c.members(g.Name, lane.Members)
			if err != nil {
				return "", "", err
			}
			if m, ok := findMember(ms, want); ok {
				tag = m.Tag
				manual = manual || lane.Mode == model.LaneManual
			}
		}
		switch {
		case tag == "":
			return "", "", errNotMember()
		case !manual:
			return "", "", model.NewError(model.CodeConflict, "该成员只在自动页签里，自动页签由内核按测速结果选择，不能手动指定")
		}
		return "", tag, nil
	default:
		return "", "", model.NewError(model.CodeConflict, "该节点组不能手动选择")
	}
}

// pickLane 故障转移组:在包含 want 的手动页签里选一个页签外壳,优先当前生效的页签。
func (c *catalog) pickLane(ctx context.Context, clash ports.Clash, g *model.Group, want model.MemberRef) (string, error) {
	px, err := clash.Proxies(ctx)
	if err != nil {
		return "", err
	}
	active := -1
	if kp, ok := px[g.Name]; ok {
		active = slices.Index(kp.All, kp.Now)
	}
	shells := c.shells[g.ID]
	pick := -1
	for i, lane := range g.Lanes {
		if lane.Mode != model.LaneManual {
			continue
		}
		ms, _, err := c.members(g.Name, lane.Members)
		if err != nil {
			return "", err
		}
		if _, ok := findMember(ms, want); !ok {
			continue
		}
		if pick < 0 || i == active {
			pick = i
		}
	}
	return shells[pick], nil
}
