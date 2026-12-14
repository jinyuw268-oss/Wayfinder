package kconfig

import (
	"fmt"
	"strings"

	C "github.com/sagernet/sing-box/constant"

	"wayfinder/internal/model"
)

// 整体校验,编码之后在 JSON 上做:
//
//   - 标签唯一:outbounds 与 endpoints 合在一起唯一,inbounds、dns.servers、route.rule_set 各自唯一;每项都要有标签;
//   - 引用可达:selector / urltest 的 outbounds 与 default;任何对象里的 detour(入站对象自身的 detour 指入站,
//     其余位置指出站)与 download_detour、external_ui_download_detour;route.rules[] 的 outbound / inbound / rule_set
//     (含 logical 规则嵌套的 rules)与 resolve 动作的 server,route.final;dns.rules[] 的 server / inbound / outbound /
//     rule_set,dns.final;tun 入站的 route_address_set / route_exclude_address_set;任何位置的 domain_resolver
//     (字符串或 {server: …})与 route.default_domain_resolver;
//   - 出站之间(成员、default、detour)不得循环依赖,上游启动时同样会拒绝。
//
// 不通过时返回 bad_request,消息写明哪个对象引用了什么不存在的东西。

// maxProblems 错误消息里最多列出的问题数。
const maxProblems = 5

type refKind int

const (
	refOutbound refKind = iota // 出站或 endpoint
	refInbound
	refDNSServer
	refRuleSet
	refKinds
)

// missing 「引用了不存在的…」里的对象名。
func (k refKind) missing() string {
	switch k {
	case refOutbound:
		return "不存在的出站"
	case refInbound:
		return "不存在的入站"
	case refDNSServer:
		return "不存在的 DNS 服务器"
	default:
		return "不存在的规则集"
	}
}

// duplicate 「…标签重复」里的对象名。
func (k refKind) duplicate() string {
	switch k {
	case refOutbound:
		return "出站 / endpoint "
	case refInbound:
		return "入站"
	case refDNSServer:
		return "DNS 服务器"
	default:
		return "规则集"
	}
}

type validator struct {
	tags     [refKinds]map[string]bool
	problems []string
}

func validateConfig(doc map[string]any) error {
	v := &validator{}
	for i := range v.tags {
		v.tags[i] = map[string]bool{}
	}
	dns := objectAt(doc["dns"])
	route := objectAt(doc["route"])
	v.collect(refOutbound, "outbounds", objectsAt(doc["outbounds"]))
	v.collect(refOutbound, "endpoints", objectsAt(doc["endpoints"]))
	v.collect(refInbound, "inbounds", objectsAt(doc["inbounds"]))
	v.collect(refDNSServer, "dns.servers", objectsAt(dns["servers"]))
	v.collect(refRuleSet, "route.rule_set", objectsAt(route["rule_set"]))

	for _, o := range objectsAt(doc["outbounds"]) {
		label := fmt.Sprintf("出站 %q", stringAt(o["tag"]))
		switch stringAt(o["type"]) {
		case C.TypeSelector, C.TypeURLTest:
			v.refs(label, "outbounds", o["outbounds"], refOutbound)
			v.refs(label, "default", o["default"], refOutbound)
		}
		v.walk(label, "", o, false)
	}
	for _, e := range objectsAt(doc["endpoints"]) {
		v.walk(fmt.Sprintf("endpoint %q", stringAt(e["tag"])), "", e, false)
	}
	for _, in := range objectsAt(doc["inbounds"]) {
		label := fmt.Sprintf("入站 %q", stringAt(in["tag"]))
		if stringAt(in["type"]) == C.TypeTun {
			v.refs(label, "route_address_set", in["route_address_set"], refRuleSet)
			v.refs(label, "route_exclude_address_set", in["route_exclude_address_set"], refRuleSet)
		}
		v.walk(label, "", in, true)
	}
	for _, s := range objectsAt(dns["servers"]) {
		v.walk(fmt.Sprintf("DNS 服务器 %q", stringAt(s["tag"])), "", s, false)
	}
	for _, rs := range objectsAt(route["rule_set"]) {
		v.walk(fmt.Sprintf("规则集 %q", strings.Join(stringsAt(rs["tag"]), ",")), "", rs, false)
	}
	v.rules("route.rules", objectsAt(route["rules"]), false)
	v.refs("route", "final", route["final"], refOutbound)
	v.rules("dns.rules", objectsAt(dns["rules"]), true)
	v.refs("dns", "final", dns["final"], refDNSServer)
	// 其余位置(route / dns 的其他键、experimental 等)按通用规则查 detour 与 domain_resolver。
	for _, key := range sortedKeys(doc) {
		switch key {
		case "outbounds", "endpoints", "inbounds":
		case "dns":
			v.walk(key, "", without(dns, "servers", "rules"), false)
		case "route":
			v.walk(key, "", without(route, "rules", "rule_set"), false)
		default:
			v.walk(key, "", doc[key], false)
		}
	}
	if _, cycle := outboundGraph(doc).sorted(); cycle != nil {
		v.addf("出站之间循环依赖：%s", strings.Join(cycle, " -> "))
	}
	return v.result()
}

