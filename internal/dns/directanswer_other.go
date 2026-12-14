//go:build !linux

package dns

// directAnswerSupported 非 Linux 环境不具备透明代理入口与进程信号,直连应答清空返回 not_supported。
const directAnswerSupported = false

// newProcSource 与 newSetSource 非 Linux 永不被调用(处理器先按 directAnswerSupported 返回 not_supported)。
func newProcSource() procSource { return nil }

func newSetSource() setSource { return nil }
