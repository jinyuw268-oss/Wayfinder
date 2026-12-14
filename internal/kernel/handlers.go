package kernel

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

const (
	// handlerDetachTimeout 启停、部署、开关自启与保存设置后下发的时限上限。这些操作不随请求取消:
	// 浏览器断开时照常做完,不留下半停的内核;各阶段的时限由进程管理自己控制,这里只防止无限挂起。
	handlerDetachTimeout = 5 * time.Minute
	// handlerApplyReason 保存内核设置触发下发时写进日志的原因。
	handlerApplyReason = "kernel settings"
)

func init() {
	apiregistry.Handle(apiregistry.EpKernelStatus, handleKernelStatus)
	apiregistry.Handle(apiregistry.EpKernelStart, handleKernelAction(model.ActionStart))
	apiregistry.Handle(apiregistry.EpKernelStop, handleKernelAction(model.ActionStop))
	apiregistry.Handle(apiregistry.EpKernelRestart, handleKernelAction(model.ActionRestart))
	apiregistry.Handle(apiregistry.EpKernelDeploy, handleKernelAction(model.ActionDeploy))
	apiregistry.Handle(apiregistry.EpKernelAutostart, handleKernelAutostart)
	apiregistry.Handle(apiregistry.EpKernelConflicts, handleKernelConflicts)
	apiregistry.Handle(apiregistry.EpKernelSettingsGet, handleKernelSettingsGet)
	apiregistry.Handle(apiregistry.EpKernelSettingsPut, handleKernelSettingsPut)
	apiregistry.Handle(apiregistry.EpKernelConfig, handleKernelConfig)
}

// handlerDetached 不随请求取消、但带时限的 context;保留请求 context 里的值(Hub 等)。
func handlerDetached(parent context.Context, d time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(parent), d)
}

func handleKernelStatus(w http.ResponseWriter, r *http.Request) error {
	ctl, err := ports.Use[ports.KernelController](r.Context())
	if err != nil {
		return err
	}
	st, err := ctl.Status(r.Context())
	if err != nil {
		return err
	}
	return apiregistry.OK(w, st)
}

// handleKernelAction 启动 / 停止 / 重启 / 部署。Do 返回错误时交给 httpserver 按错误码输出(如冲突服务 409);
// 操作本身失败时 KernelOperation.OK 为 false、Error 有值,仍以 200 输出。
func handleKernelAction(action model.KernelAction) apiregistry.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		ctl, err := ports.Use[ports.KernelController](r.Context())
		if err != nil {
			return err
		}
		ctx, cancel := handlerDetached(r.Context(), handlerDetachTimeout)
		defer cancel()
		op, err := ctl.Do(ctx, action)
		if err != nil {
			return err
		}
		return apiregistry.OK(w, op)
	}
}

func handleKernelAutostart(w http.ResponseWriter, r *http.Request) error {
	ctl, err := ports.Use[ports.KernelController](r.Context())
	if err != nil {
		return err
	}
	var req model.AutostartRequest
	if err := apiregistry.DecodeJSON(r, &req); err != nil {
		return err
	}
	ctx, cancel := handlerDetached(r.Context(), handlerDetachTimeout)
	defer cancel()
	st, err := ctl.SetAutostart(ctx, req.Enabled)
	if err != nil {
		return err
	}
	return apiregistry.OK(w, st)
}

func handleKernelConflicts(w http.ResponseWriter, r *http.Request) error {
	ctl, err := ports.Use[ports.KernelController](r.Context())
	if err != nil {
		return err
	}
	list, err := ctl.Conflicts(r.Context())
	if err != nil {
		return err
	}
	return apiregistry.OK(w, list)
}

func handleKernelSettingsGet(w http.ResponseWriter, r *http.Request) error {
	store, err := ports.Use[settings.Store](r.Context())
	if err != nil {
		return err
	}
	doc, err := store.Load(r.Context())
	if err != nil {
		return err
	}
	return handlerWriteKernel(w, doc.Kernel)
}

// handleKernelSettingsPut 整体替换内核设置。请求里的 autostart 不生效:开机自启只经 EpKernelAutostart
// (KernelController.SetAutostart)修改,这里保留存储里的值,应答里也是存储里的值。密钥为占位值时保留原值;
// 影响内核配置的项有变化时,写入后异步按 full 范围下发,不等下发结果(结果经事件流送达)。
func handleKernelSettingsPut(w http.ResponseWriter, r *http.Request) error {
	store, err := ports.Use[settings.Store](r.Context())
	if err != nil {
		return err
	}
	applier, err := ports.Use[ports.Applier](r.Context())
	if err != nil {
		return err
	}
	var in settings.Kernel
	if err := apiregistry.DecodeJSON(r, &in); err != nil {
		return err
	}
	var before settings.Kernel
	doc, err := store.Update(r.Context(), func(doc *settings.Document) error {
		next := in
		next.Autostart = doc.Kernel.Autostart
		if next.ClashAPISecret == settings.Redacted {
			next.ClashAPISecret = doc.Kernel.ClashAPISecret
		}
		if err := validateKernelSettings(next); err != nil {
			return err
		}
		before = doc.Kernel
		doc.Kernel = next
		return nil
	})
	if err != nil {
		return err
	}
	if kernelSettingsAffectConfig(before, doc.Kernel) {
		ctx, cancel := handlerDetached(r.Context(), handlerDetachTimeout)
		go func() {
			defer cancel()
			handlerApply(ctx, applier)
		}()
	}
	return handlerWriteKernel(w, doc.Kernel)
}

// handlerApply 按 full 范围下发;结果由下发方经事件流通知前端,这里只把失败写进日志。
func handlerApply(ctx context.Context, applier ports.Applier) {
	res, err := applier.Apply(ctx, ports.ApplyRequest{Scope: ports.ApplyFull, Reason: handlerApplyReason})
	switch {
	case err != nil:
		slog.Warn("apply after kernel settings change failed", "err", err)
	case !res.OK:
		slog.Warn("apply after kernel settings change failed", "mode", res.Mode, "err", res.Error)
	}
}

func handlerWriteKernel(w http.ResponseWriter, k settings.Kernel) error {
	red, err := settings.Redact(k)
	if err != nil {
		return err
	}
	return apiregistry.OK(w, red)
}

func handleKernelConfig(w http.ResponseWriter, r *http.Request) error {
	gen, err := ports.Use[ports.ConfigGenerator](r.Context())
	if err != nil {
		return err
	}
	raw, err := gen.Generate(r.Context(), ports.GenerateOptions{Redact: true})
	if err != nil {
		return err
	}
	return apiregistry.OK(w, model.KernelConfigPreview{GeneratedAt: time.Now().UTC(), Config: raw})
}
