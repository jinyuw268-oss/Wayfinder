package httpserver

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"wayfinder/internal/apiregistry"
	"wayfinder/internal/model"
	"wayfinder/internal/strictchecks"
)

const strictCheckURLPrefix = apiregistry.BasePath + "/strict-devices/"

var strictCheckDeviceID = regexp.MustCompile(`^[a-f0-9]{16}$`)
var strictCheckRunID = regexp.MustCompile(`^[A-Za-z0-9_-]{32}$`)

// StrictChecksBindingSource is an approved runtime adapter, not caller data.
// WithBinding must pin current identity, settings revision, node and instance
// for a bounded in-memory callback. No discovery, I/O, probe or fallback.
type StrictChecksBindingSource interface {
	WithBinding(context.Context, string, func(deviceID, activeNode string, revision, instance uint64) error) error
}

type StrictChecksPreviewConfig struct {
	Enabled bool
	// Field enables fixed measurements on an explicitly configured loopback listener.
	Field *StrictChecksFieldConfig
	// LocalOrigin is an operator-owned localhost or private address origin,
	// never inferred from Host, Forwarded, Origin or the HTTP body.
	LocalOrigin string
	Source      StrictChecksBindingSource
}

type strictCheckSessionAuth interface {
	PrepareStrictCheckSession(*http.Request) (string, func(context.Context, func() error) error, error)
}

type strictCheckPrincipalKey struct{}
type strictCheckTicket struct {
	principal string
	pin       func(context.Context, func() error) error
}

// strictCheckStaleSource optionally explains why a binding it issued no longer
// admits a check. It grants nothing.
type strictCheckStaleSource interface {
	ExplainBinding(ctx context.Context, device string, instance uint64) error
}

type strictCheckGate struct {
	source StrictChecksBindingSource
}

func (g strictCheckGate) PinLocal(ctx context.Context, id string, use func(strictchecks.Binding) error) error {
	ticket, ok := ctx.Value(strictCheckPrincipalKey{}).(strictCheckTicket)
	if !ok || ticket.principal == "" || ticket.pin == nil || g.source == nil || ctx.Err() != nil {
		return strictchecks.ErrDenied
	}
	called := false
	bindingResult := error(strictchecks.ErrDenied)
	sourceErr := g.source.WithBinding(ctx, id, func(device, active string, revision, instance uint64) error {
		if called {
			return strictchecks.ErrDenied
		}
		called = true
		bindingResult = ticket.pin(ctx, func() error {
			return use(strictchecks.Binding{Principal: ticket.principal, Device: device, ActiveNode: active, Config: revision, Instance: instance})
		})
		return bindingResult
	})
	if !called || (sourceErr != nil && !errors.Is(sourceErr, bindingResult)) {
		return strictchecks.ErrDenied
	}
	return bindingResult
}

type strictChecksPreview struct {
	origin, host, scheme string
	gate                 strictchecks.Gate
	coord                *strictchecks.Coordinator
	field                StrictChecksFieldConfig
	explain              strictCheckStaleSource
	now                  func() time.Time
	mu                   sync.Mutex
	buckets              map[string]strictCheckBucket
	reviews              map[string]strictReview
	runs                 map[string]strictRunRef
}

type strictCheckBucket struct {
	since                time.Time
	starts, reads, stops int
}

type strictCheckResponse = apiregistry.StrictCheckResponse

// NewStrictChecksPreview requires an explicit local field configuration.
// Measurements do not change configuration, routes, or admission.
func NewStrictChecksPreview(c StrictChecksPreviewConfig) http.Handler {
	return newStrictChecksPreview(c, time.Now)
}

