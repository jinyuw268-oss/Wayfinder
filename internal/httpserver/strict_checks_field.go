package httpserver

import (
	"context"
	"net"
	"net/http"
	"net/netip"
	"regexp"
	"strconv"

	"wayfinder/internal/strictchecks"
	"wayfinder/internal/strictprobe"
)

// StrictChecksFieldConfig is supplied only by a trusted local process
// assembly. IDs in this struct are opaque server-owned references, not
// addresses. No URL, target selector, or receipt can be supplied via HTTP.
type StrictChecksFieldConfig struct {
	Listen      string
	FixedTarget string
	Scope       func(device, node string) (compareOnly, allowed bool)
	Engine      *strictprobe.RoundEngine
	Evidence    *FieldEvidenceAdapter
}

var strictFieldTarget = regexp.MustCompile(`^[A-Za-z0-9_-]{1,96}$`)

func (c StrictChecksFieldConfig) Valid() bool {
	return StrictGatewayLoopback(c.Listen) && c.Engine != nil && strictFieldTarget.MatchString(c.FixedTarget)
}

func (c StrictChecksFieldConfig) directLoopback(r *http.Request) bool {
	local, _ := r.Context().Value(http.LocalAddrContextKey).(net.Addr)
	peer, port, err := net.SplitHostPort(r.RemoteAddr)
	ip, ipErr := netip.ParseAddr(peer)
	portNumber, portErr := strconv.ParseUint(port, 10, 16)
	return local != nil && local.Network() == "tcp" && local.String() == c.Listen &&
		err == nil && ipErr == nil && !ip.Is4In6() && ip.IsLoopback() &&
		portErr == nil && portNumber != 0 && !hasGatewayProxyHeader(r.Header)
}

func (h *strictChecksPreview) fieldResult(ctx context.Context, device string, run strictchecks.Run, worker *strictchecks.Worker) (strictchecks.View, error) {
	var complete bool
	defer func() {
		if !complete {
			h.coord.Invalidate(worker)
		}
	}()
	if !h.field.Valid() || worker == nil || run.Environment != strictchecks.Field {
		return strictchecks.View{}, strictchecks.ErrDenied
	}
	// "primary" selects measurement of this current pinned active instance,
	// not a failover operation. Pair actions have a separate, private owner.
	h.field.Evidence.arm(ctx, h.coord, device, run.RunID, worker, h.field.FixedTarget)
	if err := h.coord.MeasureNetwork(ctx, device, run.RunID, worker, h.field.Engine, "primary", h.field.FixedTarget); err != nil {
		return strictchecks.View{}, err
	}
	v, err := h.readField(ctx, device, run.RunID)
	complete = err == nil
	return v, err
}
