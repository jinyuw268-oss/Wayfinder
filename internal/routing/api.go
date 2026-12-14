package routing

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"time"

	"wayfinder/internal/apiregistry"
	"wayfinder/internal/kconfig"
	"wayfinder/internal/model"
	"wayfinder/internal/ports"
	"wayfinder/internal/settings"
)

// save 在 Store.Update 里执行 fn(fn 返回下发范围);确有写入(Revision 变了)时在后台下发。
func save(ctx context.Context, reason string, fn func(doc *settings.Document) (ports.ApplyScope, error)) (*settings.Document, error) {
	var before int64
	var scope ports.ApplyScope
	doc, err := updateDoc(ctx, func(d *settings.Document) error {
		before = d.Revision
		var err error
		scope, err = fn(d)
		return err
	})
	if err != nil {
		return nil, err
	}
	if doc.Revision != before {
		applyAsync(ctx, scope, reason)
	}
	return doc, nil
}

// checkBodyID 请求体里的 id 要么不填,要么与路径里的一致。
func checkBodyID(body, path string) error {
	if body != "" && body != path {
		return badField("id", "与路径里的 id 不一致")
	}
	return nil
}

// ---- 目标分流 -----------------------------------------------------------------

func handleRoutingGet(w http.ResponseWriter, r *http.Request) error {
	doc, err := loadDoc(r.Context())
	if err != nil {
		return err
	}
	return apiregistry.OK(w, doc.Routing)
}

func handleRoutingPut(w http.ResponseWriter, r *http.Request) error {
	var body settings.Routing
	if err := apiregistry.DecodeJSON(r, &body); err != nil {
		return err
	}
	refs := []model.MemberRef{body.Fallback}
	for _, e := range body.Entries {
		refs = append(refs, e.Exit)
	}
	nodes, err := nodesFor(r.Context(), refs...)
	if err != nil {
		return err
	}
	doc, err := save(r.Context(), "routing saved", func(doc *settings.Document) (ports.ApplyScope, error) {
		c := refChecker{doc: doc, nodes: nodes}
		if err := c.routing(&body, doc.Routing); err != nil {
			return "", err
		}
		doc.Routing = body
		return ports.ApplyFull, nil
	})
	if err != nil {
		return err
	}
	return apiregistry.OK(w, doc.Routing)
}

func handleRoutingEntryPatch(w http.ResponseWriter, r *http.Request) error {
	id := r.PathValue("id")
	var p model.RoutingEntryPatch
	if err := apiregistry.DecodeJSON(r, &p); err != nil {
		return err
	}
	var refs []model.MemberRef
	if p.Exit != nil {
		refs = append(refs, *p.Exit)
	}
	nodes, err := nodesFor(r.Context(), refs...)
	if err != nil {
		return err
	}
	var out model.RoutingEntry
	_, err = save(r.Context(), "routing entry changed", func(doc *settings.Document) (ports.ApplyScope, error) {
		i := slices.IndexFunc(doc.Routing.Entries, func(e model.RoutingEntry) bool { return e.ID == id })
		if i < 0 {
			return "", notFound("分流条目", id)
		}
		e := &doc.Routing.Entries[i]
		if p.Exit != nil {
			c := refChecker{doc: doc, nodes: nodes}
			if err := c.exit("exit", *p.Exit); err != nil {
				return "", err
			}
			e.Exit = *p.Exit
		}
		if p.Enabled != nil {
			e.Enabled = *p.Enabled
		}
		out = *e
		return ports.ApplyFull, nil
	})
	if err != nil {
		return err
	}
	return apiregistry.OK(w, out)
}

func handleRoutingReset(w http.ResponseWriter, r *http.Request) error {
	doc, err := save(r.Context(), "routing reset", func(doc *settings.Document) (ports.ApplyScope, error) {
		settings.ApplyDefaults(doc, settings.SectionRouting)
		return ports.ApplyFull, nil
	})
	if err != nil {
		return err
	}
	return apiregistry.OK(w, doc.Routing)
}

// ---- 规则集 -------------------------------------------------------------------

func handleRuleSetsList(w http.ResponseWriter, r *http.Request) error {
	st, err := current()
	if err != nil {
		return err
	}
	doc, err := loadDoc(r.Context())
	if err != nil {
		return err
	}
	return apiregistry.OK(w, ruleSetInfos(doc, st.paths.RuleSetDir, st.failureSnapshot()))
}

// ruleSetsUpdateLimit 立即更新规则集的总时限:每个地址最多等 60 秒、每个规则集最多试 4 次,境外地址丢包时
// 一批要十几分钟;到期没下载完的记为超时、照常返回,还没有文件的由后台下载补上。测试里改短。
var ruleSetsUpdateLimit = 90 * time.Second

// handleRuleSetsUpdate 立即下载被启用条目引用的全部公共规则集,逐个汇报(总时限见 ruleSetsUpdateLimit)。
func handleRuleSetsUpdate(w http.ResponseWriter, r *http.Request) error {
	st, err := current()
	if err != nil {
		return err
	}
	doc, err := loadDoc(r.Context())
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(r.Context(), ruleSetsUpdateLimit)
	defer cancel()
	return apiregistry.OK(w, st.update(ctx, doc, referencedSets(doc), "rule sets updated").RuleSetUpdateResult)
}