func newStrictChecksPreview(c StrictChecksPreviewConfig, now func() time.Time) http.Handler {
	u, ok := strictCheckLocalOrigin(c.LocalOrigin)
	if !c.Enabled || !ok || c.Source == nil {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			http.NotFound(w, r)
		})
	}
	var gate strictchecks.Gate = strictCheckGate{source: c.Source}
	if c.Field == nil || !c.Field.Valid() || u.Host != c.Field.Listen {
		return http.NotFoundHandler()
	}
	field := *c.Field
	if field.Evidence != nil {
		live, ok := c.Source.(FieldLeaseSource)
		if !ok || field.Evidence.store == nil {
			return http.NotFoundHandler()
		}
		gate = fieldGate{live, field.Evidence, field.FixedTarget}
	}
	explain, _ := c.Source.(strictCheckStaleSource)
	return &strictChecksPreview{field: field, explain: explain,
		origin: c.LocalOrigin, scheme: u.Scheme, host: u.Host,
		gate: gate, coord: strictchecks.NewCoordinator(gate),
		now: now, buckets: make(map[string]strictCheckBucket),
	}
}

func strictCheckLocalOrigin(raw string) (*url.URL, bool) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") ||
		u.User != nil || u.Opaque != "" || u.Path != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" ||
		raw != u.Scheme+"://"+u.Host || len(raw) > 128 {
		return nil, false
	}
	host := u.Hostname()
	if host != "localhost" {
		ip, e := netip.ParseAddr(host)
		if e != nil || ip.Zone() != "" || (!ip.IsPrivate() && !ip.IsLoopback()) {
			return nil, false
		}
	}
	if p := u.Port(); p != "" {
		n, e := strconv.ParseUint(p, 10, 16)
		if e != nil || n == 0 || strconv.FormatUint(n, 10) != p {
			return nil, false
		}
	}
	return u, true
}

func strictCheckPath(r *http.Request) (device, run string, ok bool) {
	if r.URL.RawPath != "" || r.URL.Opaque != "" || r.URL.RawQuery != "" || r.URL.ForceQuery ||
		!strings.HasPrefix(r.URL.Path, strictCheckURLPrefix) || len(r.URL.Path) > 128 {
		return "", "", false
	}
	p := strings.Split(strings.TrimPrefix(r.URL.Path, strictCheckURLPrefix), "/")
	if (len(p) != 2 && len(p) != 3) || !strictCheckDeviceID.MatchString(p[0]) || p[1] != "checks" {
		return "", "", false
	}
	if len(p) == 2 && (r.Method == http.MethodPost || r.Method == http.MethodGet) {
		return p[0], "", true
	}
	if len(p) == 3 && strictCheckRunID.MatchString(p[2]) && (r.Method == http.MethodGet || r.Method == http.MethodDelete) {
		return p[0], p[2], true
	}
	return "", "", false
}

func (h *strictChecksPreview) sameOrigin(r *http.Request) bool {
	peer, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return false
	}
	ip, err := netip.ParseAddr(peer)
	if err != nil || (!ip.IsPrivate() && !ip.IsLoopback()) || r.Host != h.host {
		return false
	}
	if (r.TLS != nil) != (h.scheme == "https") ||
		(r.URL.Host != "" && (r.URL.Host != h.host || r.URL.Scheme != h.scheme)) {
		return false
	}
	client := r.Header.Values(apiregistry.ClientHeader)
	if len(client) != 1 || client[0] != apiregistry.ClientHeaderValue {
		return false
	}
	site := r.Header.Values("Sec-Fetch-Site")
	if len(site) > 1 || (len(site) == 1 && site[0] != "same-origin") {
		return false
	}
	origin := r.Header.Values("Origin")
	if len(origin) == 1 {
		return origin[0] == h.origin
	}
	// Browser GET can omit Origin. All changes require it.
	return len(origin) == 0 && r.Method == http.MethodGet
}

