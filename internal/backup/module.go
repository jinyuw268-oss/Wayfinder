package backup

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"wayfinder/internal/apiregistry"
	"wayfinder/internal/model"
	"wayfinder/internal/ports"
	"wayfinder/internal/settings"
)

func init() {
	settings.RegisterDefaults(settings.SectionPanel, panelDefaults)
	apiregistry.Handle(apiregistry.EpPanelSettingsGet, getPanel)
	apiregistry.Handle(apiregistry.EpPanelSettingsPut, putPanel)
	apiregistry.Handle(apiregistry.EpBackupExport, exportBackup)
	apiregistry.Handle(apiregistry.EpBackupImport, importBackup)
	apiregistry.Handle(apiregistry.EpDiagnosticsExport, exportDiagnostics)
	ports.RegisterModule(ports.Module{Name: "backup", Order: ports.OrderShare, Start: start})
}

// now 取当前时间;测试里换成固定时钟。
var now = time.Now

// state 模块启动时记下的运行环境。
var state struct {
	mu     sync.RWMutex
	paths  ports.Paths
	logger *slog.Logger
}

// start 是模块 "backup" 的启动:只记下运行目录与日志,不做重活。
func start(_ context.Context, env *ports.Env) error {
	state.mu.Lock()
	defer state.mu.Unlock()
	state.paths = env.Paths
	state.logger = env.Logger
	return nil
}

// logger 返回模块日志;模块未启动时用全局默认日志。
func logger() *slog.Logger {
	state.mu.RLock()
	defer state.mu.RUnlock()
	if state.logger != nil {
		return state.logger
	}
	return slog.Default()
}

// dataDir 返回模块启动时记下的数据目录;未启动时为空。
func dataDir() string {
	state.mu.RLock()
	defer state.mu.RUnlock()
	return state.paths.DataDir
}

func openStore(ctx context.Context) (settings.Store, error) {
	return ports.Use[settings.Store](ctx)
}

func badRequest(format string, args ...any) *model.Error {
	return model.Errorf(model.CodeBadRequest, format, args...)
}

// clip 把给人看的片段截到 n 个字符以内。
func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
