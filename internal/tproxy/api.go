package tproxy

import (
	"context"
	"log/slog"
	"net/http"

	"wayfinder/internal/apiregistry"
	"wayfinder/internal/ports"
	"wayfinder/internal/settings"
)

func init() {
	apiregistry.Handle(apiregistry.EpTProxyGet, getTProxy)
	apiregistry.Handle(apiregistry.EpTProxyPut, putTProxy)
}

func getTProxy(w http.ResponseWriter, r *http.Request) error {
	store, err := ports.Use[settings.Store](r.Context())
	if err != nil {
		return err
	}
	doc, err := store.Load(r.Context())
	if err != nil {
		return err
	}
	return apiregistry.OK(w, doc.TProxy)
}

// putTProxy 整体保存透明代理设置:校验并规范化后写入;随后清除降级(重新尝试 auto_redirect),
// 若原先处于降级就发布一条 Degraded 为 false 的 tproxy.degraded 事件,并在后台全量下发。
func putTProxy(w http.ResponseWriter, r *http.Request) error {
	var body settings.TProxy
	if err := apiregistry.DecodeJSON(r, &body); err != nil {
		return err
	}
	tp, err := normalize(body)
	if err != nil {
		return err
	}
	store, err := ports.Use[settings.Store](r.Context())
	if err != nil {
		return err
	}
	saved, err := store.Update(r.Context(), func(doc *settings.Document) error {
		if err := checkFakeIPOverlap(tp.Tun, doc.DNS.FakeIP); err != nil {
			return err
		}
		if err := checkEntryWhitelist(tp.Mode, doc); err != nil {
			return err
		}
		doc.TProxy = tp
		return nil
	})
	if err != nil {
		return err
	}
	hub := ports.HubFrom(r.Context())
	if sharedState.reset() {
		if bus, err := ports.Lookup[ports.Bus](hub); err == nil {
			bus.Publish(transparentEvent(statusOf(saved, sharedState)))
		} else {
			slog.Debug("transparent proxy recovery not published", "err", err)
		}
	}
	go applyAfterSave(ports.WithHub(context.Background(), hub))
	return apiregistry.OK(w, saved.TProxy)
}

func applyAfterSave(ctx context.Context) {
	ap, err := ports.Use[ports.Applier](ctx)
	if err != nil {
		slog.Debug("transparent proxy settings saved; applier not ready", "err", err)
		return
	}
	if _, err := ap.Apply(ctx, ports.ApplyRequest{Scope: ports.ApplyFull, Reason: "transparent proxy settings saved"}); err != nil {
		slog.Warn("apply after saving transparent proxy settings failed", "err", err)
	}
}
