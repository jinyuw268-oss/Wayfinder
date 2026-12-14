package ports

import (
	"context"
	"fmt"
	"reflect"
	"sync"

	"wayfinder/internal/model"
)

// Hub 按接口类型登记与查找实现。并发安全。
type Hub struct {
	mu    sync.RWMutex
	impls map[reflect.Type]any
}

// NewHub 返回空 Hub。
func NewHub() *Hub {
	return &Hub{impls: map[reflect.Type]any{}}
}

// Provide 登记接口 T 的实现;同一接口重复登记会 panic(接线错误应在启动时暴露)。
func Provide[T any](h *Hub, impl T) {
	t := reflect.TypeFor[T]()
	if t.Kind() != reflect.Interface {
		panic(fmt.Sprintf("ports: Provide needs an interface type, got %s", t))
	}
	if reflect.ValueOf(&impl).Elem().IsNil() {
		panic(fmt.Sprintf("ports: nil implementation for %s", t))
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, dup := h.impls[t]; dup {
		panic(fmt.Sprintf("ports: %s provided twice", t))
	}
	h.impls[t] = impl
}

// Lookup 查找接口 T 的实现;未登记时返回 unavailable 错误(*model.Error)。
func Lookup[T any](h *Hub) (T, error) {
	var zero T
	t := reflect.TypeFor[T]()
	if h == nil {
		return zero, notWired(t)
	}
	h.mu.RLock()
	impl, ok := h.impls[t]
	h.mu.RUnlock()
	if !ok {
		return zero, notWired(t)
	}
	return impl.(T), nil
}

func notWired(t reflect.Type) *model.Error {
	return model.Errorf(model.CodeUnavailable, "依赖的模块未就绪：%s", t.Name())
}

type hubKey struct{}

// WithHub 把 Hub 放进 context;httpserver 对每个请求都这样做,模块 Start 的 ctx 也带着它。
func WithHub(ctx context.Context, h *Hub) context.Context {
	return context.WithValue(ctx, hubKey{}, h)
}

// HubFrom 取出 context 里的 Hub;没有时返回 nil(Lookup 会报 unavailable)。
func HubFrom(ctx context.Context) *Hub {
	h, _ := ctx.Value(hubKey{}).(*Hub)
	return h
}

// Use 是 Lookup(HubFrom(ctx)) 的简写。
func Use[T any](ctx context.Context) (T, error) {
	return Lookup[T](HubFrom(ctx))
}