func (v *validator) addf(format string, args ...any) {
	v.problems = append(v.problems, fmt.Sprintf(format, args...))
}

func (v *validator) collect(kind refKind, list string, items []map[string]any) {
	for i, it := range items {
		tags := stringsAt(it["tag"])
		if len(tags) == 0 {
			v.addf("%s[%d] 缺少标签", list, i)
			continue
		}
		for _, tag := range tags {
			switch {
			case tag == "":
				v.addf("%s[%d] 缺少标签", list, i)
			case v.tags[kind][tag]:
				v.addf("%s标签重复：%q", kind.duplicate(), tag)
			default:
				v.tags[kind][tag] = true
			}
		}
	}
}

// refs 检查 val(字符串或字符串数组)里的每个标签都存在。
func (v *validator) refs(label, field string, val any, kind refKind) {
	for _, tag := range stringsAt(val) {
		if tag != "" && !v.tags[kind][tag] {
			v.addf("%s 的 %s 引用了%s %q", label, field, kind.missing(), tag)
		}
	}
}

// walk 在 val 里逐层查 detour 与 domain_resolver;inboundTop 为 true 时 val 是入站对象本身。
func (v *validator) walk(label, path string, val any, inboundTop bool) {
	switch x := val.(type) {
	case map[string]any:
		for _, k := range sortedKeys(x) {
			p := k
			if path != "" {
				p = path + "." + k
			}
			switch k {
			case "detour":
				kind := refOutbound
				if inboundTop {
					kind = refInbound
				}
				v.refs(label, p, x[k], kind)
			case "download_detour", "external_ui_download_detour":
				v.refs(label, p, x[k], refOutbound)
			case "domain_resolver", "default_domain_resolver":
				server := x[k]
				if m, ok := server.(map[string]any); ok {
					server = m["server"]
				}
				v.refs(label, p, server, refDNSServer)
			default:
				v.walk(label, p, x[k], false)
			}
		}
	case []any:
		for i, it := range x {
			v.walk(label, fmt.Sprintf("%s[%d]", path, i), it, false)
		}
	}
}

// rules 检查分流规则或 DNS 规则(含 logical 规则嵌套的 rules)里的引用。
func (v *validator) rules(prefix string, rules []map[string]any, dns bool) {
	for i, r := range rules {
		label := fmt.Sprintf("%s[%d]", prefix, i)
		v.refs(label, "inbound", r["inbound"], refInbound)
		v.refs(label, "outbound", r["outbound"], refOutbound)
		v.refs(label, "rule_set", r["rule_set"], refRuleSet)
		if dns || stringAt(r["action"]) == C.RuleActionTypeResolve {
			v.refs(label, "server", r["server"], refDNSServer)
		}
		v.rules(label+".rules", objectsAt(r["rules"]), dns)
	}
}

func (v *validator) result() error {
	if len(v.problems) == 0 {
		return nil
	}
	shown := v.problems
	if len(shown) > maxProblems {
		shown = shown[:maxProblems]
	}
	msg := "内核配置校验不通过：" + strings.Join(shown, "；")
	if n := len(v.problems); n > maxProblems {
		msg += fmt.Sprintf("；等共 %d 处", n)
	}
	return model.NewError(model.CodeBadRequest, msg)
}

// without 返回去掉若干键的浅拷贝。
func without(m map[string]any, keys ...string) map[string]any {
	out := make(map[string]any, len(m))
	for k, val := range m {
		out[k] = val
	}
	for _, k := range keys {
		delete(out, k)
	}
	return out
}
