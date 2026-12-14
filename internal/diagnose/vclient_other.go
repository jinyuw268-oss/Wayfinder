//go:build !linux

package diagnose

import "context"

// newVCBackend 非 Linux 平台:模拟局域网终端不可用。
func newVCBackend() vcBackend { return unsupportedVC{} }

type unsupportedVC struct{}

func (unsupportedVC) run(context.Context, vcParams) (*vcSession, error) {
	return nil, notSupportedVC("模拟局域网终端只在 Linux 旁路由上可用")
}
