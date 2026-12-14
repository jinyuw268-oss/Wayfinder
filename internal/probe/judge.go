package probe

import (
	"time"

	"wayfinder/internal/model"
	"wayfinder/internal/ports"
)

// reasonLimit 失败原因摘要的长度上限(字)。
const reasonLimit = 120

// judge 把内核的一次测速结果换算成结论(调用方已排除出错的情况):
// 状态码不在可接受集合里 → unexpected;内核报失败 → failed;延迟达到阈值 → slow;否则 ok。
// 内核不具备 expected_status 能力时 StatusCode 为 0,此时不判状态码。slowMs ≤ 0 表示不判延迟偏高。
func judge(res ports.DelayResult, accept statusSet, slowMs int, now time.Time) model.NodeProbe {
	at := now.UTC()
	switch {
	case res.StatusCode != 0 && !accept.any() && !accept.contains(res.StatusCode):
		return model.NodeProbe{Status: model.NodeUnexpected, StatusCode: res.StatusCode, TestedAt: &at}
	case !res.OK:
		return model.NodeProbe{Status: model.NodeFailed, Reason: shorten(res.Error, reasonLimit), TestedAt: &at}
	}
	delay := max(res.DelayMs, 1)
	status := model.NodeOK
	if slowMs > 0 && delay >= slowMs {
		status = model.NodeSlow
	}
	return model.NodeProbe{Status: status, DelayMs: delay, TestedAt: &at}
}

// passed 报告结论是否算「通」(良好或延迟偏高)。
func passed(p model.NodeProbe) bool {
	return p.Status == model.NodeOK || p.Status == model.NodeSlow
}

// shorten 按字截短,超出时以省略号结尾。
func shorten(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
