package probe

import (
	"strings"
	"unicode"

	"wayfinder/internal/model"
)

// statusRange 一段可接受状态码 [lo, hi]。
type statusRange struct{ lo, hi int }

// statusSet 可接受状态码集合;空集合表示任意应答都算通。
type statusSet []statusRange

// any 报告集合是否不限状态码。
func (s statusSet) any() bool { return len(s) == 0 }

// contains 报告状态码是否落在集合里。
func (s statusSet) contains(code int) bool {
	for _, r := range s {
		if code >= r.lo && code <= r.hi {
			return true
		}
	}
	return false
}

// canonicalStatus 去掉可接受状态码写法里的全部空白,作为去重键与下发给内核的形式。
func canonicalStatus(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, s)
}

// parseAcceptStatus 读取可接受状态码写法:以 / 分隔的若干项,每项是 NNN 或 NNN-MMM,
// 100 ≤ N ≤ M ≤ 599,空白忽略;空串表示任意。写法不对时返回 bad_request。
func parseAcceptStatus(s string) (statusSet, error) {
	c := canonicalStatus(s)
	if c == "" {
		return nil, nil
	}
	var set statusSet
	for _, part := range strings.Split(c, "/") {
		lo, hi, isRange := strings.Cut(part, "-")
		a, okA := statusCode(lo)
		b := a
		okB := true
		if isRange {
			b, okB = statusCode(hi)
		}
		if !okA || !okB || a > b {
			return nil, model.Errorf(model.CodeBadRequest,
				"acceptStatus 写法不对：%q（每项写 NNN 或 NNN-MMM，100–599，前小后大，多项用 / 分隔）", part)
		}
		set = append(set, statusRange{a, b})
	}
	return set, nil
}

// statusCode 读取恰好三位、在 100–599 之间的状态码。
func statusCode(s string) (int, bool) {
	if len(s) != 3 {
		return 0, false
	}
	n := 0
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
		n = n*10 + int(s[i]-'0')
	}
	return n, n >= 100 && n <= 599
}
