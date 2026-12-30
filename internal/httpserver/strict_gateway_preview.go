package httpserver

import (
	"context"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"wayfinder/internal/apiregistry"
	"wayfinder/internal/model"
	"wayfinder/internal/strictchecks"
)

type StrictGatewaySource interface {
	// Must pin the current target and fail closed before invoking use. The
	// callback shall do in-memory work only and serve no unpinned data.
	WithSnapshot(context.Context, string, func(strictchecks.PassiveGatewaySnapshot) error) error
}

type StrictGatewayPreviewConfig struct {
	// Listen must equal the actual precise loopback listener address. Empty,
	// wildcard, names, private LAN IPs and reverse proxies are not accepted.
	Listen string
	Source StrictGatewaySource
}

const strictGatewayPattern = "GET " + apiregistry.BasePath + "/strict-devices/{id}/checks/gateway"

func StrictGatewayLoopback(listen string) bool {
	ap, err := netip.ParseAddrPort(listen)
	return err == nil && ap.Addr().Zone() == "" && !ap.Addr().Is4In6() &&
		ap.Addr().IsLoopback() && ap.Port() != 0 && ap.String() == listen
}

func strictGatewayPreview(c StrictGatewayPreviewConfig) http.Handler {
	s := &strictChecksPreview{origin: "http://" + c.Listen, host: c.Listen, scheme: "http", now: time.Now, buckets: make(map[string]strictCheckBucket)}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		id := r.PathValue("id")
		local, _ := r.Context().Value(http.LocalAddrContextKey).(net.Addr)
		if r.Method != http.MethodGet || !strictCheckDeviceID.MatchString(id) ||
			r.URL.Path != strictCheckURLPrefix+id+"/checks/gateway" ||
			r.URL.RawPath != "" || r.URL.Opaque != "" || r.URL.RawQuery != "" || r.URL.ForceQuery {
			s.writeError(w, r, model.CodeNotFound, "网关快照不可用")
			return
		}
		peer, port, splitErr := net.SplitHostPort(r.RemoteAddr)
		addr, peerErr := netip.ParseAddr(peer)
		portNum, portErr := strconv.ParseUint(port, 10, 16)
		if local == nil || local.Network() != "tcp" || local.String() != c.Listen ||
			splitErr != nil || peerErr != nil || addr.Is4In6() || !addr.IsLoopback() || portErr != nil || portNum == 0 ||
			hasGatewayProxyHeader(r.Header) || !s.sameOrigin(r) {
			s.writeError(w, r, model.CodeForbidden, "网关快照仅限本地同源")
			return
		}
		if r.ContentLength != 0 || len(r.TransferEncoding) != 0 || (r.Body != nil && r.Body != http.NoBody) {
			s.writeError(w, r, model.CodeBadRequest, "不接受快照请求体")
			return
		}
		a, ok := apiregistry.CurrentAuthenticator().(strictCheckSessionAuth)
		if !ok {
			s.writeError(w, r, model.CodeUnavailable, "快照鉴权未就绪")
			return
		}
		principal, pin, err := a.PrepareStrictCheckSession(r)
		if err != nil || principal == "" || pin == nil {
			s.writeError(w, r, model.CodeUnauthorized, "需要有效面板会话")
			return
		}
		if !s.allow(principal, http.MethodGet) {
			w.Header().Set("Retry-After", "60")
			s.writeError(w, r, model.CodeTooManyRequests, "快照请求过多")
			return
		}
		ctx := r.Context()
		var val strictchecks.PassiveGatewaySnapshot
		ok = false
		err = c.Source.WithSnapshot(ctx, id, func(sample strictchecks.PassiveGatewaySnapshot) error {
			return pin(ctx, func() error {
				if ok || ctx.Err() != nil || !validGatewaySnapshot(sample) {
					return strictchecks.ErrDenied
				}
				ok, val = true, sample
				return nil
			})
		})
		if !ok || err != nil || ctx.Err() != nil {
			s.writeError(w, r, model.CodeNotFound, "网关快照不可用")
			return
		}
		// Response has neither client-controlled data nor live routing effects.
		_ = apiregistry.OK(w, val)
	})
}

func validGatewaySnapshot(s strictchecks.PassiveGatewaySnapshot) bool {
	if local := s.LocalProtection; local != nil {
		if s.Admission != "not_recorded" || (local.State != "blocked" && local.State != "paused") {
			return false
		}
	}
	t, err := time.Parse(time.RFC3339Nano, s.SampledAt)
	return err == nil && !t.IsZero() && s.SampledAt == t.UTC().Format(time.RFC3339Nano) &&
		s.Version == 1 && s.Network == "not_tested" &&
		(s.Admission == "not_recorded" || (s.Admission == "lease_recorded" && s.GuardRecorded))
}

func hasGatewayProxyHeader(h http.Header) bool {
	for k := range h {
		k = strings.ToLower(k)
		if k == "forwarded" || k == "via" || k == "x-real-ip" || k == "true-client-ip" ||
			strings.HasPrefix(k, "x-forwarded-") || strings.HasPrefix(k, "cf-") || strings.HasPrefix(k, "proxy-") {
			return true
		}
	}
	return false
}
