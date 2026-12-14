// expected_status:测速可以只认某些状态码。本文件给出写法换算与判定,单次测速(ProbeOutbound)与
// 测速协调器(ProbeQueue)都用它;零值表示「接受任意应答」,与上游行为一致。
//
// 写法:状态码或闭区间,用 `/` 或 `,` 隔开(例如 `204`、`200/204`、`200-299,302`);空串或单独的 `*` 表示任意。
// 规范化文本(String)把区间排序合并后作为测速缓存的一部分键,写法不同但含义相同的会得到同一个键。

package urltest

import (
	"sort"
	"strconv"
	"strings"

	E "github.com/sagernet/sing/common/exceptions"
)

// 合法状态码范围:HTTP 状态码为三位数。
const (
	wayfinderMinStatus = 100
	wayfinderMaxStatus = 599
)

type wayfinderStatusRange struct {
	low  int
	high int
}

// StatusSet 一组可接受的状态码。零值接受任意应答。
type StatusSet struct {
	ranges []wayfinderStatusRange
	text   string
}

// ParseStatusSet 换算写法。空串或 `*` 得到接受任意应答的集合;写法不对时返回错误。
func ParseStatusSet(text string) (StatusSet, error) {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" || trimmed == "*" {
		return StatusSet{}, nil
	}
	fields := strings.FieldsFunc(trimmed, func(r rune) bool {
		return r == '/' || r == ','
	})
	var ranges []wayfinderStatusRange
	for _, field := range fields {
		field = strings.TrimSpace(field)
		if field == "" {
			continue
		}
		low, high, parseErr := wayfinderParseStatusRange(field)
		if parseErr != nil {
			return StatusSet{}, parseErr
		}
		ranges = append(ranges, wayfinderStatusRange{low, high})
	}
	if len(ranges) == 0 {
		return StatusSet{}, E.New("empty status set: ", text)
	}
	merged := wayfinderMergeStatusRanges(ranges)
	return StatusSet{ranges: merged, text: wayfinderStatusText(merged)}, nil
}

func wayfinderParseStatusRange(field string) (int, int, error) {
	low := field
	high := field
	if dash := strings.IndexByte(field, '-'); dash >= 0 {
		low = strings.TrimSpace(field[:dash])
		high = strings.TrimSpace(field[dash+1:])
	}
	lowValue, err := wayfinderParseStatusCode(low)
	if err != nil {
		return 0, 0, err
	}
	highValue, err := wayfinderParseStatusCode(high)
	if err != nil {
		return 0, 0, err
	}
	if lowValue > highValue {
		return 0, 0, E.New("invalid status range: ", field)
	}
	return lowValue, highValue, nil
}

func wayfinderParseStatusCode(text string) (int, error) {
	value, err := strconv.Atoi(text)
	if err != nil {
		return 0, E.New("invalid status code: ", text)
	}
	if value < wayfinderMinStatus || value > wayfinderMaxStatus {
		return 0, E.New("status code out of range: ", text)
	}
	return value, nil
}

// wayfinderMergeStatusRanges 按下界排序并合并相接或重叠的区间。
func wayfinderMergeStatusRanges(ranges []wayfinderStatusRange) []wayfinderStatusRange {
	sort.Slice(ranges, func(i, j int) bool {
		if ranges[i].low != ranges[j].low {
			return ranges[i].low < ranges[j].low
		}
		return ranges[i].high < ranges[j].high
	})
	merged := make([]wayfinderStatusRange, 0, len(ranges))
	for _, current := range ranges {
		if n := len(merged); n > 0 && current.low <= merged[n-1].high+1 {
			if current.high > merged[n-1].high {
				merged[n-1].high = current.high
			}
			continue
		}
		merged = append(merged, current)
	}
	return merged
}

func wayfinderStatusText(ranges []wayfinderStatusRange) string {
	parts := make([]string, 0, len(ranges))
	for _, r := range ranges {
		if r.low == r.high {
			parts = append(parts, strconv.Itoa(r.low))
		} else {
			parts = append(parts, strconv.Itoa(r.low)+"-"+strconv.Itoa(r.high))
		}
	}
	return strings.Join(parts, ",")
}

// wayfinderJudgeStatus 按可接受状态码判一次应答;不在集合内时返回 unexpected status <码>。
func wayfinderJudgeStatus(expected StatusSet, code int) error {
	if expected.Contains(code) {
		return nil
	}
	return E.New("unexpected status ", code)
}

// Any 为 true 时接受任意应答(不判状态码)。
func (s StatusSet) Any() bool {
	return len(s.ranges) == 0
}

// Contains 判断某个状态码是否可接受;集合为空(任意)时恒为 true。
func (s StatusSet) Contains(code int) bool {
	if len(s.ranges) == 0 {
		return true
	}
	for _, r := range s.ranges {
		if code >= r.low && code <= r.high {
			return true
		}
	}
	return false
}

// String 规范化写法;接受任意应答时为空串。相同含义得到相同文本,用作测速缓存键的一部分。
func (s StatusSet) String() string {
	return s.text
}
