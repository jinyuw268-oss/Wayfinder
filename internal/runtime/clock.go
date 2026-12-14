package runtime

import "time"

// clock 时间来源。退避、校准、新鲜度判断与错误重发都经它,测试注入假时钟让时序确定。
type clock interface {
	Now() time.Time
	NewTimer(d time.Duration) timer
}

// timer 一次性定时器。
type timer interface {
	C() <-chan time.Time
	Stop() bool
}

type realClock struct{}

func (realClock) Now() time.Time { return time.Now() }

func (realClock) NewTimer(d time.Duration) timer { return realTimer{time.NewTimer(d)} }

type realTimer struct{ t *time.Timer }

func (r realTimer) C() <-chan time.Time { return r.t.C }

func (r realTimer) Stop() bool { return r.t.Stop() }
