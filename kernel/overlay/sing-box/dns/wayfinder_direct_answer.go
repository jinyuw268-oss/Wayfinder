package dns

import (
	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/common/wfdirect"

	mDNS "github.com/miekg/dns"
)

// wayfinderObserveDirectAnswer 把应答交给直连应答放行(补丁 0110 接在 recordReverseMapping 开头)。Exchange 与
// ExchangeAsync 成功后、应答交回客户端之前都经过这里;内核自用的 Lookup 不经过。
func wayfinderObserveDirectAnswer(response *mDNS.Msg, transport adapter.DNSTransport) {
	if response == nil || transport == nil {
		return
	}
	wfdirect.Observe(transport.Tag(), response)
}
