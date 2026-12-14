package diagnose

import (
	"context"
	"encoding/json"
	"net/netip"
	"strings"

	mdns "github.com/miekg/dns"

	"wayfinder/internal/model"
	"wayfinder/internal/ports"
)

// clashDNSAnswer 内核管理接口 DNS 查询应答里的一条记录(字段取内核原样:experimental/clashapi/dns.go)。
type clashDNSAnswer struct {
	Name string `json:"name"`
	Type uint16 `json:"type"`
	TTL  uint32 `json:"TTL"`
	Data string `json:"data"`
}

// clashDNSReply 内核管理接口 /dns/query 的应答(只取我们要的字段);Status 为 DNS 应答码。
type clashDNSReply struct {
	Status int              `json:"Status"`
	Answer []clashDNSAnswer `json:"Answer"`
}

// clashResolve 经内核的 DNS 路由(Clash.DNSQuery)查询域名,按 strategy 取 A / AAAA。
// 应答码为 NXDOMAIN 或没有地址不算错误;其他应答码与读取失败返回 *model.Error,内核接口的错误原样返回。
func clashResolve(ctx context.Context, clash ports.Clash, name, strategy string) (dnsResult, error) {
	var res dnsResult
	for _, qtype := range queryTypes(strategy) {
		raw, err := clash.DNSQuery(ctx, name, mdns.TypeToString[qtype])
		if err != nil {
			return dnsResult{}, err
		}
		var reply clashDNSReply
		if err := json.Unmarshal(raw, &reply); err != nil {
			return dnsResult{}, model.Errorf(model.CodeInternal, "无法读取内核 DNS 应答：%s", err.Error())
		}
		if reply.Status != mdns.RcodeSuccess && reply.Status != mdns.RcodeNameError {
			return dnsResult{}, model.Errorf(model.CodeUnavailable, "内核 DNS 查询 %s 返回 %s", name, rcodeText(reply.Status))
		}
		res.addRcode(reply.Status)
		for _, a := range reply.Answer {
			data := strings.TrimSpace(a.Data)
			switch a.Type {
			case mdns.TypeA, mdns.TypeAAAA:
				if ip, err := netip.ParseAddr(data); err == nil {
					res.addAddr(mdns.TypeToString[a.Type], ip)
				}
			case mdns.TypeCNAME:
				res.answers = append(res.answers, "CNAME "+strings.TrimSuffix(data, "."))
			}
		}
	}
	return res, nil
}
