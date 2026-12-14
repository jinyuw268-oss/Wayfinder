package subscription

import (
	"strconv"
	"strings"
	"time"

	"wayfinder/internal/model"
)

const (
	minIntervalMinutes = 10
	maxBackoff         = 60 * time.Minute
	baseBackoff        = 5 * time.Minute
	// refreshStagger 启动补拉 / 批量到点时,相邻两条订阅发起刷新的间隔,避免同时发起。
	refreshStagger = 2 * time.Second
)

// loadLocation 取面板时区;名字为空或取不到时退回本地时区。
func loadLocation(tz string) *time.Location {
	if tz == "" {
		return time.Local
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return time.Local
	}
	return loc
}

// parseDailyAt 读取 "HH:MM";不合法时 ok 为 false。
func parseDailyAt(at string) (hour, minute int, ok bool) {
	h, m, found := strings.Cut(at, ":")
	if !found {
		return 0, 0, false
	}
	hour, err := strconv.Atoi(strings.TrimSpace(h))
	if err != nil || hour < 0 || hour > 23 {
		return 0, 0, false
	}
	minute, err = strconv.Atoi(strings.TrimSpace(m))
	if err != nil || minute < 0 || minute > 59 {
		return 0, 0, false
	}
	return hour, minute, true
}

// nextDaily 返回严格晚于 t 的下一个 HH:MM 时刻(按 loc)。每次都按日期重新构造当天的时刻,
// 不在已换算过的时刻上加一天:夏令时开始那天不存在的时刻(如 02:30)由 time.Date 落到切换点旁的
// 有效时刻(落在哪一侧由标准库决定),第二天仍是 02:30;夏令时结束那天重复出现的时刻只取一次。
func nextDaily(t time.Time, loc *time.Location, hour, minute int) time.Time {
	l := t.In(loc)
	next := time.Date(l.Year(), l.Month(), l.Day(), hour, minute, 0, 0, loc)
	if !next.After(t) {
		next = time.Date(l.Year(), l.Month(), l.Day()+1, hour, minute, 0, 0, loc)
	}
	return next
}

// normalNext 返回不计退避时的下一次计划时刻;已经错过的计划返回 now(到点)。
// ok 为 false 表示该订阅不定时更新。两种方式都从上次成功的时刻算起,从未成功过的视为已到点。
func normalNext(au model.AutoUpdate, loc *time.Location, lastSuccess, now time.Time) (time.Time, bool) {
	if !au.Enabled {
		return time.Time{}, false
	}
	switch au.Mode {
	case model.UpdateDaily:
		hour, minute, ok := parseDailyAt(au.At)
		if !ok {
			return time.Time{}, false
		}
		if lastSuccess.IsZero() {
			return now, true
		}
		next := nextDaily(lastSuccess, loc, hour, minute)
		if !next.After(now) {
			return now, true // 上次成功之后已经过了一个计划时刻(含面板停机期间错过的)
		}
		return next, true
	case model.UpdateInterval:
		d := time.Duration(max(au.IntervalMin, minIntervalMinutes)) * time.Minute
		if lastSuccess.IsZero() {
			return now, true
		}
		next := lastSuccess.Add(d)
		if next.Before(now) {
			return now, true
		}
		return next, true
	default:
		return time.Time{}, false
	}
}

// backoffDelay 第 n 次失败后的退避时长:5、10、20… 分钟,上限 60 分钟。
func backoffDelay(failCount int) time.Duration {
	if failCount < 1 {
		return 0
	}
	d := baseBackoff
	for i := 1; i < failCount; i++ {
		d *= 2
		if d >= maxBackoff {
			return maxBackoff
		}
	}
	if d > maxBackoff {
		return maxBackoff
	}
	return d
}

// effectiveNext 把正常计划与退避合并成实际的下一次刷新时刻;不晚于下一次正常时刻。
func effectiveNext(au model.AutoUpdate, loc *time.Location, lastSuccess, lastAttempt time.Time, failCount int, now time.Time) (time.Time, bool) {
	normal, ok := normalNext(au, loc, lastSuccess, now)
	if !ok {
		return time.Time{}, false
	}
	if failCount <= 0 || lastAttempt.IsZero() {
		return normal, true
	}
	retry := lastAttempt.Add(backoffDelay(failCount))
	// 退避重试不晚于下一次正常时刻;但「正常时刻」若已过期(normalNext 退回 now),
	// 不能据此把重试提前到当下,否则失败的订阅会在每个周期立刻重试、失去退避效果。
	if normal.After(now) {
		if normal.Before(retry) {
			return normal, true
		}
		return retry, true
	}
	// 已过期的每日计划:重试仍不晚于下一个 HH:MM。
	if au.Mode == model.UpdateDaily {
		if hour, minute, ok := parseDailyAt(au.At); ok {
			if upcoming := nextDaily(now, loc, hour, minute); upcoming.Before(retry) {
				return upcoming, true
			}
		}
	}
	return retry, true
}

// refreshAt 一条已有内容的远程订阅下一次该自动刷新的时刻;缺内容(新订阅、新链接、缓存丢失)的
// 按退避尽快补拉。ok 为 false 表示不会自动刷新。
func refreshAt(au model.AutoUpdate, loc *time.Location, lastSuccess, lastAttempt time.Time, failCount int, needsContent bool, now time.Time) (time.Time, bool) {
	if needsContent {
		if lastAttempt.IsZero() {
			return now, true
		}
		return lastAttempt.Add(backoffDelay(failCount)), true
	}
	return effectiveNext(au, loc, lastSuccess, lastAttempt, failCount, now)
}
