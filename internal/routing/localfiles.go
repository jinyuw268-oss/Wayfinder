package routing

import (
	"context"
	"encoding/json"
	"net/netip"
	"path/filepath"

	C "github.com/sagernet/sing-box/constant"

	"wayfinder/internal/kconfig"
)

// localFiles kconfig.FileProducer「routing.local-files」:随节点变化的本地规则集文件(直连名单的域名与 IP、节点专用 DNS
// 的域名、入口旁路的节点 IP)。与 routing.route 分段用同一份输入,配置引用的标签与这里写出的文件一一对应;内核管理在
// 检查与启动内核、热替换出站之前写出它们,内核按文件变化重新加载(写入改名后约 100 毫秒),节点变了不必重新部署。
type localFiles struct{}

func (localFiles) Name() string { return "routing.local-files" }

func (localFiles) Files(ctx context.Context, in *kconfig.Input) ([]kconfig.File, error) {
	s, err := buildLocalSets(ctx, in)
	if err != nil {
		return nil, err
	}
	var out []kconfig.File
	add := func(tag string, domains []string, cidrs []netip.Prefix) {
		out = append(out, kconfig.File{Path: localRuleSetPath(in.Paths.KernelDir, tag), Content: localRuleSetContent(domains, cidrs)})
	}
	if s.Direct {
		add(TagLocalDirectDomain, s.DirectDomains, nil)
		add(TagLocalDirectIP, nil, s.DirectCIDRs)
	}
	if s.NodeDNS {
		add(TagLocalNodeDNS, s.NodeDNSDomains, nil)
	}
	if s.NodeBypass {
		add(TagLocalNodeBypass, nil, s.NodeBypassCIDRs)
	}
	return out, nil
}

// localRuleSetPath 本地规则集文件:内核工作目录下的「<标签>.json」(source 格式,按扩展名也认得出)。
func localRuleSetPath(kernelDir, tag string) string {
	return filepath.Join(kernelDir, tag+".json")
}

// localRuleSetFile 本地规则集文件的内容(上游 source 格式)。DNS 规则引用的文件只放域名:引用的规则集里一旦有 IP 段,
// 内核就要换成按应答地址匹配的旧做法,运行中改出这样的内容会被拒绝(保留旧规则)。
type localRuleSetFile struct {
	Version int             `json:"version"`
	Rules   []localRuleItem `json:"rules"`
}

type localRuleItem struct {
	Domain []string `json:"domain,omitempty"`
	IPCIDR []string `json:"ip_cidr,omitempty"`
}

// localRuleSetContent 一份本地规则集文件:域名(精确)与 IP 段各一条规则;都没有时是一份没有规则的规则集,什么都不命中
// (不写空条件的规则:那会命中一切)。
func localRuleSetContent(domains []string, cidrs []netip.Prefix) []byte {
	f := localRuleSetFile{Version: C.RuleSetVersionCurrent, Rules: []localRuleItem{}}
	if len(domains) > 0 {
		f.Rules = append(f.Rules, localRuleItem{Domain: domains})
	}
	if len(cidrs) > 0 {
		f.Rules = append(f.Rules, localRuleItem{IPCIDR: prefixTexts(cidrs)})
	}
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		panic(err) // 只有字符串与整数,编码不会失败
	}
	return append(b, '\n')
}
