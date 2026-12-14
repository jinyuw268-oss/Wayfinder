package probe

import (
	"context"
	"time"
)

// clock 调度用到的时间来源。最小间隔、复查延迟、后台与故障转移的检查间隔、内核调用的截止时间都经它,
// 测试注入假时钟让时序确定。
type clock interface {
	Now() time.Time
	// AfterFunc 在 d 之后调用 f(d 须大于 0)。
	AfterFunc(d time.Duration, f func()) stopper
	// WithTimeout 返回 d 之后自动取消的 ctx。
	WithTimeout(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc)
}

// stopper 定时器;Stop 返回 true 表示拦下了尚未执行的回调。
type stopper interface {
	Stop() bool
}

type realClock struct{}

func (realClock) Now() time.Time { return time.Now() }

func (realClock) AfterFunc(d time.Duration, f func()) stopper { return time.AfterFunc(d, f) }

func (realClock) WithTimeout(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, d)
}
