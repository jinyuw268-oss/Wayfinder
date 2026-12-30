package apiregistry

import (
	"context"
	"fmt"
	"net/http"
	"reflect"
	"sync"
)

// BasePath REST 与 WebSocket 接口的公共前缀。
const BasePath = "/api/wayfinder/v1"

// ClientHeader 前端每个请求都带的客户端标识头;非 GET / HEAD 请求缺它时回 403(防跨站请求)。
const ClientHeader = "X-Wayfinder-Client"

// ClientHeaderValue ClientHeader 的取值。
const ClientHeaderValue = "web"

// SessionCookie 会话 Cookie 名(HttpOnly、SameSite=Strict、Path=/;鉴权模块签发与校验)。
const SessionCookie = "wf_session"

// DefaultMaxBody 请求体默认上限。
const DefaultMaxBody int64 = 1 << 20

// Access 接口的鉴权要求。
type Access int

const (
	// Protected 需要登录;未登录回 401。
	Protected Access = iota
	// Public 免鉴权(健康检查、鉴权本身、订阅分享取用)。
	Public
)

// EndpointID 接口 id,同时是前端生成函数名。
type EndpointID string

// Param 查询参数说明。
type Param struct {
	Name string
	// Type TypeScript 类型写法,如 "string"、"number"。
	Type string
	Doc  string
}

// Endpoint 一个接口的契约。
type Endpoint struct {
	// LocalCheck requires the per-server loopback, session and lease gate.
	LocalCheck bool
	ID         EndpointID
	Method     string
	// Path 相对 BasePath 的路径,参数写作 {name};Absolute 为 true 时是站点根路径。
	Path     string
	Absolute bool
	Access   Access
	Summary  string
	// Request 请求体类型;nil 表示没有请求体。
	Request reflect.Type
	// Response 成功响应体类型;nil 表示无内容(204)。Stream 为 true 时是每条 data 消息的类型。
	Response reflect.Type
	// Status 成功状态码:0 表示按 Response 取 200 或 204。
	Status int
	// Query 查询参数。
	Query []Param
	// MaxBody 请求体上限,0 取 DefaultMaxBody。
	MaxBody int64
	// Stream 为 true 时是 WebSocket 实时流(方法固定为 GET)。
	Stream bool
	// Raw 为 true 时响应不是 JSON(如订阅分享的文本内容)。
	Raw bool
}

// FullPath 返回站点根下的完整路径。
func (e Endpoint) FullPath() string {
	if e.Absolute {
		return e.Path
	}
	return BasePath + e.Path
}

// SuccessStatus 返回成功状态码。
func (e Endpoint) SuccessStatus() int {
	switch {
	case e.Status != 0:
		return e.Status
	case e.Response == nil && !e.Raw:
		return http.StatusNoContent
	default:
		return http.StatusOK
	}
}

// HandlerFunc REST 接口实现。成功时自己写响应(用 WriteJSON / NoContent 等);
// 返回错误时由 httpserver 按统一错误封装输出(*model.Error 按其错误码,其余按 500 internal)。
type HandlerFunc func(w http.ResponseWriter, r *http.Request) error

// StreamWriter 实时流的发送端。Send 写一条 data 消息,SendError 写一条 error 消息(连接保持)。
// 两者并发安全;写超时或对端断开时返回错误,实现应随即退出。
type StreamWriter interface {
	Send(ctx context.Context, data any) error
	SendError(ctx context.Context, err error) error
}

// StreamFunc 实时流实现:持续推送直到 ctx 取消(对端断开或面板退出)。返回即关闭连接。
type StreamFunc func(ctx context.Context, w StreamWriter, r *http.Request) error

var (
	mu       sync.RWMutex
	handlers = map[EndpointID]HandlerFunc{}
	streams  = map[EndpointID]StreamFunc{}
)

// Handle 为 REST 接口挂上实现;在 init() 里调用。
func Handle(id EndpointID, h HandlerFunc) {
	ep := mustEndpoint(id)
	if ep.Stream {
		panic(fmt.Sprintf("apiregistry: %s is a stream, use HandleStream", id))
	}
	mu.Lock()
	defer mu.Unlock()
	if _, dup := handlers[id]; dup {
		panic(fmt.Sprintf("apiregistry: %s handled twice", id))
	}
	handlers[id] = h
}

// HandleStream 为实时流挂上实现;在 init() 里调用。
func HandleStream(id EndpointID, h StreamFunc) {
	ep := mustEndpoint(id)
	if !ep.Stream {
		panic(fmt.Sprintf("apiregistry: %s is not a stream, use Handle", id))
	}
	mu.Lock()
	defer mu.Unlock()
	if _, dup := streams[id]; dup {
		panic(fmt.Sprintf("apiregistry: %s handled twice", id))
	}
	streams[id] = h
}

// HandlerFor 返回已挂的 REST 实现。
func HandlerFor(id EndpointID) (HandlerFunc, bool) {
	mu.RLock()
	defer mu.RUnlock()
	h, ok := handlers[id]
	return h, ok
}

// StreamFor 返回已挂的实时流实现。
func StreamFor(id EndpointID) (StreamFunc, bool) {
	mu.RLock()
	defer mu.RUnlock()
	h, ok := streams[id]
	return h, ok
}

// Endpoints 返回接口清单(按清单顺序)。
func Endpoints() []Endpoint {
	out := make([]Endpoint, len(catalogue))
	copy(out, catalogue)
	return out
}

// EndpointByID 查清单。
func EndpointByID(id EndpointID) (Endpoint, bool) {
	for _, e := range catalogue {
		if e.ID == id {
			return e, true
		}
	}
	return Endpoint{}, false
}

func mustEndpoint(id EndpointID) Endpoint {
	ep, ok := EndpointByID(id)
	if !ok {
		panic(fmt.Sprintf("apiregistry: unknown endpoint %q (add it to the catalogue in endpoints.go)", id))
	}
	return ep
}
