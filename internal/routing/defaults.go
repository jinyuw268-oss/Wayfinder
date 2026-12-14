package routing

import (
	"slices"

	"wayfinder/internal/model"
	"wayfinder/internal/settings"
)

// defaultExit 默认条目的出口去向。
type defaultExit int

const (
	viaDirect defaultExit = iota
	viaProxy
	viaReject
)

// defaultEntry 一条默认分流条目(内置)。规则集名都在上游 rule-set 分支的文件列表里核对过(2026-11-01)。
type defaultEntry struct {
	id, name string
	exit     defaultExit
	enabled  bool
	sets     []string
}

// defaultEntries 默认分流条目,顺序即优先级:私有域名直连在最前;广告拦截默认关闭(误拦会让网站打不开,
// 由用户自行开启);海外常用服务走代理;国内网站直连;测速站点放在国内网站之后,国内测速仍直连;
// 国外网站走代理;国内 IP 放在最后,只在目标 IP 已知(不是 FakeIP)时起作用。
var defaultEntries = []defaultEntry{
	{"private", "私有网络", viaDirect, true, []string{"geosite-private"}},
	{"ads", "广告拦截", viaReject, false, []string{"geosite-category-ads-all"}},
	{"ai", "AI 服务", viaProxy, true, []string{"geosite-category-ai-!cn"}},
	{"google", "谷歌", viaProxy, true, []string{"geosite-google"}},
	{"telegram", "Telegram", viaProxy, true, []string{"geosite-telegram"}},
	{"social", "社交媒体", viaProxy, true, []string{"geosite-category-social-media-!cn"}},
	{"media", "国外媒体", viaProxy, true, []string{
		"geosite-youtube", "geosite-netflix", "geosite-disney", "geosite-hbo",
		"geosite-primevideo", "geosite-spotify", "geosite-twitch",
	}},
	{"dev", "开发者站点", viaProxy, true, []string{"geosite-github", "geosite-category-dev"}},
	{"cn", "国内网站", viaDirect, true, []string{"geosite-cn"}},
	{"speedtest", "测速站点", viaProxy, true, []string{"geosite-category-speedtest"}},
	{"global", "国外网站", viaProxy, true, []string{"geosite-geolocation-!cn"}},
	{"cn-ip", "国内 IP", viaDirect, true, []string{"geoip-cn"}},
}

// defaultRuleSetUpdate 规则集默认每天 04:30(面板时区)更新:上游每天发布一次,凌晨用网最少。
var defaultRuleSetUpdate = model.AutoUpdate{Enabled: true, Mode: model.UpdateDaily, At: "04:30"}

// routingDefaults 目标分流的出厂默认值。代理类条目与兜底出口指向首个自动择优(urltest)组,没有就首个组;
// 一个组都没有时代理类条目先关闭、出口暂填直连,兜底也是直连。其余默认值:
//   - 入口黑名单:除私有与保留地址外都进内核,由 route.rules 判定,旁路由上最可预期;
//   - 订阅和节点站点直连开启:拉取订阅与连接节点不绕经代理,代理断了也能更新订阅;
//   - 直连不进内核关闭:每条连接都经内核,终端策略与连接列表完整;需要省 CPU 时由用户开启;
//   - 规则集用默认来源(官方地址,失败换 jsDelivr 镜像),每天定时更新。
func routingDefaults(doc *settings.Document) {
	proxy, haveProxy := defaultProxyGroup(doc.Groups)
	direct := model.ExitRef{Kind: model.RefDirect}
	entries := make([]model.RoutingEntry, 0, len(defaultEntries))
	for _, d := range defaultEntries {
		e := model.RoutingEntry{ID: d.id, Name: d.name, Builtin: true, Enabled: d.enabled, Exit: direct,
			Match: model.RouteMatch{RuleSets: slices.Clone(d.sets)}}
		switch d.exit {
		case viaReject:
			e.Exit = model.ExitRef{Kind: model.RefReject}
		case viaProxy:
			if haveProxy {
				e.Exit = proxy
			} else {
				e.Enabled = false
			}
		}
		entries = append(entries, e)
	}
	fallback := direct
	if haveProxy {
		fallback = proxy
	}
	doc.Routing = settings.Routing{
		EntryMode:               model.EntryBlacklist,
		Entries:                 entries,
		Fallback:                fallback,
		SubscriptionSitesDirect: true,
		RuleSetUpdate:           defaultRuleSetUpdate,
	}
}

// defaultProxyGroup 代理类默认条目用的组:首个 urltest 组,没有就首个组。
func defaultProxyGroup(groups []model.Group) (model.ExitRef, bool) {
	for _, g := range groups {
		if g.Type == model.GroupURLTest {
			return model.ExitRef{Kind: model.RefGroup, ID: g.ID}, true
		}
	}
	if len(groups) > 0 {
		return model.ExitRef{Kind: model.RefGroup, ID: groups[0].ID}, true
	}
	return model.ExitRef{}, false
}

func terminalsDefaults(doc *settings.Document) { doc.Terminals = []model.TerminalPolicy{} }

func chainsDefaults(doc *settings.Document) { doc.Chains = []model.Chain{} }
