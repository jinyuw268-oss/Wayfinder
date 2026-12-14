package probe

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"wayfinder/internal/apiregistry"
	"wayfinder/internal/model"
	"wayfinder/internal/ports"
	"wayfinder/internal/settings"
)

// 接口处理一律在请求时经 Hub 取 Prober、ConnectivityChecker 与设置存储。

const (
	// applyTimeout 保存测速设置后一次后台下发的最长等待(含重新部署)。
	applyTimeout = 2 * time.Minute
	// applyReason 下发请求里的触发原因(写日志用)。
	applyReason = "probe settings changed"
)

// goAsync 启动后台下发;测试里换成同步执行。
var goAsync = func(f func()) { go f() }

// handleProbesStart POST /probes:受理测速(202)。接口发起的测速一律按 interactive 排队。
func handleProbesStart(w http.ResponseWriter, r *http.Request) error {
	var req model.ProbeRequest
	if err := apiregistry.DecodeJSON(r, &req); err != nil {
		return err
	}
	req.Priority = model.ProbeInteractive
	if _, err := checkRequest(req); err != nil {
		return err
	}
	p, err := ports.Use[ports.Prober](r.Context())
	if err != nil {
		return err
	}
	acc, err := p.Submit(r.Context(), req)
	if err != nil {
		return err
	}
	return apiregistry.Accepted(w, acc)
}

// handleProbesQueue GET /probes:测速排队状态。
func handleProbesQueue(w http.ResponseWriter, r *http.Request) error {
	p, err := ports.Use[ports.Prober](r.Context())
	if err != nil {
		return err
	}
	st, err := p.Queue(r.Context())
	if err != nil {
		return err
	}
	return apiregistry.OK(w, st)
}

// handleConnectivity POST /probes/connectivity:网络检测,直连与代理各测一次(见 connectivity)。
func handleConnectivity(w http.ResponseWriter, r *http.Request) error {
	var req model.ConnectivityRequest
	if err := apiregistry.DecodeJSON(r, &req); err != nil {
		return err
	}
	c, err := ports.Use[ports.ConnectivityChecker](r.Context())
	if err != nil {
		return err
	}
	rep, err := c.Check(r.Context(), req)
	if err != nil {
		return err
	}
	return apiregistry.OK(w, rep)
}

// handleProbeSettingsGet GET /probes/settings。
func handleProbeSettingsGet(w http.ResponseWriter, r *http.Request) error {
	store, err := ports.Use[settings.Store](r.Context())
	if err != nil {
		return err
	}
	doc, err := store.Load(r.Context())
	if err != nil {
		return err
	}
	return apiregistry.OK(w, doc.Probe)
}

// handleProbeSettingsPut PUT /probes/settings:校验后只改测速设置,返回保存后的值。
// 会写进内核配置的几项(见 outboundInputsChanged)变了时在后台下发出站,不等下发结果;下发失败不影响保存。
func handleProbeSettingsPut(w http.ResponseWriter, r *http.Request) error {
	var in settings.Probe
	if err := apiregistry.DecodeJSON(r, &in); err != nil {
		return err
	}
	p, err := CheckSettings(in)
	if err != nil {
		return err
	}
	store, err := ports.Use[settings.Store](r.Context())
	if err != nil {
		return err
	}
	var before settings.Probe
	doc, err := store.Update(r.Context(), func(d *settings.Document) error {
		before = d.Probe
		d.Probe = p
		return nil
	})
	if err != nil {
		return err
	}
	if outboundInputsChanged(before, doc.Probe) {
		requestApply(r.Context())
	}
	return apiregistry.OK(w, doc.Probe)
}

// outboundInputsChanged 报告测速设置里会写进内核配置的几项是否变了:节点组没设自己的测速参数时,出站分段生成的
// urltest(含故障转移的自动页签)沿用全局的测速地址、可接受状态码与后台测速间隔。
func outboundInputsChanged(a, b settings.Probe) bool {
	return a.URL != b.URL || a.AcceptStatus != b.AcceptStatus || a.BackgroundIntervalSec != b.BackgroundIntervalSec
}

// requestApply 在后台把出站下发到内核(ApplyOutbounds:内核支持时热替换),不随请求取消;
// Applier 未接线、下发报错或没有完成都只记日志。
func requestApply(ctx context.Context) {
	base := context.WithoutCancel(ctx)
	goAsync(func() {
		ctx, cancel := context.WithTimeout(base, applyTimeout)
		defer cancel()
		log := slog.Default()
		applier, err := ports.Use[ports.Applier](ctx)
		if err != nil {
			log.Info("probe settings saved; applier not available, kernel config not updated", "code", codeOf(err))
			return
		}
		res, err := applier.Apply(ctx, ports.ApplyRequest{Scope: ports.ApplyOutbounds, Reason: applyReason})
		switch {
		case err != nil:
			log.Warn("apply after probe settings change failed", "code", codeOf(err))
		case !res.OK:
			var code model.ErrorCode
			if res.Error != nil {
				code = res.Error.Code
			}
			log.Warn("apply after probe settings change not completed", "mode", res.Mode, "code", code)
		}
	})
}
