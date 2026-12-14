package routing

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/option"
)

// headlessMatch 按内核规则集(headless rule)的语义判断 et 是否命中:logical 规则按 and / or 组合;
// default 规则里网络、来源 IP 段各自须命中,目标地址一组(域名、后缀、关键字、正则、IP 段)任一命中,端口一组任一命中。
// 推算看不到的条件(进程、Wi-Fi、网卡、来源端口、DNS 查询类型)出现时按「未命中」处理。
func headlessMatch(r *option.HeadlessRule, et *evalTarget) bool {
	if r.Type == C.RuleTypeLogical {
		lr := &r.LogicalOptions
		hit := lr.Mode == C.LogicalTypeAnd
		for i := range lr.Rules {
			if headlessMatch(&lr.Rules[i], et) != hit {
				hit = !hit
				break
			}
		}
		return hit != lr.Invert
	}
	return defaultHeadlessMatch(&r.DefaultOptions, et) != r.DefaultOptions.Invert
}

func defaultHeadlessMatch(r *option.DefaultHeadlessRule, et *evalTarget) bool {
	if len(r.QueryType)+len(r.SourcePort)+len(r.SourcePortRange)+len(r.ProcessName)+len(r.ProcessPath)+
		len(r.ProcessPathRegex)+len(r.PackageName)+len(r.PackageNameRegex)+len(r.NetworkType)+
		len(r.WIFISSID)+len(r.WIFIBSSID)+len(r.DefaultInterfaceAddress) > 0 ||
		r.NetworkIsExpensive || r.NetworkIsConstrained ||
		r.NetworkInterfaceAddress != nil && r.NetworkInterfaceAddress.Size() > 0 {
		return false
	}
	if len(r.Network) > 0 && !slices.Contains(r.Network, et.network) {
		return false
	}
	if r.SourceIPSet != nil && (!et.srcIP.IsValid() || !r.SourceIPSet.Contains(et.srcIP)) {
		return false
	}
	hasDest := r.DomainMatcher != nil || r.AdGuardDomainMatcher != nil || r.IPSet != nil ||
		len(r.DomainKeyword) > 0 || len(r.DomainRegex) > 0
	if hasDest && !headlessDestination(r, et) {
		return false
	}
	if len(r.Port)+len(r.PortRange) > 0 && !headlessPort(r, et.port) {
		return false
	}
	return true
}

func headlessDestination(r *option.DefaultHeadlessRule, et *evalTarget) bool {
	if et.domain != "" {
		if r.DomainMatcher != nil && r.DomainMatcher.Match(et.domain) {
			return true
		}
		if r.AdGuardDomainMatcher != nil && r.AdGuardDomainMatcher.Match(et.domain) {
			return true
		}
		for _, s := range r.DomainRegex {
			if re := cachedRegexp(s); re != nil && re.MatchString(et.domain) {
				return true
			}
		}
	}
	if host := et.keywordHost(); host != "" {
		for _, k := range r.DomainKeyword {
			if strings.Contains(host, k) {
				return true
			}
		}
	}
	return et.ip.IsValid() && r.IPSet != nil && r.IPSet.Contains(et.ip)
}

// headlessPort 端口一组:port 列表或 "起:止" 写法的 port_range(起止可省略一端)。
func headlessPort(r *option.DefaultHeadlessRule, port uint16) bool {
	if port == 0 {
		return false
	}
	if slices.Contains(r.Port, port) {
		return true
	}
	for _, s := range r.PortRange {
		lo, hi, ok := strings.Cut(s, ":")
		if !ok {
			continue
		}
		a, b := uint64(0), uint64(0xffff)
		var err error
		if lo != "" {
			if a, err = strconv.ParseUint(lo, 10, 16); err != nil {
				continue
			}
		}
		if hi != "" {
			if b, err = strconv.ParseUint(hi, 10, 16); err != nil {
				continue
			}
		}
		if uint64(port) >= a && uint64(port) <= b {
			return true
		}
	}
	return false
}

// regexpCache 规则集里的正则按原文缓存编译结果;写法不合法的缓存为 nil(内核同样不会加载它)。
var regexpCache sync.Map

func cachedRegexp(s string) *regexp.Regexp {
	if v, ok := regexpCache.Load(s); ok {
		return v.(*regexp.Regexp)
	}
	re, err := regexp.Compile(s)
	if err != nil {
		re = nil
	}
	regexpCache.Store(s, re)
	return re
}
