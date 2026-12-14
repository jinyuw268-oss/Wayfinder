package probe

import (
	"net/url"
	"strings"

	"wayfinder/internal/model"
	"wayfinder/internal/settings"
)

// 设置与请求参数的取值范围。
const (
	minTimeoutMs = 500
	// maxTimeoutMs 上游内核单节点测速接口按 16 位整数读取超时,上限取 30 秒。
	maxTimeoutMs        = 30000
	maxConcurrency      = 32
	maxMinIntervalMs    = 10000
	maxSlowThresholdMs  = 60000
	minRecheckDelaySec  = 1
	maxRecheckDelaySec  = 3600
	minBackgroundSec    = 60
	maxBackgroundSec    = 86400
	maxProbeURLLength   = 2048
	defaultFailoverSecs = 180
)

// params 一次测速的有效参数,也是去重键的一部分。
type params struct {
	URL       string
	TimeoutMs int
	// AcceptStatus 已去掉空白的可接受状态码写法。
	AcceptStatus string
}

// mergeParams 按「请求里的字段 > 组的测速参数 > 全局设置」得出有效参数;group 可为 nil。
func mergeParams(global settings.Probe, group *model.ProbeParams, req model.ProbeRequest) params {
	p := params{URL: global.URL, TimeoutMs: global.TimeoutMs, AcceptStatus: global.AcceptStatus}
	if group != nil {
		p = overlay(p, group.URL, group.TimeoutMs, group.AcceptStatus)
	}
	p = overlay(p, req.URL, req.TimeoutMs, req.AcceptStatus)
	p.URL = strings.TrimSpace(p.URL)
	p.AcceptStatus = canonicalStatus(p.AcceptStatus)
	return p
}

func overlay(p params, u string, timeoutMs int, accept string) params {
	if strings.TrimSpace(u) != "" {
		p.URL = u
	}
	if timeoutMs > 0 {
		p.TimeoutMs = timeoutMs
	}
	if canonicalStatus(accept) != "" {
		p.AcceptStatus = accept
	}
	return p
}

// checkParams 校验合并后的有效参数(组参数或已保存的设置不合法时用来拒绝测速)。
func checkParams(p params) (statusSet, error) {
	if err := checkURL("url", p.URL); err != nil {
		return nil, err
	}
	if p.TimeoutMs < minTimeoutMs || p.TimeoutMs > maxTimeoutMs {
		return nil, model.Errorf(model.CodeBadRequest, "timeoutMs 须在 %d–%d 之间", minTimeoutMs, maxTimeoutMs)
	}
	return parseAcceptStatus(p.AcceptStatus)
}

// checkURL 测速地址须是带主机名的绝对 http / https 地址。
func checkURL(field, raw string) error {
	s := strings.TrimSpace(raw)
	if s == "" {
		return model.Errorf(model.CodeBadRequest, "%s 不能为空", field)
	}
	if len(s) > maxProbeURLLength {
		return model.Errorf(model.CodeBadRequest, "%s 过长（上限 %d 字符）", field, maxProbeURLLength)
	}
	u, err := url.Parse(s)
	if err != nil || u.Hostname() == "" || strings.ContainsAny(s, " \t\r\n") {
		return model.Errorf(model.CodeBadRequest, "%s 须是完整的 http / https 地址", field)
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
		return nil
	}
	return model.Errorf(model.CodeBadRequest, "%s 须是完整的 http / https 地址", field)
}

// checkRequest 校验测速请求本身(范围、目标、参数写法、优先级),返回排队的档位。
func checkRequest(req model.ProbeRequest) (tier, error) {
	switch req.Scope {
	case model.ProbeAll:
	case model.ProbeGroup, model.ProbeNode, model.ProbeChain:
		if strings.TrimSpace(req.Target) == "" {
			return 0, model.Errorf(model.CodeBadRequest, "scope 为 %s 时须给出 target", req.Scope)
		}
	default:
		return 0, model.Errorf(model.CodeBadRequest, "scope 取值不对：%q", req.Scope)
	}
	if strings.TrimSpace(req.URL) != "" {
		if err := checkURL("url", req.URL); err != nil {
			return 0, err
		}
	}
	if req.TimeoutMs != 0 && (req.TimeoutMs < minTimeoutMs || req.TimeoutMs > maxTimeoutMs) {
		return 0, model.Errorf(model.CodeBadRequest, "timeoutMs 须在 %d–%d 之间", minTimeoutMs, maxTimeoutMs)
	}
	if _, err := parseAcceptStatus(req.AcceptStatus); err != nil {
		return 0, err
	}
	if req.Priority == "" {
		return tierInteractive, nil
	}
	t, ok := tierOf(req.Priority)
	if !ok {
		return 0, model.Errorf(model.CodeBadRequest, "priority 取值不对：%q", req.Priority)
	}
	return t, nil
}

// CheckSettings 校验并规整要保存的测速设置(去掉地址首尾空白与状态码写法里的空白),取值范围见包文档。
// 保存测速设置的接口与恢复备份(internal/backup)都用它,不合法时返回 bad_request,信息里写明是哪一项;
// 不夹值、不换默认值。
func CheckSettings(p settings.Probe) (settings.Probe, error) {
	p.URL = strings.TrimSpace(p.URL)
	p.DomesticURL = strings.TrimSpace(p.DomesticURL)
	p.AcceptStatus = canonicalStatus(p.AcceptStatus)
	if err := checkURL("url", p.URL); err != nil {
		return p, err
	}
	if err := checkURL("domesticUrl", p.DomesticURL); err != nil {
		return p, err
	}
	if _, err := parseAcceptStatus(p.AcceptStatus); err != nil {
		return p, err
	}
	type bound struct {
		field   string
		v, l, h int
	}
	for _, b := range []bound{
		{"timeoutMs", p.TimeoutMs, minTimeoutMs, maxTimeoutMs},
		{"concurrency", p.Concurrency, 1, maxConcurrency},
		{"reservedCritical", p.ReservedCritical, 0, maxConcurrency - 1},
		{"reservedInteractive", p.ReservedInteractive, 0, maxConcurrency - 1},
		{"minIntervalMs", p.MinIntervalMs, 0, maxMinIntervalMs},
		{"slowThresholdMs", p.SlowThresholdMs, 1, maxSlowThresholdMs},
		{"recheckDelaySec", p.RecheckDelaySec, minRecheckDelaySec, maxRecheckDelaySec},
	} {
		if b.v < b.l || b.v > b.h {
			return p, model.Errorf(model.CodeBadRequest, "%s 须在 %d–%d 之间", b.field, b.l, b.h)
		}
	}
	if p.ReservedCritical+p.ReservedInteractive > p.Concurrency-1 {
		return p, model.NewError(model.CodeBadRequest,
			"reservedCritical 与 reservedInteractive 之和不能超过 concurrency − 1（后台测速至少留 1 个名额）")
	}
	if p.BackgroundIntervalSec != 0 && (p.BackgroundIntervalSec < minBackgroundSec || p.BackgroundIntervalSec > maxBackgroundSec) {
		return p, model.Errorf(model.CodeBadRequest, "backgroundIntervalSec 须为 0（不做后台测速）或 %d–%d 之间", minBackgroundSec, maxBackgroundSec)
	}
	return p, nil
}
