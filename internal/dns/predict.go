package dns

import (
	"context"

	"wayfinder/internal/kconfig"
	"wayfinder/internal/model"
	"wayfinder/internal/routing"
)

// Predict 推算 t 的域名查询会由哪类 DNS 回答,与本包生成的 dns.rules / dns.final 一致:
// Resolver 取 fakeip / direct / proxy / system(本地域名与私有地址反查交给路由器自己的 DNS;t 不带域名时为 none),
// Server 为回答它的服务器标签;命中 DNS 改写时 Resolver 为 rewrite、没有服务器,Answers 为改写回答的地址。
// 只推算,不发查询。diagnose 经函数字段调用它,改签名时两边一起改。
func Predict(ctx context.Context, in *kconfig.Input, t routing.Target) (model.DNSStep, error) {
	if t.Domain == "" {
		return model.DNSStep{Resolver: model.ResolverNone}, nil
	}
	plan, err := buildPlan(ctx, in)
	if err != nil {
		return model.DNSStep{}, err
	}
	t.Domain = targetDomain(t.Domain)
	if r, ok := plan.rewriteFor(t.Domain); ok {
		return plan.rewriteAnswer(r), nil
	}
	// 最后一个落点是兜底,匹配所有查询;前面的落点按顺序取第一个命中的。
	last := len(plan.steps) - 1
	for _, step := range plan.steps[:last] {
		matched, err := stepMatches(ctx, in, step, t)
		if err != nil {
			return model.DNSStep{}, err
		}
		if matched {
			return plan.answer(step), nil
		}
	}
	return plan.answer(plan.steps[last]), nil
}

// answer 一个落点的推算结论。多上游时 Server 为该类首个上游的标签(实际由竞速中先给出成功应答的上游回答)。
// 拒绝落点返回空应答,没有服务器回答,Resolver 为 none。
func (p *dnsPlan) answer(step resolveStep) model.DNSStep {
	switch {
	case step.lan:
		return model.DNSStep{Resolver: model.ResolverSystem, Server: tagDNSLAN}
	case step.reject:
		return model.DNSStep{Resolver: model.ResolverNone}
	case step.class == classProxy && p.fakeIP:
		return model.DNSStep{Resolver: model.ResolverFakeIP, Server: kconfig.TagDNSFakeIP}
	case step.class == classProxy:
		return model.DNSStep{Resolver: model.ResolverProxy, Server: kconfig.TagDNSProxy}
	case step.class == classNode:
		return model.DNSStep{Resolver: model.ResolverDirect, Server: kconfig.TagDNSNode}
	default:
		return model.DNSStep{Resolver: model.ResolverDirect, Server: kconfig.TagDNSDirect}
	}
}

// stepMatches 报告 t.Domain(已规范化)是否命中该落点,匹配语义与生成的规则一致:域名类项任一命中,
// 或任一规则集命中(规则集经 routing.InRuleSet 判断,它的错误原样返回)。
func stepMatches(ctx context.Context, in *kconfig.Input, step resolveStep, t routing.Target) (bool, error) {
	if step.match.matchesDomain(t.Domain) {
		return true, nil
	}
	for _, rs := range step.match.ruleSets {
		ok, err := inRuleSet(ctx, in, rs, t)
		if err != nil || ok {
			return ok, err
		}
	}
	return false, nil
}
