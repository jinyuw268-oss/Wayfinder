package outbound

import (
	"context"
	"log/slog"
	"time"

	"wayfinder/internal/ports"
)

// applyTimeout 一次后台下发的最长等待(含重新部署)。
const applyTimeout = 2 * time.Minute

// goAsync 启动后台下发;测试里替换成可等待的版本。
var goAsync = func(f func()) { go f() }

// requestApply 在后台把出站相关的改动下发到内核,不阻塞接口响应;Applier 未接线、内核未运行或下发失败只记日志。
func requestApply(ctx context.Context, reason string) {
	base := context.WithoutCancel(ctx)
	goAsync(func() {
		ctx, cancel := context.WithTimeout(base, applyTimeout)
		defer cancel()
		applier, err := ports.Use[ports.Applier](ctx)
		if err != nil {
			slog.Info("outbound: change saved, applier not available", "reason", reason, "err", err)
			return
		}
		res, err := applier.Apply(ctx, ports.ApplyRequest{Scope: ports.ApplyOutbounds, Reason: reason})
		switch {
		case err != nil:
			slog.Warn("outbound: apply failed", "reason", reason, "err", err)
		case !res.OK:
			slog.Warn("outbound: apply not completed", "reason", reason, "mode", res.Mode, "err", res.Error)
		default:
			slog.Debug("outbound: applied", "reason", reason, "mode", res.Mode)
		}
	})
}
