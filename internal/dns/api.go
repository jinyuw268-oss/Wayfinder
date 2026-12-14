package dns

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"wayfinder/internal/apiregistry"
	"wayfinder/internal/model"
	"wayfinder/internal/ports"
	"wayfinder/internal/settings"
)

// applyTimeout 后台下发的最长等待;下发本身由 ports.Applier(内核管理模块)合并与排队。
const applyTimeout = 10 * time.Minute

func loadDoc(ctx context.Context) (*settings.Document, error) {
	st, err := ports.Use[settings.Store](ctx)
	if err != nil {
		return nil, err
	}
	return st.Load(ctx)
}

func updateDoc(ctx context.Context, fn func(doc *settings.Document) error) (*settings.Document, error) {
	st, err := ports.Use[settings.Store](ctx)
	if err != nil {
		return nil, err
	}
	return st.Update(ctx, fn)
}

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

// applyAsync 保存成功后在后台下发:用只带 Hub 的独立 context,请求结束不影响下发;
// 失败只记日志(结果由 Applier 经 apply.done 事件通知前端),Applier 未就绪时记 debug。
func applyAsync(parent context.Context, scope ports.ApplyScope, reason string) {
	ctx := ports.WithHub(context.Background(), ports.HubFrom(parent))
	go func() {
		ctx, cancel := context.WithTimeout(ctx, applyTimeout)
		defer cancel()
		ap, err := ports.Use[ports.Applier](ctx)
		if err != nil {
			slog.Default().Debug("dns: applier not ready, apply skipped", "reason", reason, "err", err)
			return
		}
		if _, err := ap.Apply(ctx, ports.ApplyRequest{Scope: scope, Reason: reason}); err != nil {
			slog.Default().Warn("dns: apply failed", "reason", reason, "err", err)
		}
	}()
}

func currentNodes(ctx context.Context) ([]ports.NodeDefinition, error) {
	src, err := ports.Use[ports.NodeSource](ctx)
	if err != nil {
		return nil, err
	}
	return src.Nodes(ctx)
}

// handleDNSGet 读取 DNS 设置。
func handleDNSGet(w http.ResponseWriter, r *http.Request) error {
	doc, err := loadDoc(r.Context())
	if err != nil {
		return err
	}
	return apiregistry.OK(w, doc.DNS)
}

// handleDNSPut 整体保存 DNS 设置:校验后写入,成功即在后台 ApplyFull。
func handleDNSPut(w http.ResponseWriter, r *http.Request) error {
	var body settings.DNS
	if err := apiregistry.DecodeJSON(r, &body); err != nil {
		return err
	}
	// 代理 DNS 引用节点时才需要取节点列表(在 Store.Update 之外取,不在事务里调 NodeSource)。
	var nodes []ports.NodeDefinition
	if referencesNode(body) {
		n, err := currentNodes(r.Context())
		if err != nil {
			return err
		}
		nodes = n
	}
	doc, err := save(r.Context(), "dns saved", func(doc *settings.Document) (ports.ApplyScope, error) {
		if err := checkDNS(body, doc, nodes); err != nil {
			return "", err
		}
		doc.DNS = body
		return ports.ApplyFull, nil
	})
	if err != nil {
		return err
	}
	return apiregistry.OK(w, doc.DNS)
}

// handleDirectAnswerClear 清空直连应答放行集并通知相关进程,逐步如实汇报(流程见 doc.go「直连应答」)。
func handleDirectAnswerClear(w http.ResponseWriter, r *http.Request) error {
	if !directAnswerSupported {
		return model.NewError(model.CodeNotSupported, "直连应答清空仅在 Linux 旁路由上可用")
	}
	st, err := current()
	if err != nil {
		return err
	}
	doc, err := loadDoc(r.Context())
	if err != nil {
		return err
	}
	capProblem, markProblem := "", ""
	if doc.DNS.DirectAnswer {
		// 先记下清空时间,与内核在不在运行、有没有能力无关:旧存档在内核下次启动时才会恢复。
		markProblem = recordClear(st.paths, time.Now())
		capProblem = directAnswerCapProblem(r.Context())
	}
	res := buildClearResult(doc.DNS.DirectAnswer, capProblem, kernelExe(st.paths.KernelBin), newProcSource(), newSetSource())
	if markProblem != "" {
		res.Errors = append(res.Errors, markProblem)
	}
	return apiregistry.OK(w, res)
}

// directAnswerCapProblem 返回「为何没清空」的原因;内核具备 direct_answer 能力时返回空串。
func directAnswerCapProblem(ctx context.Context) string {
	cl, err := ports.Use[ports.Clash](ctx)
	if err != nil {
		return "内核未就绪，无法确认 direct_answer 能力，放行集未清空：" + userMessage(err)
	}
	caps, err := cl.Capabilities(ctx)
	if err != nil {
		return "读取内核能力失败，放行集未清空：" + userMessage(err)
	}
	if slices.Contains(caps, model.CapDirectAnswer) {
		return ""
	}
	return "内核未声明 direct_answer 能力，放行集未清空"
}

func userMessage(err error) string {
	var me *model.Error
	if errors.As(err, &me) {
		return me.Message
	}
	return err.Error()
}
