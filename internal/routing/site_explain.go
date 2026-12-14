package routing

import (
	"context"

	"wayfinder/internal/kconfig"
	"wayfinder/internal/siteexplain"
)

// explainWatchedSite 把常用网站检测的目标交给 Explain。来源终端原样带上，调用方保持为零。
func explainWatchedSite(ctx context.Context, in *kconfig.Input, q siteexplain.Query) (siteexplain.Choice, error) {
	d, err := Explain(ctx, in, Target{
		Domain: q.Domain, IP: q.IP, Port: q.Port, Network: q.Network,
		SourceIP: q.SourceIP, SourceMAC: q.SourceMAC, SourceHostname: q.SourceHostname,
	})
	if err != nil {
		return siteexplain.Choice{}, err
	}
	return siteexplain.Choice{Exit: d.Exit, ExitTag: d.ExitTag, Reject: d.Reject}, nil
}
