//go:build linux

package runtime

import (
	"context"
	"regexp"
	"strings"
	"time"

	"wayfinder/internal/buildinfo"
	"wayfinder/internal/model"
	"wayfinder/internal/strictproxy"
)

// Only this projected text goes to the preview and download. Never serialize
// the diagnostic input, device records, audit entries or upstream errors.
type ownerReport struct {
	Text string `json:"text"`
}

var reportVersion = regexp.MustCompile(`^(?:dev|[0-9]{1,5}\.[0-9]{1,5}\.[0-9]{1,5}(?:-dev\.[0-9]{14}|-rc\.?[0-9]{1,4})?)(?:\+|$)`)

func supportReport(ctx context.Context, d ownerDiagnostics) ownerReport {
	state, err := strictproxy.ProductReadStatus(ctx)
	if err != nil {
		state = model.StrictDeviceList{}
	}
	return makeOwnerReport(d, state, buildinfo.Version, time.Now().UTC())
}

func reportGuard(s model.StrictDeviceList, now time.Time) string {
	if !s.Supported || len(s.Devices) == 0 || len(s.Devices) > 512 {
		return "未核实"
	}
	healthy := s.GuardHealthy
	for _, d := range s.Devices {
		if d.LastCheck == nil || d.LastCheck.After(now) || now.Sub(*d.LastCheck) > 2*time.Minute {
			return "未核实"
		}
		switch d.State {
		case model.StrictBlocked, model.StrictReady, model.StrictPaused, model.StrictGuardOnly:
		default:
			return "未核实"
		}
		healthy = healthy && d.ResidentGuard
	}
	if !healthy {
		return "保护状态异常（guardUnhealthy）"
	}
	return "近期检查已确认"
}

func makeOwnerReport(d ownerDiagnostics, state model.StrictDeviceList, version string, now time.Time) ownerReport {
	const unknown = "未核实"
	v := strings.TrimSuffix(reportVersion.FindString(version), "+")
	if v == "" {
		v = unknown
	}
	stamp := func(raw string) string {
		t, e := time.Parse(time.RFC3339, raw)
		if e != nil || !d.ClockSane || t.After(now) || now.Sub(t) > 2*time.Minute || t.IsZero() {
			return unknown
		}
		return ownerStamp(t)
	}
	checked, protection := unknown, unknown
	if d.ClockSane {
		checked, protection = ownerStamp(now), reportGuard(state, now)
	}
	status := func(value string, names map[string]string) string {
		if text, ok := names[value]; ok {
			return text
		}
		return unknown
	}
	arm := "本次未启用"
	if d.Frozen {
		arm = "已冻结（remoteFrozen）"
	} else if d.Armed && len(d.Unavailable) == 0 {
		arm = "本次已启用"
	}
	connector := unknown
	if stamp(d.ConnectorAt) != unknown {
		connector = status(d.Connector, map[string]string{"observed": "本机报告就绪", "unavailable": "未就绪（unavailable）"})
	}
	rows := []string{
		"寻路管理服务支持报告",
		"服务版本 " + v,
		"生成时间 " + checked,
		"本机面板 " + status(d.Panel, map[string]string{"responding": "可用", "unavailable": "未响应（unavailable）"}),
		"代理内核 " + status(d.Kernel, map[string]string{"running": "运行中", "stopped": "已停止", "starting": "启动中",
			"stopping": "停止中", "failed": "异常（unavailable）", "missingExactUID": "缺少管理直连能力（unsupported）"}),
		"独立阻断 " + protection,
		"远程管理 " + arm,
		"回环入口 " + status(d.Ingress, map[string]string{"listening": "正在监听", "unreachable": "未响应（unavailable）"}),
		"连接器 " + connector,
		"近期身份验证 " + stamp(d.Access),
		"近期内层握手 " + stamp(d.Handshake),
		"近期授权读取回复 " + stamp(d.ScopedRead),
	}
	// Keep stage identifiers short and fixed even when a future dependency
	// supplies an unfamiliar name. A startup blocker supersedes arming.
	stages := map[string]string{
		"starting": "启动检查", "identity": "本机身份", "network": "独立直连", "access": "身份验证", "connector": "连接器",
		"reads": "本机读取", "feeds": "订阅来源", "strictJournal": "指定出口事务", "operations": "维护权限",
		"journal": "维护事务", "preview": "出口预览", "recovery": "独立恢复", "fixed": "固定诊断",
		"sessions": "手机会话", "ingress": "回环入口",
	}
	if len(d.Unavailable) != 0 {
		rows = append(rows, "远程服务保持关闭")
	}
	for _, id := range d.Unavailable {
		rows = append(rows, "故障阶段 "+status(id, stages)+"（localActionRequired）")
	}
	return ownerReport{Text: strings.Join(rows, "\n")}
}
