package runtime

import (
	"slices"
	"sync"

	"wayfinder/internal/model"
)

// recentLogCap 最近日志环形缓冲的容量。
const recentLogCap = 2000

// levelRank 级别的先后:debug < info < warning < error;不认识的级别按 debug。
func levelRank(l model.LogLevel) int {
	switch l {
	case model.LogInfo:
		return 1
	case model.LogWarning:
		return 2
	case model.LogError:
		return 3
	default:
		return 0
	}
}

// atLeast 报告 e 的级别是否不低于 least。
func atLeast(e model.LogEntry, least model.LogLevel) bool {
	return levelRank(e.Level) >= levelRank(least)
}

// logRing 最近日志(内核与面板两种来源)的环形缓冲,并发安全;满了覆盖最旧的。
type logRing struct {
	mu    sync.Mutex
	buf   []model.LogEntry
	start int // 最旧一条的下标
	n     int
}

func newLogRing(capacity int) *logRing {
	return &logRing{buf: make([]model.LogEntry, capacity)}
}

func (r *logRing) add(e model.LogEntry) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.n < len(r.buf) {
		r.buf[(r.start+r.n)%len(r.buf)] = e
		r.n++
		return
	}
	r.buf[r.start] = e
	r.start = (r.start + 1) % len(r.buf)
}

// recent 按时间从旧到新返回级别不低于 least 的最后 limit 条(副本);limit ≤ 0 或超过容量时按容量。
func (r *logRing) recent(least model.LogLevel, limit int) []model.LogEntry {
	r.mu.Lock()
	defer r.mu.Unlock()
	if limit <= 0 || limit > len(r.buf) {
		limit = len(r.buf)
	}
	picked := make([]model.LogEntry, 0, min(limit, r.n))
	for i := r.n - 1; i >= 0 && len(picked) < limit; i-- {
		if e := r.buf[(r.start+i)%len(r.buf)]; atLeast(e, least) {
			picked = append(picked, e)
		}
	}
	slices.Reverse(picked)
	return picked
}
