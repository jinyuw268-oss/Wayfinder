// Package httpserver 装配面板的 HTTP 服务:只遍历 apiregistry 的接口清单挂路由,
// 外加统一中间件(恢复、安全头、防跨站、限长、鉴权)与内嵌前端的静态文件服务。
// 新增功能不需要改动本包。
package httpserver

import (
	"context"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"strings"

	"wayfinder/internal/apiregistry"
	"wayfinder/internal/model"
	"wayfinder/internal/ports"
)

// Config 服务装配参数。
type Config struct {
	Hub *ports.Hub
	// Assets 前端产物(根下有 index.html);为 nil 时界面路径回 503 并说明未构建。
	Assets fs.FS
	Logger *slog.Logger
	// StrictGatewayPreview mounts only the explicit loopback-only preview.
	// Zero preserves the default route registry and ordinary panel behavior.
	StrictGatewayPreview StrictGatewayPreviewConfig
	// StrictNetworkPreview mounts only an explicitly configured trusted
	// local gateway check. The zero value adds no active routes.
	StrictNetworkPreview StrictChecksPreviewConfig
}

// New 返回装配好的 http.Handler。
func New(cfg Config) http.Handler {
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	mux := http.NewServeMux()
	var local http.Handler
	if checks := cfg.StrictNetworkPreview; checks.Enabled && checks.Source != nil && checks.Field != nil && checks.Field.Valid() {
		local = NewStrictChecksPreview(checks)
	}
	for _, ep := range apiregistry.Endpoints() {
		if ep.LocalCheck {
			if local != nil {
				mux.Handle(ep.Method+" "+ep.FullPath(), local)
			}
			continue
		}
		mux.Handle(ep.Method+" "+ep.FullPath(), endpointHandler(cfg, ep))
	}
	if preview := cfg.StrictGatewayPreview; preview.Source != nil && StrictGatewayLoopback(preview.Listen) {
		mux.Handle(strictGatewayPattern, strictGatewayPreview(preview))
	}
	// 接口前缀下没有匹配的路径或方法:统一 404,不落到前端页面。
	// 这两个兜底模式都不带方法,避免与带方法的接口模式互相冲突(Go 1.22 ServeMux 的特异性规则)。
	mux.HandleFunc(apiregistry.BasePath+"/", func(w http.ResponseWriter, r *http.Request) {
		apiregistry.WriteError(w, r, model.NewError(model.CodeNotFound, "接口不存在（路径或方法不对）"))
	})
	mux.Handle("/", staticHandler(cfg.Assets))
	return withCommon(cfg, mux)
}

func endpointHandler(cfg Config, ep apiregistry.Endpoint) http.Handler {
	if ep.Stream {
		return streamHandler(cfg, ep) // 实时流在握手后鉴权,见 stream.go
	}
	h := restHandler(ep)
	if ep.Access == apiregistry.Protected {
		h = requireAuth(h)
	}
	if !ep.Absolute {
		h = noStore(h)
	}
	return h
}

func restHandler(ep apiregistry.Endpoint) http.Handler {
	limit := ep.MaxBody
	if limit <= 0 {
		limit = apiregistry.DefaultMaxBody
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fn, ok := apiregistry.HandlerFor(ep.ID)
		if !ok {
			apiregistry.WriteError(w, r, notImplemented(ep))
			return
		}
		if r.Body != nil {
			r.Body = http.MaxBytesReader(w, r.Body, limit)
		}
		if err := fn(w, r); err != nil {
			apiregistry.WriteError(w, r, err)
		}
	})
}

func notImplemented(ep apiregistry.Endpoint) *model.Error {
	return model.NewError(model.CodeNotImplemented, "该接口尚未实现").
		WithDetail(model.NotImplementedDetail{Endpoint: string(ep.ID)})
}

// requireAuth 对 Protected 接口先做鉴权;鉴权模块未登记时回 503,不放行。
func requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a := apiregistry.CurrentAuthenticator()
		if a == nil {
			apiregistry.WriteError(w, r, model.NewError(model.CodeUnavailable, "鉴权模块未就绪"))
			return
		}
		if err := a.Authenticate(r); err != nil {
			apiregistry.WriteError(w, r, err)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func noStore(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

// withCommon 所有请求共用的中间件:注入 Hub、异常恢复、安全头、防跨站请求。
func withCommon(cfg Config, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				if v == http.ErrAbortHandler {
					panic(v)
				}
				// 站点根接口的路径里带访问令牌,日志里记接口模板(见 apiregistry.LogPath)。
				cfg.Logger.Error("panic in handler", "method", r.Method, "path", apiregistry.LogPath(r), "panic", v)
				apiregistry.WriteError(w, r, model.NewError(model.CodeInternal, "内部错误"))
			}
		}()
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		if strings.HasPrefix(r.URL.Path, apiregistry.BasePath+"/") && !safeMethod(r.Method) &&
			r.Header.Get(apiregistry.ClientHeader) != apiregistry.ClientHeaderValue {
			apiregistry.WriteError(w, r, model.NewError(model.CodeForbidden, "缺少客户端标识头"))
			return
		}
		ctx := ports.WithHub(r.Context(), cfg.Hub)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func safeMethod(m string) bool {
	return m == http.MethodGet || m == http.MethodHead || m == http.MethodOptions
}

// BaseContext 给 http.Server.BaseContext 用:每个连接的基础 context 都带上 Hub。
func BaseContext(hub *ports.Hub) func(net.Listener) context.Context {
	return func(net.Listener) context.Context { return ports.WithHub(context.Background(), hub) }
}
