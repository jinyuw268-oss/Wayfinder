package outbound

import (
	"context"
	"time"

	C "github.com/sagernet/sing-box/constant"

	"wayfinder/internal/model"
	"wayfinder/internal/noderate"
	"wayfinder/internal/ports"
	"wayfinder/internal/settings"
)

// 上游 urltest 的默认检查间隔(C.DefaultURLTestInterval)与默认切换容差(上游在 urltest 组里写定为 50 毫秒)。
const (
	defaultIntervalSec = int(C.DefaultURLTestInterval / time.Second)
	defaultToleranceMs = 50
)

// effectiveProbe 组的生效测速参数:URL / AcceptStatus / TimeoutMs 未设置时沿用全局测速设置;
// urltest 与故障转移组(自动页签是 urltest)的检查间隔未设置时沿用全局后台测速间隔
// (为 0 即不做后台测速时取上游默认 180 秒,不足 10 秒按 10 秒),切换容差未设置时取上游默认 50 毫秒。
func effectiveProbe(g *model.Group, global settings.Probe) model.ProbeParams {
	p := g.Probe
	if p.URL == "" {
		p.URL = global.URL
	}
	if p.AcceptStatus == "" {
		p.AcceptStatus = global.AcceptStatus
	}
	if p.TimeoutMs == 0 {
		p.TimeoutMs = global.TimeoutMs
	}
	if g.Type != model.GroupSelector {
		if p.IntervalSec == 0 {
			p.IntervalSec = defaultIntervalSec
			if global.BackgroundIntervalSec > 0 {
				p.IntervalSec = min(max(global.BackgroundIntervalSec, minIntervalSec), maxIntervalSec)
			}
		}
		if p.ToleranceMs == 0 {
			p.ToleranceMs = defaultToleranceMs
		}
	}
	return p
}

// latestProbes 按显示名取最近的测速结果;Prober 未接线时返回 nil(调用方一律按 untested)。
func latestProbes(ctx context.Context, names []string) map[string]model.NodeProbe {
	prober, err := ports.Use[ports.Prober](ctx)
	if err != nil || len(names) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(names))
	uniq := make([]string, 0, len(names))
	for _, n := range names {
		if !seen[n] {
			seen[n] = true
			uniq = append(uniq, n)
		}
	}
	return prober.Latest(uniq)
}

func probeOf(probes map[string]model.NodeProbe, name string) model.NodeProbe {
	if p, ok := probes[name]; ok && p.Status != "" {
		return p
	}
	return model.NodeProbe{Status: model.NodeUntested}
}

// alive 报告该状态是否算可用(良好或延迟偏高)。
func alive(s model.NodeStatus) bool {
	return s == model.NodeOK || s == model.NodeSlow
}

func nodeNames(defs []ports.NodeDefinition) []string {
	out := make([]string, len(defs))
	for i, d := range defs {
		out[i] = d.Node.Name
	}
	return out
}

// nodeViews 节点的接口视图(不含凭据),测速状态取 probes。
func nodeViews(doc *settings.Document, defs []ports.NodeDefinition, probes map[string]model.NodeProbe) []model.Node {
	out := make([]model.Node, len(defs))
	for i, d := range defs {
		n := d.Node
		n.Probe = probeOf(probes, n.Name)
		n.Rate = noderate.RateForNode(doc, n)
		out[i] = n
	}
	return out
}
