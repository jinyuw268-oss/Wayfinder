package dns

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"wayfinder/internal/model"
	"wayfinder/internal/routing"
)

// 本文件把分流条目的匹配项换成 DNS 规则里的写法,并给 Predict 提供同样语义的比较。
// 换算用 routing 导出的 NormalizeDomain / NormalizeSuffix / NormalizeKeyword,与 routing 生成 route 规则时同一份:
// 内核比较前把查询名转成小写,却不改规则里的写法,所以规则里的域名要先规范成小写、去掉末尾的点、
// 非 ASCII 换成 Punycode;否则大写或中文写的条目在内核里永远不命中,DNS 与分流对同一个网站的判断就会不同。

// targetDomain 把推算对象的域名换成内核看到的查询名(与 routing 推算时的换算一致);写法不合法时按小写原样比较。
func targetDomain(d string) string {
	d = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(d)), ".")
	if n, ok := routing.NormalizeDomain(d); ok {
		return n
	}
	return d
}

// entryMatch 分流条目里进 DNS 规则的域名类匹配项(domain / domain_suffix / domain_keyword / domain_regex):
// 规范化并去重,写法不合法的项跳过;不合法的正则也不写(内核加载到它会整份配置失败)。规则集由调用方另行筛选。
func entryMatch(m model.RouteMatch) matchSet {
	var out matchSet
	for _, s := range m.Domains {
		if d, ok := routing.NormalizeDomain(s); ok && !slices.Contains(out.domains, d) {
			out.domains = append(out.domains, d)
		}
	}
	for _, s := range m.DomainSuffixes {
		if d, ok := routing.NormalizeSuffix(s); ok && !slices.Contains(out.suffixes, d) {
			out.suffixes = append(out.suffixes, d)
		}
	}
	for _, s := range m.DomainKeywords {
		if k := routing.NormalizeKeyword(s); k != "" && !slices.Contains(out.keywords, k) {
			out.keywords = append(out.keywords, k)
		}
	}
	for _, s := range m.DomainRegexes {
		if re, err := regexp.Compile(s); err == nil {
			out.regexes = append(out.regexes, re)
		}
	}
	return out
}

// matchesDomain 报告规范化后的查询名是否命中域名类项(各项之间为或),语义同内核:domain 精确相等;
// domain_keyword 为子串;domain_regex 对查询名做正则匹配;domain_suffix 见 suffixMatch。
func (m matchSet) matchesDomain(domain string) bool {
	if slices.Contains(m.domains, domain) {
		return true
	}
	if slices.ContainsFunc(m.suffixes, func(s string) bool { return suffixMatch(domain, s) }) {
		return true
	}
	if slices.ContainsFunc(m.keywords, func(k string) bool { return strings.Contains(domain, k) }) {
		return true
	}
	return slices.ContainsFunc(m.regexes, func(re *regexp.Regexp) bool { return re.MatchString(domain) })
}

// suffixMatch 内核 domain_suffix 的语义:"example.com" 命中它自己与全部子域名;".example.com" 只命中子域名。
func suffixMatch(domain, suffix string) bool {
	if strings.HasPrefix(suffix, ".") {
		return strings.HasSuffix(domain, suffix)
	}
	return domain == suffix || strings.HasSuffix(domain, "."+suffix)
}

// ruleSetDefined 报告规则集 name 能不能进 DNS 规则:routing 会把它写进 route.rule_set,且是 geosite
// (geoip 是 IP 段,不进 DNS)。routing 写进配置的条件是:名字是公共规则集的写法(只含小写字母、数字与
// ! @ . _ -,不超过 128 个字符,不含 ".."),并且 dir 下已有非空的「<名>.srs」。routing 不会定义的规则集
// 不能引用,否则内核找不到它、整份配置加载失败。
func ruleSetDefined(dir, name string) bool {
	kind, ok := routing.RuleSetKindOf(name)
	if !ok || kind != model.RuleSetGeosite || dir == "" || len(name) > 128 || strings.Contains(name, "..") {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || strings.IndexByte("!@._-", c) >= 0) {
			return false
		}
	}
	fi, err := os.Stat(filepath.Join(dir, name+".srs"))
	return err == nil && fi.Mode().IsRegular() && fi.Size() > 0
}
