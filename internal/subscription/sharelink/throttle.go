package sharelink

import (
	"math"
	"net"
	"net/http"
	"net/netip"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

const (
	// fetchPerMinute 每个来源 IP 每分钟可取用的次数,同时是令牌桶的容量(每 2 秒补 1 次)。
	fetchPerMinute = 30
	// visitorIdle 来源空闲这么久后令牌桶已经补满,从表里删掉不丢状态;清理也按这个周期做。
	visitorIdle = time.Minute
	// maxVisitors 限速表的来源上限;满了以后新来源共用 overflowKey 的桶,直到下一次清理。
	maxVisitors = 4096
	overflowKey = "*"
)

type visitor struct {
	lim  *rate.Limiter
	seen time.Time
}

// throttle 按来源 IP 节流订阅分享的取用。
type throttle struct {
	mu        sync.Mutex
	visitors  map[string]*visitor
	lastSweep time.Time
}

func newThrottle() *throttle {
	return &throttle{visitors: map[string]*visitor{}}
}

// allow 记一次来自 ip 的取用;超出额度时返回 false 与还需等待的时长。
func (t *throttle) allow(ip string, now time.Time) (bool, time.Duration) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if now.Sub(t.lastSweep) >= visitorIdle {
		t.sweep(now)
	}
	v := t.visitors[ip]
	if v == nil {
		if len(t.visitors) >= maxVisitors {
			ip = overflowKey
			v = t.visitors[ip]
		}
		if v == nil {
			v = &visitor{lim: rate.NewLimiter(rate.Limit(fetchPerMinute)/60, fetchPerMinute)}
			t.visitors[ip] = v
		}
	}
	v.seen = now
	r := v.lim.ReserveN(now, 1)
	if d := r.DelayFrom(now); d > 0 {
		r.CancelAt(now)
		return false, d
	}
	return true, 0
}

// sweep 删掉空闲满 visitorIdle 的来源。
func (t *throttle) sweep(now time.Time) {
	for k, v := range t.visitors {
		if now.Sub(v.seen) >= visitorIdle {
			delete(t.visitors, k)
		}
	}
	t.lastSweep = now
}

// clientIP 取连接对端的地址;不看 X-Forwarded-For 一类可以伪造的请求头。
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if a, err := netip.ParseAddr(host); err == nil {
		return a.Unmap().WithZone("").String()
	}
	return host
}

// retrySeconds Retry-After 的秒数,向上取整,至少 1。
func retrySeconds(d time.Duration) int {
	return max(1, int(math.Ceil(d.Seconds())))
}
