package dns

import (
	"context"

	"github.com/miekg/dns"
	"github.com/sagernet/sing-box/adapter"
	C "github.com/sagernet/sing-box/constant"
)

// Read only the final reject path and completed upstream exchanges. Cache
// lookups, internal lookups and private device-in simulations have no receipt.
var wayfinderWriteObservation func(context.Context, *dns.Msg, int)

func wayfinderDoH(ctx context.Context, t adapter.DNSTransport, q, reply *dns.Msg) {
	if wayfinderWriteObservation == nil || t == nil || (t.Tag() != "wfs-dns" && t.Tag() != "pair-doh") || t.Type() != C.DNSTypeHTTPS ||
		q == nil || reply == nil || !reply.Response || reply.Truncated || reply.Rcode != dns.RcodeSuccess ||
		len(q.Question) != 1 || len(reply.Question) != 1 || q.Question[0] != reply.Question[0] {
		return
	}
	wayfinderWriteObservation(ctx, q, -1)
}

func wayfinderDenied(ctx context.Context, q *dns.Msg, rule int) {
	if wayfinderWriteObservation != nil && rule >= 0 && rule < 256 {
		wayfinderWriteObservation(ctx, q, rule)
	}
}
