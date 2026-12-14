package auth

import (
	"net/netip"
	"slices"
	"sync"
	"time"
)

// 登录节流:只对真正的鉴权失败计数(登录密码错、修改密码时当前密码错)。
const (
	failWindow   = 5 * time.Minute // 滑动窗口
	clientLimit  = 3               // 同一客户端窗口内失败次数上限
	globalLimit  = 20              // 全体客户端窗口内失败次数上限
	lockDuration = 5 * time.Minute
	maxClients   = 4096 // 计数表条目上限,超出淘汰最早活动的
)

type clientFailures struct {
	fails []time.Time // 窗口内的失败时刻
	until time.Time   // 锁定截止
	last  time.Time   // 最近一次失败,淘汰时用
}

// throttle 按客户端与全局两级计数。锁定期间的失败不计数、不延长锁定。
type throttle struct {
	mu          sync.Mutex
	clients     map[string]*clientFailures
	global      []time.Time
	globalUntil time.Time
}

func newThrottle() *throttle {
	return &throttle{clients: map[string]*clientFailures{}}
}

// clientKey 节流按客户端计:IPv4 按地址,IPv6 按 /64,IPv4 映射的 IPv6 地址按 IPv4。
// 只看连接的对端地址(r.RemoteAddr),不信任 X-Forwarded-For;认不出的地址共用一个计数。
func clientKey(remoteAddr string) string {
	var a netip.Addr
	if ap, err := netip.ParseAddrPort(remoteAddr); err == nil {
		a = ap.Addr()
	} else if x, err := netip.ParseAddr(remoteAddr); err == nil {
		a = x
	} else {
		return "unknown"
	}
	a = a.WithZone("").Unmap()
	if a.Is4() {
		return a.String()
	}
	p, err := a.Prefix(64)
	if err != nil {
		return "unknown"
	}
	return p.String()
}

// lockedUntil 返回该客户端(或全局)锁定的截止时刻,取较晚者;未锁定时为零值。
func (t *throttle) lockedUntil(key string, now time.Time) time.Time {
	t.mu.Lock()
	defer t.mu.Unlock()
	var until time.Time
	if now.Before(t.globalUntil) {
		until = t.globalUntil
	}
	if c := t.clients[key]; c != nil && now.Before(c.until) && c.until.After(until) {
		until = c.until
	}
	return until
}

// fail 记一次真正的鉴权失败。
func (t *throttle) fail(key string, now time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	c := t.clients[key]
	if now.Before(t.globalUntil) || (c != nil && now.Before(c.until)) {
		return
	}
	t.global = append(inWindow(t.global, now), now)
	if len(t.global) >= globalLimit {
		t.globalUntil = now.Add(lockDuration)
		t.global = t.global[:0]
	}
	if c == nil {
		t.evictLocked(now)
		c = &clientFailures{}
		t.clients[key] = c
	}
	c.fails = append(inWindow(c.fails, now), now)
	c.last = now
	if len(c.fails) >= clientLimit {
		c.until = now.Add(lockDuration)
		c.fails = c.fails[:0]
	}
}

// reset 登录成功后清零该客户端的计数。
func (t *throttle) reset(key string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.clients, key)
}

// clear 清空全部计数与锁定(访问密码被修改或重置后)。
func (t *throttle) clear() {
	t.mu.Lock()
	defer t.mu.Unlock()
	clear(t.clients)
	t.global = t.global[:0]
	t.globalUntil = time.Time{}
}

// prune 清掉已经没有作用的条目(窗口内没有失败且不在锁定中)。
func (t *throttle) prune(now time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.pruneLocked(now)
}

func (t *throttle) pruneLocked(now time.Time) {
	for k, c := range t.clients {
		c.fails = inWindow(c.fails, now)
		if len(c.fails) == 0 && !now.Before(c.until) {
			delete(t.clients, k)
		}
	}
	t.global = inWindow(t.global, now)
	if !now.Before(t.globalUntil) {
		t.globalUntil = time.Time{}
	}
}

func (t *throttle) evictLocked(now time.Time) {
	if len(t.clients) < maxClients {
		return
	}
	t.pruneLocked(now)
	for len(t.clients) >= maxClients {
		var oldest string
		var at time.Time
		for k, c := range t.clients {
			if oldest == "" || c.last.Before(at) {
				oldest, at = k, c.last
			}
		}
		delete(t.clients, oldest)
	}
}

// inWindow 去掉滑动窗口之外的时刻(原地)。
func inWindow(ts []time.Time, now time.Time) []time.Time {
	return slices.DeleteFunc(ts, func(x time.Time) bool { return now.Sub(x) >= failWindow })
}

// retryAfterSec 距解锁的秒数,向上取整,至少 1。
func retryAfterSec(until, now time.Time) int {
	sec := int((until.Sub(now) + time.Second - 1) / time.Second)
	return max(sec, 1)
}