// ---- 终端策略 -----------------------------------------------------------------

func terminalRefs(tp model.TerminalPolicy) []model.MemberRef {
	if tp.Exit == nil {
		return nil
	}
	return []model.MemberRef{*tp.Exit}
}

func handleTerminalsList(w http.ResponseWriter, r *http.Request) error {
	doc, err := loadDoc(r.Context())
	if err != nil {
		return err
	}
	return apiregistry.OK(w, doc.Terminals)
}

func handleTerminalsCreate(w http.ResponseWriter, r *http.Request) error {
	var tp model.TerminalPolicy
	if err := apiregistry.DecodeJSON(r, &tp); err != nil {
		return err
	}
	nodes, err := nodesFor(r.Context(), terminalRefs(tp)...)
	if err != nil {
		return err
	}
	_, err = save(r.Context(), "terminal policy added", func(doc *settings.Document) (ports.ApplyScope, error) {
		tp.ID = newID(func(id string) bool {
			return slices.ContainsFunc(doc.Terminals, func(x model.TerminalPolicy) bool { return x.ID == id })
		})
		c := refChecker{doc: doc, nodes: nodes}
		if err := c.terminal("", &tp); err != nil {
			return "", err
		}
		doc.Terminals = append(doc.Terminals, tp)
		return ports.ApplyFull, nil
	})
	if err != nil {
		return err
	}
	return apiregistry.Created(w, tp)
}

func handleTerminalsUpdate(w http.ResponseWriter, r *http.Request) error {
	id := r.PathValue("id")
	var tp model.TerminalPolicy
	if err := apiregistry.DecodeJSON(r, &tp); err != nil {
		return err
	}
	if err := checkBodyID(tp.ID, id); err != nil {
		return err
	}
	tp.ID = id
	nodes, err := nodesFor(r.Context(), terminalRefs(tp)...)
	if err != nil {
		return err
	}
	_, err = save(r.Context(), "terminal policy changed", func(doc *settings.Document) (ports.ApplyScope, error) {
		i := slices.IndexFunc(doc.Terminals, func(x model.TerminalPolicy) bool { return x.ID == id })
		if i < 0 {
			return "", notFound("终端策略", id)
		}
		c := refChecker{doc: doc, nodes: nodes}
		if err := c.terminal("", &tp); err != nil {
			return "", err
		}
		doc.Terminals[i] = tp
		return ports.ApplyFull, nil
	})
	if err != nil {
		return err
	}
	return apiregistry.OK(w, tp)
}

func handleTerminalsDelete(w http.ResponseWriter, r *http.Request) error {
	id := r.PathValue("id")
	_, err := save(r.Context(), "terminal policy deleted", func(doc *settings.Document) (ports.ApplyScope, error) {
		i := slices.IndexFunc(doc.Terminals, func(x model.TerminalPolicy) bool { return x.ID == id })
		if i < 0 {
			return "", notFound("终端策略", id)
		}
		doc.Terminals = slices.Delete(doc.Terminals, i, i+1)
		return ports.ApplyFull, nil
	})
	if err != nil {
		return err
	}
	return apiregistry.NoContent(w)
}

// handleTerminalsReorder 按 id 列表重排终端策略(数组顺序即优先级):须列出全部策略,每条一次。
func handleTerminalsReorder(w http.ResponseWriter, r *http.Request) error {
	var req model.OrderRequest
	if err := apiregistry.DecodeJSON(r, &req); err != nil {
		return err
	}
	_, err := save(r.Context(), "terminal policies reordered", func(doc *settings.Document) (ports.ApplyScope, error) {
		if len(req.IDs) != len(doc.Terminals) {
			return "", badField("ids", "须列出全部 %d 条终端策略，每条一次", len(doc.Terminals))
		}
		byID := make(map[string]model.TerminalPolicy, len(doc.Terminals))
		for _, tp := range doc.Terminals {
			byID[tp.ID] = tp
		}
		out := make([]model.TerminalPolicy, 0, len(req.IDs))
		seen := map[string]bool{}
		for i, id := range req.IDs {
			tp, ok := byID[id]
			switch {
			case !ok:
				return "", badField(fmt.Sprintf("ids[%d]", i), "终端策略不存在：%s", id)
			case seen[id]:
				return "", badField(fmt.Sprintf("ids[%d]", i), "重复：%s", id)
			}
			seen[id] = true
			out = append(out, tp)
		}
		doc.Terminals = out
		return ports.ApplyFull, nil
	})
	if err != nil {
		return err
	}
	return apiregistry.NoContent(w)
}

func handleLanClients(w http.ResponseWriter, r *http.Request) error {
	st, err := current()
	if err != nil {
		return err
	}
	doc, err := loadDoc(r.Context())
	if err != nil {
		return err
	}
	clients, err := lanClients(r.Context(), kconfig.NewInput(doc, nil, st.paths))
	if err != nil {
		return err
	}
	return apiregistry.OK(w, clients)
}

