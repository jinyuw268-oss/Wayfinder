package dns

import (
	"context"
	"sync/atomic"

	"wayfinder/internal/model"
	"wayfinder/internal/ports"
)

// runtimeState 本包运行时状态:只保存运行目录,供直连应答清空按 Paths.KernelBin 识别内核进程。
type runtimeState struct {
	paths ports.Paths
}

var state atomic.Pointer[runtimeState]

// current 返回运行时状态;模块还没启动时报 unavailable。
func current() (*runtimeState, error) {
	s := state.Load()
	if s == nil {
		return nil, model.NewError(model.CodeUnavailable, "DNS 模块未启动")
	}
	return s, nil
}

// startModule 捕获运行目录;本包没有后台任务。
func startModule(_ context.Context, env *ports.Env) error {
	state.Store(&runtimeState{paths: env.Paths})
	return nil
}
