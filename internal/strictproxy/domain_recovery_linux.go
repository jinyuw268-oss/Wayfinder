//go:build linux

package strictproxy

import (
	"context"
	"strings"

	"wayfinder/internal/model"
	dp "wayfinder/internal/strictpolicy/domainpolicy"
)

// The original fixed operator selection must still be live. Do not kill,
// remove or assume away an old process when listing its namespace fails.
func (b *linuxBackend) domainRecoveryStopped(ctx context.Context, d model.StrictDevice) bool {
	if b == nil || b.ip == "" || !idPattern.MatchString(d.ID) || domainQueryOwner(ctx, dp.ActivationKey{Device: d.ID, ActiveNode: string(d.Exit.Kind) + ":" + d.Exit.ID}) == nil {
		return false
	}
	raw, e := command(ctx, "", b.ip, "netns", "list")
	if e != nil {
		return false
	}
	for _, line := range strings.Split(string(raw), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		if fields[0] == "wfpp-"+d.ID {
			return false
		}
		if fields[0] != "wfsp-"+d.ID {
			continue
		}
		pids, err := command(ctx, "", b.ip, "netns", "pids", fields[0])
		if err != nil || strings.TrimSpace(string(pids)) != "" {
			return false
		}
	}
	return domainContext(ctx)
}