// ---- 链式代理 -----------------------------------------------------------------

func chainRef(id string) model.MemberRef { return model.MemberRef{Kind: model.RefChain, ID: id} }

// chainScope 链式代理变了的下发范围:只涉及出站时 ApplyOutbounds;改了名且被分流、终端策略、共享网络或 DNS 引用时,
// 这些部分里的标签也跟着变,要 ApplyFull。
func chainScope(doc *settings.Document, id string, renamed bool) ports.ApplyScope {
	if renamed {
		for _, ref := range referencesTo(doc, chainRef(id)) {
			if ref.Section != settings.SectionGroups && ref.Section != settings.SectionChains {
				return ports.ApplyFull
			}
		}
	}
	return ports.ApplyOutbounds
}

func handleChainsList(w http.ResponseWriter, r *http.Request) error {
	doc, err := loadDoc(r.Context())
	if err != nil {
		return err
	}
	return apiregistry.OK(w, doc.Chains)
}

// handleChainsCreate 新增链式代理。链名不得与节点重名,所以总要经节点来源核对。
func handleChainsCreate(w http.ResponseWriter, r *http.Request) error {
	var ch model.Chain
	if err := apiregistry.DecodeJSON(r, &ch); err != nil {
		return err
	}
	nodes, err := currentNodes(r.Context())
	if err != nil {
		return err
	}
	_, err = save(r.Context(), "chain added", func(doc *settings.Document) (ports.ApplyScope, error) {
		ch.ID = newID(func(id string) bool {
			return slices.ContainsFunc(doc.Chains, func(x model.Chain) bool { return x.ID == id })
		})
		ch.Mark = settings.NextLineMark(doc)
		doc.Chains = append(doc.Chains, ch)
		saved := &doc.Chains[len(doc.Chains)-1]
		c := refChecker{doc: doc, nodes: nodes}
		if err := c.chain("", saved); err != nil {
			return "", err
		}
		ch = *saved
		return ports.ApplyOutbounds, nil
	})
	if err != nil {
		return err
	}
	return apiregistry.Created(w, ch)
}

func handleChainsUpdate(w http.ResponseWriter, r *http.Request) error {
	id := r.PathValue("id")
	var ch model.Chain
	if err := apiregistry.DecodeJSON(r, &ch); err != nil {
		return err
	}
	if err := checkBodyID(ch.ID, id); err != nil {
		return err
	}
	ch.ID = id
	nodes, err := currentNodes(r.Context())
	if err != nil {
		return err
	}
	_, err = save(r.Context(), "chain changed", func(doc *settings.Document) (ports.ApplyScope, error) {
		i := slices.IndexFunc(doc.Chains, func(x model.Chain) bool { return x.ID == id })
		if i < 0 {
			return "", notFound("链式代理", id)
		}
		old := doc.Chains[i]
		oldName := old.Name
		mark, err := settings.MergeLineMark(doc, old.Mark, ch.Mark)
		if err != nil {
			return "", err
		}
		ch.Mark = mark
		doc.Chains[i] = ch
		c := refChecker{doc: doc, nodes: nodes}
		if err := c.chain("", &doc.Chains[i]); err != nil {
			return "", err
		}
		ch = doc.Chains[i]
		return chainScope(doc, id, ch.Name != oldName), nil
	})
	if err != nil {
		return err
	}
	return apiregistry.OK(w, ch)
}

// handleChainsDelete 删除链式代理;仍被引用时回 409,message 列出前几处引用方,detail 为 ReferencesDetail。
func handleChainsDelete(w http.ResponseWriter, r *http.Request) error {
	id := r.PathValue("id")
	_, err := save(r.Context(), "chain deleted", func(doc *settings.Document) (ports.ApplyScope, error) {
		i := slices.IndexFunc(doc.Chains, func(x model.Chain) bool { return x.ID == id })
		if i < 0 {
			return "", notFound("链式代理", id)
		}
		if refs := referencesTo(doc, chainRef(id)); len(refs) > 0 {
			return "", model.Errorf(model.CodeConflict, "链式代理「%s」仍被引用：%s；请先解除这些引用", doc.Chains[i].Name, summarizeReferrers(refs)).
				WithDetail(ReferencesDetail{References: refs})
		}
		doc.Chains = slices.Delete(doc.Chains, i, i+1)
		return ports.ApplyOutbounds, nil
	})
	if err != nil {
		return err
	}
	return apiregistry.NoContent(w)
}

// handleChainTest 经测速调度同步测一次这条链(交互优先级),原样返回结果。
func handleChainTest(w http.ResponseWriter, r *http.Request) error {
	id := r.PathValue("id")
	doc, err := loadDoc(r.Context())
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(doc.Chains, func(x model.Chain) bool { return x.ID == id }) {
		return notFound("链式代理", id)
	}
	pr, err := ports.Use[ports.Prober](r.Context())
	if err != nil {
		return err
	}
	res, err := pr.Probe(r.Context(), model.ProbeRequest{Scope: model.ProbeChain, Target: id, Priority: model.ProbeInteractive})
	if err != nil {
		return err
	}
	return apiregistry.OK(w, res)
}