func (h *strictChecksPreview) allow(principal string, method string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	now := h.now()
	for p, b := range h.buckets {
		if !now.Before(b.since.Add(time.Minute)) || now.Before(b.since) {
			delete(h.buckets, p)
		}
	}
	b, saved := h.buckets[principal]
	if !saved {
		if len(h.buckets) >= 64 {
			return false
		}
		b.since = now
	}
	switch method {
	case http.MethodPost:
		if b.starts >= 12 {
			return false
		}
		b.starts++
	case http.MethodGet:
		if b.reads >= 120 {
			return false
		}
		b.reads++
	case http.MethodDelete:
		// Polling/starting cannot consume the independent cancellation budget.
		if b.stops >= 24 {
			return false
		}
		b.stops++
	default:
		return false
	}
	h.buckets[principal] = b
	return true
}

func (h *strictChecksPreview) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Referrer-Policy", "no-referrer")
	device, id, ok := strictCheckPath(r)
	if !ok {
		h.writeError(w, r, model.CodeNotFound, "检测不存在")
		return
	}
	if !h.sameOrigin(r) || (h.field.Valid() && !h.field.directLoopback(r)) {
		h.writeError(w, r, model.CodeForbidden, "仅限面板同源检测")
		return
	}
	if r.ContentLength != 0 || len(r.TransferEncoding) != 0 || (r.Body != nil && r.Body != http.NoBody) {
		h.writeError(w, r, model.CodeBadRequest, "不接受检测请求体")
		return
	}
	a, valid := apiregistry.CurrentAuthenticator().(strictCheckSessionAuth)
	if !valid {
		h.writeError(w, r, model.CodeUnavailable, "检测鉴权未就绪")
		return
	}
	var out any
	var status int
	principal, pin, err := a.PrepareStrictCheckSession(r)
	if err == nil {
		err = func() error {
			if !h.allow(principal, r.Method) {
				return model.NewError(model.CodeTooManyRequests, "检测请求过多")
			}
			ctx := context.WithValue(r.Context(), strictCheckPrincipalKey{}, strictCheckTicket{principal: principal, pin: pin})
			switch r.Method {
			case http.MethodPost:
				var admit func(strictchecks.Binding) bool
				var instance uint64
				if h.field.Scope != nil {
					instance = h.reviewedInstance(r.Header, principal, device)
					var err error
					admit, err = h.reviewedStart(r.Header, principal, device)
					if err != nil {
						return err
					}
				}
				run, worker, workerCtx, e := h.coord.StartScoped(ctx, device, strictchecks.Field, admit)
				if e != nil {
					if instance != 0 {
						return h.explained(ctx, device, instance, e)
					}
					return e
				}
				// Only the explicitly scoped production assembly returns a job.
				// Pass value bindings, never retain the request or its credentials.
				if h.field.Scope != nil {
					h.rememberRun(run.RunID, principal, device, instance)
					// Register the terminal challenge before exposing the handoff ID.
					h.field.Evidence.arm(ctx, h.coord, device, run.RunID, worker, h.field.FixedTarget)
					if ctx.Err() != nil || workerCtx.Err() != nil {
						h.coord.Invalidate(worker)
						return strictchecks.ErrDenied
					}
					work, stop := context.WithTimeout(context.WithoutCancel(ctx), 12*time.Second)
					stopWorker := context.AfterFunc(workerCtx, stop)
					go func() {
						defer stop()
						defer stopWorker()
						if measureErr := h.coord.MeasureNetwork(work, device, run.RunID, worker, h.field.Engine, "primary", h.field.FixedTarget); measureErr != nil && workerCtx.Err() == nil {
							h.coord.Invalidate(worker)
						}
					}()
					status = http.StatusAccepted
					out = strictCheckResponse{Run: run, State: strictchecks.Pending, NetworkVerdict: strictchecks.Unverified}
					return nil
				}
				v, e := h.fieldResult(ctx, device, run, worker)
				if e != nil {
					return e
				}
				status = http.StatusOK
				out = strictCheckViewResponse(v)
				return nil
			case http.MethodGet:
				if id == "" {
					if !h.field.Valid() || h.field.Scope == nil {
						return strictchecks.ErrDenied
					}
					var nonce [32]byte
					if _, err := rand.Read(nonce[:]); err != nil {
						return strictchecks.ErrDenied
					}
					review := hex.EncodeToString(nonce[:])
					e := h.gate.PinLocal(ctx, device, func(b strictchecks.Binding) error {
						compare, allowed := h.field.Scope(b.Device, b.ActiveNode)
						if !allowed || b.Principal != principal || b.Device != device || b.ActiveNode == "" || b.Config == 0 || b.Instance == 0 {
							return strictchecks.ErrDenied
						}
						if err := h.rememberReview(review, b, compare); err != nil {
							return err
						}
						out = apiregistry.StrictCheckScope{Review: review, Device: b.Device, Node: b.ActiveNode, Service: h.field.FixedTarget, CompareOnly: compare, WindowSeconds: int(strictchecks.MaxWindow / time.Second)}
						status = http.StatusOK
						return nil
					})
					if e != nil {
						return h.explained(ctx, device, 0, e)
					}
					return nil
				}
				v, e := h.readField(ctx, device, id)
				if e != nil {
					return h.explainedRun(ctx, id, principal, device, e)
				}
				status = http.StatusOK
				out = strictCheckViewResponse(v)
			case http.MethodDelete:
				if e := h.coord.Cancel(ctx, device, id); e != nil {
					return h.explainedRun(ctx, id, principal, device, e)
				}
				status = http.StatusNoContent
			default:
				return strictchecks.ErrDenied
			}
			return nil
		}()
	}
	// No locks are held while serializing or writing the browser response.
	if err != nil {
		var app *model.Error
		switch {
		case errors.Is(err, strictchecks.ErrBusy):
			h.writeError(w, r, model.CodeTooManyRequests, "已有检测或检测数已满")
		case errors.Is(err, strictchecks.ErrLeaseRevoked):
			h.writeError(w, r, model.CodeConflict, "租约已因健康检查失败撤销，本轮作废。设备恢复放行后请重新核对范围。")
		case errors.Is(err, strictchecks.ErrLeaseUnconfirmed):
			h.writeError(w, r, model.CodeConflict, "设备放行已撤销，本轮作废。设备恢复放行后请重新核对范围。")
		case errors.Is(err, strictchecks.ErrLeaseReplaced):
			h.writeError(w, r, model.CodeConflict, "续租时租约代次已变化，原检测范围和结果已失效。跨续租检测须在固定配置中启用原子租约（UseAtomicLease），请重新核对范围。")
		case errors.As(err, &app) && app.Code == model.CodeUnauthorized:
			h.writeError(w, r, model.CodeUnauthorized, "需要有效面板会话")
		case errors.As(err, &app) && app.Code == model.CodeUnavailable:
			h.writeError(w, r, model.CodeUnavailable, "检测暂不可用")
		case errors.As(err, &app) && app.Code == model.CodeTooManyRequests:
			w.Header().Set("Retry-After", "60")
			h.writeError(w, r, model.CodeTooManyRequests, "检测请求过多")
		default:
			// Wrong principal, device epoch, target and run are intentionally
			// indistinguishable; do not propagate provider details or log paths.
			h.writeError(w, r, model.CodeNotFound, "检测不存在")
		}
		return
	}
	if status == http.StatusNoContent {
		_ = apiregistry.NoContent(w)
		return
	}
	if status == 0 {
		h.writeError(w, r, model.CodeNotFound, "检测不存在")
		return
	}
	_ = apiregistry.WriteJSON(w, status, out)
}

func (h *strictChecksPreview) writeError(w http.ResponseWriter, r *http.Request, code model.ErrorCode, text string) {
	apiregistry.WriteError(w, r, model.NewError(code, text))
}

func strictCheckViewResponse(v strictchecks.View) strictCheckResponse {
	return strictCheckResponse{Run: v.Run, State: v.State, NetworkVerdict: v.NetworkVerdict, TerminalCorrelated: v.TerminalCorrelated, Gateway: v.Gateway, Terminal: v.Terminal, External: v.External}
}
